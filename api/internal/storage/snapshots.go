// internal/storage/snapshots.go - snapshot policies: each one snapshots one
// subvolume (a pool's top level or a folder that is a subvolume) on its own
// interval and keeps its newest N snapshots. Snapshots are native btrfs
// read-only snapshots under <pool>/.snapshots/<policy id>/<local time>; the
// folder names are the record of what ran, so a restart never double-runs one
// and a manual run counts. A plain folder is converted to a subvolume on
// request, with a reflink copy that costs no extra space.
package storage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"cortex/api/internal/modules"
	"cortex/api/internal/types"
	"cortex/api/lib/btrfs"
)

const (
	policyDataset = "snapshot-policies"
	snapDir       = ".snapshots"
	stampLayout   = "2006-01-02_15-04-05"
	// convertedSuffix names the original folder a conversion keeps aside.
	convertedSuffix  = ".before-subvolume"
	convertingSuffix = ".cortex-subvolume"
)

// Units a policy interval can be counted in.
var units = map[string]bool{"hours": true, "days": true, "weeks": true, "months": true}

// Bounds of a policy; Keep caps how many snapshots one policy may hold.
const (
	maxEvery = 999
	maxKeep  = 1000
	maxName  = 60
)

func addInterval(t time.Time, every int, unit string) time.Time {
	switch unit {
	case "hours":
		return t.Add(time.Duration(every) * time.Hour)
	case "days":
		return t.AddDate(0, 0, every)
	case "weeks":
		return t.AddDate(0, 0, 7*every)
	default:
		return t.AddDate(0, every, 0)
	}
}

// slack lets a run start a little before its interval is up, so "every day at
// 03:00" does not drift later by the scheduler's tick on each run.
func slack(unit string) time.Duration {
	if unit == "hours" {
		return 10 * time.Minute
	}
	return 12 * time.Hour
}

// snapNext is when a policy runs next: as soon as the interval since the last
// snapshot is up, and for day-based units at the first Hour:00 after that.
func snapNext(p types.SnapshotPolicy, last, now time.Time) time.Time {
	earliest := now
	if !last.IsZero() {
		if due := addInterval(last, p.Every, p.Unit).Add(-slack(p.Unit)); due.After(earliest) {
			earliest = due
		}
	}
	if p.Unit == "hours" {
		return earliest
	}
	local := earliest.Local()
	slot := time.Date(local.Year(), local.Month(), local.Day(), p.Hour, 0, 0, 0, time.Local)
	if slot.Before(local.Truncate(time.Hour)) {
		slot = slot.AddDate(0, 0, 1)
	}
	return slot
}

// snapDue reports whether a policy should take a snapshot now: enabled, the
// interval up, and for day-based units inside its hour.
func snapDue(p types.SnapshotPolicy, last, now time.Time) bool {
	if !p.Enabled {
		return false
	}
	if p.Unit != "hours" && now.Local().Hour() != p.Hour {
		return false
	}
	return last.IsZero() || !now.Before(addInterval(last, p.Every, p.Unit).Add(-slack(p.Unit)))
}

func policyDir(p types.SnapshotPolicy) string { return filepath.Join(p.Mount, snapDir, p.ID) }

// taken lists a policy's snapshots, oldest first. Only names in the stamp
// layout count: anything else in the folder is not ours to prune.
func (s *Service) taken(p types.SnapshotPolicy) []string {
	names, err := s.d.ListDir(policyDir(p))
	if err != nil {
		return nil
	}
	var out []string
	for _, n := range names {
		if _, err := time.ParseInLocation(stampLayout, n, time.Local); err == nil {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

func lastOf(names []string) time.Time {
	if len(names) == 0 {
		return time.Time{}
	}
	t, _ := time.ParseInLocation(stampLayout, names[len(names)-1], time.Local)
	return t
}

// poolOf finds the mounted pool a path lives on (the longest mount prefix).
func (s *Service) poolOf(ctx context.Context, path string) (string, error) {
	pools, err := s.d.Pools(ctx)
	if err != nil {
		return "", err
	}
	best := ""
	for _, fs := range pools {
		m := fs.Mount
		if m == "" || m == "/" {
			continue
		}
		if (path == m || strings.HasPrefix(path, m+"/")) && len(m) > len(best) {
			best = m
		}
	}
	return best, nil
}

// checkPath validates a policy or conversion path: absolute, on a mounted
// pool, outside the snapshots folder. It returns the clean path and its pool.
func (s *Service) checkPath(ctx context.Context, raw string) (string, string, error) {
	if !filepath.IsAbs(raw) {
		return "", "", fmt.Errorf("%w: path must be absolute", ErrInvalid)
	}
	path := filepath.Clean(raw)
	mount, err := s.poolOf(ctx, path)
	if err != nil {
		return "", "", err
	}
	if mount == "" {
		return "", "", fmt.Errorf("%w: %s is not on a mounted pool", ErrInvalid, path)
	}
	if sd := filepath.Join(mount, snapDir); path == sd || strings.HasPrefix(path, sd+"/") {
		return "", "", fmt.Errorf("%w: %s is inside the snapshots folder", ErrInvalid, path)
	}
	return path, mount, nil
}

// PathInfo says whether a path can get a policy as is, or must be converted.
func (s *Service) PathInfo(ctx context.Context, raw string) (types.SnapshotPathInfo, error) {
	path, mount, err := s.checkPath(ctx, raw)
	if err != nil {
		return types.SnapshotPathInfo{Path: raw}, err
	}
	info := types.SnapshotPathInfo{Path: path, Mount: mount}
	sub, err := s.d.IsSubvolume(path)
	switch {
	case err != nil:
		info.Reason = fmt.Sprintf("%s does not exist", path)
	case !sub:
		info.Reason = fmt.Sprintf("%s is a plain folder. btrfs snapshots whole subvolumes, so convert it to one first.", filepath.Base(path))
	default:
		info.Subvolume = true
	}
	return info, nil
}

// SnapshotPolicies lists every policy with its live state, and the pools.
func (s *Service) SnapshotPolicies(ctx context.Context) (types.SnapshotPolicies, error) {
	out := types.SnapshotPolicies{Policies: []types.SnapshotPolicy{}, Roots: []types.SnapshotRoot{}}
	pools, err := s.d.Pools(ctx)
	if err != nil {
		return out, err
	}
	for _, fs := range pools {
		if fs.Mount != "" && fs.Mount != "/" {
			out.Roots = append(out.Roots, types.SnapshotRoot{Path: fs.Mount, Name: poolName(fs)})
		}
	}
	sort.Slice(out.Roots, func(i, j int) bool { return out.Roots[i].Path < out.Roots[j].Path })
	now := s.d.Now()
	for _, p := range s.policyList() {
		names := s.taken(p)
		p.Count = len(names)
		p.LastRun, p.NextRun = "", ""
		last := lastOf(names)
		if !last.IsZero() {
			p.LastRun = last.UTC().Format(time.RFC3339)
		}
		sub, err := s.d.IsSubvolume(p.Path)
		p.Missing = err != nil
		p.Subvolume = err == nil && sub
		if p.Enabled && p.Subvolume {
			p.NextRun = snapNext(p, last, now).UTC().Format(time.RFC3339)
		}
		out.Policies = append(out.Policies, p)
	}
	return out, nil
}

// PolicyFor names the snapshot policy on exactly path, "" when none.
func (s *Service) PolicyFor(path string) string {
	for _, p := range s.policyList() {
		if p.Path == filepath.Clean(path) {
			return p.Name
		}
	}
	return ""
}

func (s *Service) policyList() []types.SnapshotPolicy {
	s.snapMu.Lock()
	defer s.snapMu.Unlock()
	out := make([]types.SnapshotPolicy, 0, len(s.policies))
	for _, p := range s.policies {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// stored strips a policy to what is saved: the read-only fields are derived.
func stored(p types.SnapshotPolicy) types.SnapshotPolicy {
	p.Count, p.LastRun, p.NextRun, p.Subvolume, p.Missing = 0, "", "", false, false
	return p
}

func validPolicy(p types.SnapshotPolicy) error {
	switch {
	case p.Every < 1 || p.Every > maxEvery:
		return fmt.Errorf("%w: run every 1 to %d %s", ErrInvalid, maxEvery, p.Unit)
	case !units[p.Unit]:
		return fmt.Errorf("%w: unit must be hours, days, weeks or months", ErrInvalid)
	case p.Hour < 0 || p.Hour > 23:
		return fmt.Errorf("%w: hour must be 0-23", ErrInvalid)
	case p.Keep < 1 || p.Keep > maxKeep:
		return fmt.Errorf("%w: keep 1 to %d snapshots", ErrInvalid, maxKeep)
	case len(p.Name) > maxName:
		return fmt.Errorf("%w: name is longer than %d characters", ErrInvalid, maxName)
	}
	return nil
}

func newPolicyID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// SavePolicy creates a policy (empty ID) or updates one. A policy's path is
// fixed once made: its snapshots belong to that subvolume.
func (s *Service) SavePolicy(ctx context.Context, p types.SnapshotPolicy) (types.SnapshotPolicies, error) {
	p.Name = strings.TrimSpace(p.Name)
	if err := validPolicy(p); err != nil {
		return types.SnapshotPolicies{}, err
	}
	path, mount, err := s.checkPath(ctx, p.Path)
	if err != nil {
		return types.SnapshotPolicies{}, err
	}
	s.snapMu.Lock()
	old, exists := s.policies[p.ID]
	s.snapMu.Unlock()
	if p.ID != "" && !exists {
		return types.SnapshotPolicies{}, fmt.Errorf("%w: no snapshot policy %s", ErrNotFound, p.ID)
	}
	if exists && old.Path != path {
		return types.SnapshotPolicies{}, fmt.Errorf("%w: a policy keeps its folder; make a new policy for %s", ErrInvalid, path)
	}
	if !exists {
		if sub, err := s.d.IsSubvolume(path); err != nil {
			return types.SnapshotPolicies{}, fmt.Errorf("%w: %s does not exist", ErrInvalid, path)
		} else if !sub {
			return types.SnapshotPolicies{}, fmt.Errorf("%w: %s is a plain folder; convert it to a subvolume first", ErrInvalid, path)
		}
		p.ID = newPolicyID()
	}
	p.Path, p.Mount = path, mount
	if p.Name == "" {
		p.Name = filepath.Base(path)
	}
	s.snapMu.Lock()
	s.policies[p.ID] = stored(p)
	s.snapMu.Unlock()
	s.savePolicies()
	log.Printf("storage: snapshot policy %s (%s): enabled=%v every %d %s at %02d:00 keep %d", p.Name, p.Path, p.Enabled, p.Every, p.Unit, p.Hour, p.Keep)
	return s.SnapshotPolicies(ctx)
}

func (s *Service) savePolicies() {
	if s.ps == nil {
		return
	}
	list := s.policyList()
	if err := s.ps.WriteState(policyDataset, s.d.Now(), map[string]any{"policies": list}); err != nil {
		log.Printf("storage: save snapshot policies: %v", err)
	}
}

// DeletePolicy removes a policy. With removeSnapshots its snapshots go too;
// otherwise they stay on the pool (listed, never pruned again).
func (s *Service) DeletePolicy(ctx context.Context, id string, removeSnapshots bool) (types.StorageResult, error) {
	s.snapMu.Lock()
	p, ok := s.policies[id]
	s.snapMu.Unlock()
	if !ok {
		return types.StorageResult{Steps: []types.PoolStep{}}, fmt.Errorf("%w: no snapshot policy %s", ErrNotFound, id)
	}
	res := types.StorageResult{Steps: []types.PoolStep{}}
	if removeSnapshots {
		var argvs [][]string
		for _, n := range s.taken(p) {
			argvs = append(argvs, btrfs.SubvolumeDeleteArgv(filepath.Join(policyDir(p), n)))
		}
		argvs = append(argvs, []string{"rmdir", "--ignore-fail-on-non-empty", policyDir(p)})
		var err error
		if res, err = s.run(ctx, "delete snapshots of "+p.Name, argvs...); err != nil || res.Error != "" {
			return res, err
		}
	}
	s.snapMu.Lock()
	delete(s.policies, id)
	s.snapMu.Unlock()
	s.savePolicies()
	log.Printf("storage: snapshot policy %s (%s) deleted, snapshots removed=%v", p.Name, p.Path, removeSnapshots)
	return res, nil
}

// RunPolicy takes a snapshot for a policy now (it counts as its last run).
func (s *Service) RunPolicy(ctx context.Context, id string) (types.StorageResult, error) {
	s.snapMu.Lock()
	p, ok := s.policies[id]
	s.snapMu.Unlock()
	if !ok {
		return types.StorageResult{Steps: []types.PoolStep{}}, fmt.Errorf("%w: no snapshot policy %s", ErrNotFound, id)
	}
	return s.snapshot(ctx, p, "snapshot "+p.Name)
}

// snapshot takes one snapshot and then prunes the policy down to Keep. The
// prune runs only after the new snapshot exists, so a failed run never
// deletes anything.
func (s *Service) snapshot(ctx context.Context, p types.SnapshotPolicy, what string) (types.StorageResult, error) {
	res := types.StorageResult{Steps: []types.PoolStep{}}
	if mount, err := s.poolOf(ctx, p.Path); err != nil {
		return res, err
	} else if mount != p.Mount {
		return res, fmt.Errorf("%w: the pool %s is not mounted", ErrConflict, p.Mount)
	}
	if sub, err := s.d.IsSubvolume(p.Path); err != nil || !sub {
		return res, fmt.Errorf("%w: %s is no longer a subvolume", ErrConflict, p.Path)
	}
	names := s.taken(p)
	stamp := s.d.Now().Local().Format(stampLayout)
	for _, n := range names {
		if n == stamp {
			return res, fmt.Errorf("%w: a snapshot of %s was taken this second", ErrConflict, p.Name)
		}
	}
	dir := policyDir(p)
	argvs := [][]string{{"mkdir", "-p", dir}, btrfs.SnapshotArgv(p.Path, filepath.Join(dir, stamp))}
	if extra := len(names) + 1 - p.Keep; extra > 0 {
		for _, n := range names[:extra] {
			argvs = append(argvs, btrfs.SubvolumeDeleteArgv(filepath.Join(dir, n)))
		}
	}
	return s.run(ctx, what, argvs...)
}

// ConvertToSubvolume turns a plain folder into a subvolume in place: a new
// subvolume gets a reflink copy (shared blocks, no extra space), then the
// two swap names. The original stays beside it as <name>.before-subvolume
// until the user removes it. Writes to the folder during the copy are lost
// from the new one, so the caller warns to stop them first.
func (s *Service) ConvertToSubvolume(ctx context.Context, raw string) (types.StorageResult, error) {
	res := types.StorageResult{Steps: []types.PoolStep{}}
	path, mount, err := s.checkPath(ctx, raw)
	if err != nil {
		return res, err
	}
	if path == mount {
		return res, fmt.Errorf("%w: the top of a pool is already a subvolume", ErrInvalid)
	}
	switch s.d.Kind(path) {
	case "":
		return res, fmt.Errorf("%w: %s does not exist", ErrNotFound, path)
	case "other":
		return res, fmt.Errorf("%w: %s is not a folder", ErrInvalid, path)
	}
	sub, err := s.d.IsSubvolume(path)
	if err != nil {
		return res, fmt.Errorf("%w: %s does not exist", ErrNotFound, path)
	}
	if sub {
		return res, fmt.Errorf("%w: %s is already a subvolume", ErrConflict, path)
	}
	tmp, kept := path+convertingSuffix, path+convertedSuffix
	for _, p := range []string{tmp, kept} {
		if s.d.Kind(p) != "" {
			return res, fmt.Errorf("%w: %s is in the way; move or remove it first", ErrConflict, p)
		}
	}
	res, err = s.run(ctx, "convert "+path+" to a subvolume",
		btrfs.SubvolumeCreateArgv(tmp),
		[]string{"cp", "-a", "--reflink=always", path + "/.", tmp + "/"},
		[]string{"mv", path, kept},
		[]string{"mv", tmp, path},
	)
	if err == nil && res.Error != "" && len(res.Steps) == 2 {
		// The copy failed: drop the half-filled subvolume, the folder is untouched.
		if clean, cerr := s.run(ctx, "clean up "+tmp, btrfs.SubvolumeDeleteArgv(tmp)); cerr == nil {
			res.Steps = append(res.Steps, clean.Steps...)
		}
	}
	return res, err
}

// snapTick takes every snapshot that is due. Run from RunScheduler.
func (s *Service) snapTick(ctx context.Context) {
	now := s.d.Now()
	for _, p := range s.policyList() {
		if !p.Enabled {
			continue
		}
		if mount, err := s.poolOf(ctx, p.Path); err != nil || mount != p.Mount {
			continue
		}
		if !snapDue(p, lastOf(s.taken(p)), now) {
			continue
		}
		log.Printf("storage: scheduled snapshot %s of %s", p.Name, p.Path)
		if res, err := s.snapshot(ctx, p, "scheduled snapshot "+p.Name); err != nil || res.Error != "" {
			log.Printf("storage: scheduled snapshot %s failed: %v %s", p.Name, err, res.Error)
		}
	}
}

// PoliciesSync is the snapshot policies as a syncable dataset (the master
// keeps a copy of them).
func (s *Service) PoliciesSync() modules.Syncable { return policySync{s} }

type policySync struct{ s *Service }

func (x policySync) Export() (modules.Stamp, json.RawMessage, error) {
	empty := json.RawMessage(`{"policies":[]}`)
	if x.s.ps == nil {
		return modules.Stamp{}, empty, nil
	}
	sm, ok, err := x.s.ps.ReadState(policyDataset)
	if err != nil || !ok {
		return modules.Stamp{}, empty, err
	}
	return modules.Stamp{Version: sm.Version, LastModified: sm.Changed}, sm.Data, nil
}

func (x policySync) Import(_ context.Context, from modules.Stamp, data json.RawMessage) error {
	var in struct {
		Policies []types.SnapshotPolicy `json:"policies"`
	}
	if err := json.Unmarshal(data, &in); err != nil {
		return fmt.Errorf("%w: snapshot policies: %v", ErrInvalid, err)
	}
	next := map[string]types.SnapshotPolicy{}
	for _, p := range in.Policies {
		if err := validPolicy(p); err != nil || p.ID == "" || p.Path == "" || p.Mount == "" {
			return fmt.Errorf("%w: snapshot policy %q is not valid", ErrInvalid, p.ID)
		}
		next[p.ID] = stored(p)
	}
	x.s.snapMu.Lock()
	x.s.policies = next
	x.s.snapMu.Unlock()
	if x.s.ps == nil {
		return nil
	}
	if in.Policies == nil {
		in.Policies = []types.SnapshotPolicy{}
	}
	log.Printf("storage: snapshot policies restored from the master's copy (v%d)", from.Version)
	return x.s.ps.Restore(policyDataset, x.s.d.Now(), map[string]any{"policies": in.Policies}, from.Version)
}
