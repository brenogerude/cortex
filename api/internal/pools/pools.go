// internal/pools/pools.go - btrfs pool create / add-disk / delete with the
// guards that keep live data safe. Every operation builds an exact plan first;
// a dry run returns it, a real run needs the confirmation text and executes it
// step by step, stopping at the first failure. Single-device removal is not an
// operation here: a disk leaves a pool only when the whole pool is deleted.
package pools

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/btrfs"
	"cortex/api/lib/lsblk"
)

// Errors map to HTTP statuses in the handler.
var (
	ErrInvalid  = errors.New("invalid request")
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
)

// Deps are the outside world, injected so tests drive every guard with fakes.
type Deps struct {
	Disks   func() types.DisksData                                // registry view
	Pools   func(ctx context.Context) ([]types.Filesystem, error) // fresh btrfs read
	Probe   func(ctx context.Context, names ...string) ([]lsblk.Node, error)
	Run     func(ctx context.Context, argv []string) (string, error)
	AddFS   func(uuid, mount, fstype string) error // fstab append
	DelFS   func(uuid string) error                // fstab remove
	Refresh func()                                 // republish the filesystems card
	Fstab   func(uuid string) string               // fstab mount point of a pool, "" if none
	FstabAt func(mount string) string              // fstab source mounting at mount, "" if none
	// FixFstab rewrites a pool's fstab options to Cortex's standard.
	FixFstab func(uuid string) error
	Now      func() time.Time // nil: time.Now
	// LockFile saves which pools have their mount point lock on (lock.go).
	LockFile string
	// Exists reports whether a path is taken (nil: os.Lstat). btrfs-progs
	// prints "target path already exists" yet exits 0 on create, and nests a
	// snapshot inside an existing folder, so targets are checked first.
	Exists func(path string) bool
}

type Service struct {
	d      Deps
	mu     sync.Mutex // one pool mutation at a time, host-wide
	lockMu sync.Mutex // the lock settings file
}

func New(d Deps) *Service {
	if d.Exists == nil {
		d.Exists = func(p string) bool { _, err := os.Lstat(p); return err == nil }
	}
	return &Service{d: d}
}

var labelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$`)

// Name is what a user types to confirm an action on a pool.
func Name(fs types.Filesystem) string {
	if fs.Label != "" {
		return fs.Label
	}
	if len(fs.UUID) >= 8 {
		return fs.UUID[:8]
	}
	return fs.UUID
}

// profileOf normalizes the usage profile ("RAID5" -> "raid5").
func profileOf(fs types.Filesystem) btrfs.Profile {
	return btrfs.Profile(strings.ToLower(fs.RaidProfile))
}

// Candidates rates every registry disk as a pool member.
func (s *Service) Candidates(ctx context.Context) (types.PoolCandidates, error) {
	pools, err := s.d.Pools(ctx)
	if err != nil {
		return types.PoolCandidates{}, err
	}
	tree, err := s.tree(ctx)
	if err != nil {
		return types.PoolCandidates{}, err
	}
	idx := uuidIndex(tree)
	out := types.PoolCandidates{Candidates: []types.PoolCandidate{}}
	for _, d := range s.d.Disks().Disks {
		out.Candidates = append(out.Candidates, rate(d, tree[d.Device], pools, idx))
	}
	return out, nil
}

// tree probes every attached registry disk, keyed by disk path.
func (s *Service) tree(ctx context.Context) (map[string]lsblk.Node, error) {
	var names []string
	for _, d := range s.d.Disks().Disks {
		if d.Present && d.Device != "" {
			names = append(names, strings.TrimPrefix(d.Device, "/dev/"))
		}
	}
	tree := map[string]lsblk.Node{}
	if len(names) == 0 {
		return tree, nil
	}
	nodes, err := s.d.Probe(ctx, names...)
	if err != nil {
		return nil, err
	}
	for _, n := range nodes {
		tree[n.Path] = n
	}
	return tree, nil
}

// rate decides whether one disk may join a pool. Anything mounted, the system
// disk, or a member of a mounted pool is refused outright; anything else that
// still carries a signature is allowed only with an explicit wipe.
func rate(d types.DiskEntry, node lsblk.Node, pools []types.Filesystem, uuidPaths map[string][]string) types.PoolCandidate {
	c := types.PoolCandidate{DiskID: d.ID, Alias: d.Alias, Device: d.Device, SizeBytes: d.SizeBytes, BayLabel: d.BayLabel, Existing: []string{}}
	switch {
	case !d.Present || d.Device == "":
		c.Reason = "not attached"
		return c
	case d.Duplicate:
		c.Reason = "ambiguous identity"
		return c
	case node.Path == "":
		c.Reason = "not readable by lsblk"
		return c
	}
	for _, n := range node.Flatten() {
		for _, m := range n.Mounts {
			if m == "/" || strings.HasPrefix(m, "/boot") || m == "[SWAP]" {
				c.Reason = "holds the system"
				return c
			}
			c.Reason = fmt.Sprintf("%s is mounted at %s", n.Path, m)
			return c
		}
		if fs, ok := poolOf(n, pools); ok && fs.Mount != "" {
			c.Reason = fmt.Sprintf("member of pool %s, mounted at %s", Name(fs), fs.Mount)
			return c
		}
		if n.FSType != "" {
			desc := fmt.Sprintf("%s: %s", n.Path, n.FSType)
			if n.Label != "" {
				desc += fmt.Sprintf(" '%s'", n.Label)
			}
			if fs, ok := poolOf(n, pools); ok {
				desc += fmt.Sprintf(" (pool %s, not mounted)", Name(fs))
			}
			if others := without(uuidPaths[n.UUID], n.Path); n.UUID != "" && len(others) > 0 {
				desc += fmt.Sprintf(" [same filesystem UUID as %s: cloned copy]", strings.Join(others, ", "))
			}
			c.Existing = append(c.Existing, desc)
		} else if n.Type == "part" {
			c.Existing = append(c.Existing, n.Path+": partition")
		}
	}
	c.Eligible = true
	return c
}

// poolOf matches a node to a pool by filesystem UUID first: btrfs show lists
// one path per device id, so a cloned disk carrying the same UUID is not in
// fs.Devices but is still that pool.
func poolOf(n lsblk.Node, pools []types.Filesystem) (types.Filesystem, bool) {
	for _, fs := range pools {
		if n.UUID != "" && n.UUID == fs.UUID {
			return fs, true
		}
		for _, dev := range fs.Devices {
			if dev == n.Path {
				return fs, true
			}
		}
	}
	return types.Filesystem{}, false
}

func without(paths []string, drop string) []string {
	var out []string
	for _, p := range paths {
		if p != drop {
			out = append(out, p)
		}
	}
	return out
}

// uuidIndex maps each filesystem UUID to every node path that carries it.
func uuidIndex(tree map[string]lsblk.Node) map[string][]string {
	idx := map[string][]string{}
	for _, root := range tree {
		for _, n := range root.Flatten() {
			if n.UUID != "" && n.FSType != "" {
				idx[n.UUID] = append(idx[n.UUID], n.Path)
			}
		}
	}
	for k := range idx {
		sort.Strings(idx[k])
	}
	return idx
}

// wipePaths lists a disk's partitions, then the disk, for wipefs.
func wipePaths(node lsblk.Node) []string {
	var parts []string
	for _, n := range node.Flatten()[1:] {
		parts = append(parts, n.Path)
	}
	sort.Strings(parts)
	return append(parts, node.Path)
}

// picked resolves the requested disks against fresh candidates and the probe.
func (s *Service) picked(ctx context.Context, ids []string, erase bool) ([]types.PoolCandidate, []lsblk.Node, error) {
	all, err := s.Candidates(ctx)
	if err != nil {
		return nil, nil, err
	}
	byID := map[string]types.PoolCandidate{}
	for _, c := range all.Candidates {
		byID[c.DiskID] = c
	}
	seen := map[string]bool{}
	var cs []types.PoolCandidate
	var names []string
	for _, id := range ids {
		c, ok := byID[id]
		if !ok {
			return nil, nil, fmt.Errorf("%w: unknown disk %q", ErrInvalid, id)
		}
		if seen[id] {
			return nil, nil, fmt.Errorf("%w: disk %s listed twice", ErrInvalid, c.Alias)
		}
		seen[id] = true
		if !c.Eligible {
			return nil, nil, fmt.Errorf("%w: %s cannot be used: %s", ErrInvalid, c.Alias, c.Reason)
		}
		if len(c.Existing) > 0 && !erase {
			return nil, nil, fmt.Errorf("%w: %s contains existing data (%s); confirm erasing it to continue", ErrInvalid, c.Alias, strings.Join(c.Existing, ", "))
		}
		cs = append(cs, c)
		names = append(names, strings.TrimPrefix(c.Device, "/dev/"))
	}
	nodes, err := s.d.Probe(ctx, names...)
	if err != nil {
		return nil, nil, err
	}
	return cs, nodes, nil
}

func wipeSteps(cs []types.PoolCandidate, nodes []lsblk.Node) ([]types.PoolStep, []string) {
	var steps []types.PoolStep
	var warns []string
	byPath := map[string]lsblk.Node{}
	for _, n := range nodes {
		byPath[n.Path] = n
	}
	for _, c := range cs {
		n, ok := byPath[c.Device]
		if len(c.Existing) == 0 || !ok {
			continue
		}
		steps = append(steps, types.PoolStep{Argv: btrfs.WipeArgv(wipePaths(n)), Note: "erase " + c.Alias})
		warns = append(warns, fmt.Sprintf("%s (%s) is erased: %s", c.Alias, c.Device, strings.Join(c.Existing, ", ")))
	}
	return steps, warns
}

// deepWipeSteps resets every picked disk, blank-looking or not: stale GPT
// backups and enclosure metadata that lsblk does not show go too.
func deepWipeSteps(cs []types.PoolCandidate, nodes []lsblk.Node) ([]types.PoolStep, []string) {
	var steps []types.PoolStep
	var warns []string
	byPath := map[string]lsblk.Node{}
	for _, n := range nodes {
		byPath[n.Path] = n
	}
	for _, c := range cs {
		paths := []string{c.Device}
		if n, ok := byPath[c.Device]; ok {
			paths = wipePaths(n)
		}
		steps = append(steps,
			types.PoolStep{Argv: btrfs.DeepWipeArgv(paths), Note: "reset the partition table of " + c.Alias},
			types.PoolStep{Argv: btrfs.RereadArgv(c.Device), Note: "reread " + c.Alias + "'s partition table"},
		)
		what := "partition table and every signature are erased"
		if len(c.Existing) > 0 {
			what += ": " + strings.Join(c.Existing, ", ")
		}
		warns = append(warns, fmt.Sprintf("%s (%s): %s", c.Alias, c.Device, what))
	}
	return steps, warns
}

const writeHole = "btrfs RAID 5/6 has a known write hole: a power cut during a write can corrupt the stripe being written. Keep the server on a UPS and keep a backup of what matters."

const noRedundancy = "A single-disk volume has no redundancy: if the disk fails, its data is gone. Keep a backup of what matters."

// volumeKind is what a create request builds: a btrfs pool with a data
// profile, or a standalone ext4/xfs volume on exactly one disk.
type volumeKind struct {
	fstype  string
	profile btrfs.Profile // btrfs only
	min     int
	max     int // 0 = no limit
}

func kindOf(name string) (volumeKind, bool) {
	if _, ok := btrfs.FormatLabelMax[name]; ok {
		return volumeKind{fstype: name, min: 1, max: 1}, true
	}
	p := btrfs.Profile(name)
	if !p.Valid() {
		return volumeKind{}, false
	}
	return volumeKind{fstype: "btrfs", profile: p, min: p.MinDevices(), max: p.MaxDevices()}, true
}

func (k volumeKind) title() string {
	if k.fstype != "btrfs" {
		return k.fstype
	}
	return strings.ToUpper(string(k.profile))
}

// Create builds (and, unless dry run, executes) a new pool or standalone
// volume, mounted at /mnt/<label>.
func (s *Service) Create(ctx context.Context, r types.CreatePoolRequest) (types.PoolResult, error) {
	res := types.PoolResult{DryRun: r.DryRun, Confirm: r.Label, Steps: []types.PoolStep{}, Warnings: []string{}}
	k, ok := kindOf(r.Profile)
	switch {
	case !labelRe.MatchString(r.Label):
		return res, fmt.Errorf("%w: name must be 1-32 letters, digits, - or _", ErrInvalid)
	case !ok:
		return res, fmt.Errorf("%w: profile must be single, raid1, raid5, raid6, ext4 or xfs", ErrInvalid)
	case k.fstype != "btrfs" && len(r.Label) > btrfs.FormatLabelMax[k.fstype]:
		return res, fmt.Errorf("%w: an %s name is at most %d characters", ErrInvalid, k.fstype, btrfs.FormatLabelMax[k.fstype])
	case k.max == 1 && len(r.DiskIDs) != 1:
		return res, fmt.Errorf("%w: %s uses exactly 1 disk", ErrInvalid, k.title())
	case len(r.DiskIDs) < k.min:
		return res, fmt.Errorf("%w: %s needs at least %d disks", ErrInvalid, k.title(), k.min)
	}
	pools, err := s.d.Pools(ctx)
	if err != nil {
		return res, err
	}
	mount := filepath.Join(btrfs.PoolMountDir, r.Label)
	for _, fs := range pools {
		if fs.Label == r.Label || fs.Mount == mount {
			return res, fmt.Errorf("%w: a pool named %s already exists", ErrConflict, r.Label)
		}
	}
	if busy, err := s.mountedAt(ctx, mount); err != nil {
		return res, err
	} else if busy != "" {
		return res, fmt.Errorf("%w: %s is already in use by %s", ErrConflict, mount, busy)
	}
	if s.d.FstabAt != nil {
		if src := s.d.FstabAt(mount); src != "" {
			return res, fmt.Errorf("%w: /etc/fstab already mounts %s at %s", ErrConflict, src, mount)
		}
	}
	cs, nodes, err := s.picked(ctx, r.DiskIDs, r.EraseExistingData)
	if err != nil {
		return res, err
	}
	devs := make([]string, len(cs))
	for i, c := range cs {
		devs[i] = c.Device
	}
	steps, warns := wipeSteps(cs, nodes)
	if r.ResetPartitionTable {
		steps, warns = deepWipeSteps(cs, nodes)
	}
	res.Warnings = append(res.Warnings, warns...)
	var mkfs types.PoolStep
	switch {
	case k.fstype != "btrfs":
		mkfs = types.PoolStep{Argv: btrfs.FormatArgv(k.fstype, r.Label, devs[0]), Note: fmt.Sprintf("format %s as %s", devs[0], k.fstype)}
	default:
		mkfs = types.PoolStep{Argv: btrfs.MkfsArgv(r.Label, k.profile, devs), Note: fmt.Sprintf("create %s: data %s, metadata %s", r.Label, k.profile, k.profile.Metadata())}
	}
	switch {
	case k.profile == btrfs.RAID5 || k.profile == btrfs.RAID6:
		res.Warnings = append(res.Warnings, writeHole)
	case len(devs) == 1:
		res.Warnings = append(res.Warnings, noRedundancy)
	}
	res.Steps = append(steps,
		mkfs,
		types.PoolStep{Argv: btrfs.MkdirArgv(mount), Note: "mount point"},
		types.PoolStep{Argv: btrfs.MountFSArgv(k.fstype, devs[0], mount), Note: "mount"},
		types.PoolStep{Argv: btrfs.UUIDArgv(devs[0]), Note: "read the new filesystem UUID"},
		types.PoolStep{Note: "add to /etc/fstab: " + btrfs.FstabLineFS("<uuid>", mount, k.fstype)},
	)
	if r.DryRun {
		return res, nil
	}
	if r.Confirm != r.Label {
		return res, fmt.Errorf("%w: type the pool name %q to confirm", ErrInvalid, r.Label)
	}
	return s.execute(ctx, "create "+r.Label, res, func(i int) error {
		// The only file step is fstab, fed by the blkid output just before it.
		uuid := strings.TrimSpace(res.Steps[i-1].Output)
		if uuid == "" {
			return errors.New("no UUID read; add the fstab line by hand")
		}
		res.Steps[i].Note = "add to /etc/fstab: " + btrfs.FstabLineFS(uuid, mount, k.fstype)
		return s.d.AddFS(uuid, mount, k.fstype)
	})
}

func (s *Service) pool(ctx context.Context, uuid string) (types.Filesystem, error) {
	pools, err := s.d.Pools(ctx)
	if err != nil {
		return types.Filesystem{}, err
	}
	for _, fs := range pools {
		if fs.UUID == uuid {
			return fs, nil
		}
	}
	return types.Filesystem{}, fmt.Errorf("%w: no pool %s", ErrNotFound, uuid)
}

// AddDevice adds one disk to a mounted raid1/raid5/raid6 pool and starts the
// balance the user chose: extend (restripe, same profile) or convert (raid5 ->
// raid6).
func (s *Service) AddDevice(ctx context.Context, uuid string, r types.AddPoolDeviceRequest) (types.PoolResult, error) {
	res := types.PoolResult{DryRun: r.DryRun, Steps: []types.PoolStep{}, Warnings: []string{}}
	fs, err := s.pool(ctx, uuid)
	if err != nil {
		return res, err
	}
	res.Confirm = Name(fs)
	prof := profileOf(fs)
	mode := btrfs.BalanceMode(r.Mode)
	switch {
	case fs.Mount == "":
		return res, fmt.Errorf("%w: pool %s is not mounted; mount it first", ErrConflict, Name(fs))
	case fs.BalanceRunning:
		return res, fmt.Errorf("%w: a balance is already running on %s", ErrConflict, Name(fs))
	case prof != btrfs.RAID1 && prof != btrfs.RAID5 && prof != btrfs.RAID6:
		return res, fmt.Errorf("%w: pool %s is %q; only RAID 1, RAID 5 and RAID 6 pools are expanded here", ErrInvalid, Name(fs), fs.RaidProfile)
	case mode != btrfs.Extend && mode != btrfs.ConvertRAID6:
		return res, fmt.Errorf("%w: mode must be extend or convert", ErrInvalid)
	case mode == btrfs.ConvertRAID6 && prof != btrfs.RAID5:
		return res, fmt.Errorf("%w: pool %s is already %s", ErrInvalid, Name(fs), strings.ToUpper(string(prof)))
	case mode == btrfs.ConvertRAID6 && len(fs.Devices)+1 < btrfs.RAID6.MinDevices():
		return res, fmt.Errorf("%w: RAID 6 needs at least %d disks", ErrInvalid, btrfs.RAID6.MinDevices())
	}
	cs, nodes, err := s.picked(ctx, []string{r.DiskID}, r.EraseExistingData)
	if err != nil {
		return res, err
	}
	steps, warns := wipeSteps(cs, nodes)
	res.Warnings = warns
	if mode == btrfs.ConvertRAID6 {
		res.Warnings = append(res.Warnings,
			"Converting rewrites every block on every disk. Expect many hours to days of continuous heavy I/O; the pool stays usable but slow.",
			"Have a current backup and keep the server on a UPS: a power cut or a second disk failure during conversion can lose the pool.",
			"Metadata is converted to raid1c3 as well, so the pool survives two failed disks once conversion finishes.")
	} else {
		res.Warnings = append(res.Warnings, "Restriping moves existing data across all disks. Expect hours of heavy I/O; the pool stays usable.")
	}
	res.Steps = append(steps,
		types.PoolStep{Argv: btrfs.DeviceAddArgv(cs[0].Device, fs.Mount), Note: fmt.Sprintf("add %s to %s", cs[0].Alias, Name(fs))},
		types.PoolStep{Argv: btrfs.BalanceArgv(fs.Mount, mode), Note: map[btrfs.BalanceMode]string{
			btrfs.Extend:       "restripe in the background, keeping " + strings.ToUpper(string(prof)),
			btrfs.ConvertRAID6: "convert to RAID 6 in the background",
		}[mode]},
	)
	if r.DryRun {
		return res, nil
	}
	if r.Confirm != res.Confirm {
		return res, fmt.Errorf("%w: type the pool name %q to confirm", ErrInvalid, res.Confirm)
	}
	return s.execute(ctx, "add device to "+Name(fs), res, nil)
}

// Delete unmounts a pool, erases every member and drops its fstab line.
func (s *Service) Delete(ctx context.Context, uuid string, r types.DeletePoolRequest) (types.PoolResult, error) {
	res := types.PoolResult{DryRun: r.DryRun, Steps: []types.PoolStep{}, Warnings: []string{}}
	fs, err := s.pool(ctx, uuid)
	if err != nil {
		return res, err
	}
	res.Confirm = Name(fs)
	if fs.BalanceRunning {
		return res, fmt.Errorf("%w: a balance is running on %s; wait for it or cancel it first", ErrConflict, Name(fs))
	}
	if fs.Mount == "/" {
		return res, fmt.Errorf("%w: refusing to delete the system filesystem", ErrInvalid)
	}
	tree, err := s.tree(ctx)
	if err != nil {
		return res, err
	}
	members := append([]string{}, fs.Devices...)
	for _, p := range uuidIndex(tree)[fs.UUID] {
		if !contains(members, p) {
			members = append(members, p)
		}
	}
	sort.Strings(members)
	res.Warnings = append(res.Warnings, fmt.Sprintf("Every file on %s is destroyed and %d device(s) are erased: %s. This cannot be undone.", Name(fs), len(members), strings.Join(members, ", ")))
	if extra := len(members) - len(fs.Devices); extra > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d device(s) carry the same filesystem UUID as %s without being listed by btrfs (cloned disks); they are erased too.", extra, Name(fs)))
	}
	if fs.Mount != "" {
		res.Steps = append(res.Steps, types.PoolStep{Argv: btrfs.UmountArgv(fs.Mount), Note: "unmount " + fs.Mount})
	}
	res.Steps = append(res.Steps,
		types.PoolStep{Argv: btrfs.WipeArgv(members), Note: "erase every device carrying this pool"},
		types.PoolStep{Argv: btrfs.ForgetArgv(), Note: "drop wiped devices from the kernel's btrfs list"},
		types.PoolStep{Note: "remove UUID=" + fs.UUID + " from /etc/fstab"},
	)
	if r.DryRun {
		return res, nil
	}
	if r.Confirm != res.Confirm {
		return res, fmt.Errorf("%w: type the pool name %q to confirm", ErrInvalid, res.Confirm)
	}
	res, err = s.execute(ctx, "delete "+Name(fs), res, func(int) error { return s.d.DelFS(fs.UUID) })
	if err != nil || res.Error != "" {
		return res, err
	}
	// Success means the pool is gone, not that the commands exited 0.
	if still, err := s.pool(ctx, uuid); err == nil {
		res.Error = fmt.Sprintf("pool %s is still present on %s after the wipe", Name(fs), strings.Join(still.Devices, ", "))
		log.Printf("pools: delete %s: %s", Name(fs), res.Error)
	}
	return res, nil
}

// Holding lists the mounted pools that hold any of the given whole disks
// ("/dev/sdb"), matched by filesystem UUID like poolOf. Used to guard a
// power-off: a member must not stop under a mounted pool.
func (s *Service) Holding(ctx context.Context, devs []string) ([]types.PoolHold, error) {
	pools, err := s.d.Pools(ctx)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(devs))
	for _, d := range devs {
		names = append(names, strings.TrimPrefix(d, "/dev/"))
	}
	roots, err := s.d.Probe(ctx, names...)
	if err != nil {
		return nil, err
	}
	out := []types.PoolHold{}
	seen := map[string]bool{}
	for _, root := range roots {
		for _, n := range root.Flatten() {
			fs, ok := poolOf(n, pools)
			if !ok || fs.Mount == "" || seen[fs.UUID] {
				continue
			}
			seen[fs.UUID] = true
			out = append(out, types.PoolHold{UUID: fs.UUID, Name: Name(fs), Mount: fs.Mount, Members: append([]string{}, fs.Devices...)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Unmount unmounts a pool so its members can be powered off. Nothing is
// erased and fstab is kept, so Mount (or a reboot) brings it back. Confirm
// must be the pool name.
func (s *Service) Unmount(ctx context.Context, uuid, confirm string) (types.PoolResult, error) {
	res := types.PoolResult{Steps: []types.PoolStep{}, Warnings: []string{}}
	fs, err := s.pool(ctx, uuid)
	if err != nil {
		return res, err
	}
	res.Confirm = Name(fs)
	switch {
	case fs.Mount == "":
		return res, nil
	case fs.Mount == "/":
		return res, fmt.Errorf("%w: refusing to unmount the system filesystem", ErrInvalid)
	case fs.BalanceRunning:
		return res, fmt.Errorf("%w: a balance is running on %s; wait for it or cancel it first", ErrConflict, Name(fs))
	case confirm != res.Confirm:
		return res, fmt.Errorf("%w: type the pool name %q to confirm", ErrInvalid, res.Confirm)
	}
	res.Steps = append(res.Steps, types.PoolStep{Argv: btrfs.UmountArgv(fs.Mount), Note: "unmount " + fs.Mount})
	return s.execute(ctx, "unmount "+Name(fs), res, nil)
}

// Mount mounts an unmounted pool at the mount point its fstab line names.
//
// While a pool is missing, its mount point is a plain folder on the system
// disk, and apps (Docker binds above all) write into it. Mount checks it
// first: files there stop the mount unless recover is set, which moves them
// aside and copies them into the pool under _recovered-<time>/; empty folders
// are removed. With the pool's mount point lock on, the emptied folder is
// then locked (chattr +i), so the next time the pool is missing nothing can
// write there; mounting over it still works. The lock is applied only when it is on for the pool (SetLock).
func (s *Service) Mount(ctx context.Context, uuid string, recover bool) (types.PoolResult, error) {
	res := types.PoolResult{Steps: []types.PoolStep{}, Warnings: []string{}}
	fs, err := s.pool(ctx, uuid)
	if err != nil {
		return res, err
	}
	res.Confirm = Name(fs)
	if fs.Mount != "" {
		return res, fmt.Errorf("%w: %s is already mounted at %s", ErrConflict, Name(fs), fs.Mount)
	}
	mp := ""
	if s.d.Fstab != nil {
		mp = s.d.Fstab(uuid)
	}
	if mp == "" {
		// A pool mounted by hand has no fstab line: mount it at /mnt/<name>
		// for this boot only, rather than refusing.
		if !labelRe.MatchString(Name(fs)) {
			return res, fmt.Errorf("%w: %s has no /etc/fstab line and its name cannot be a folder under /mnt/", ErrInvalid, Name(fs))
		}
		mp = "/mnt/" + Name(fs)
		res.Warnings = append(res.Warnings, Name(fs)+" has no /etc/fstab line: mounted at "+mp+" until the next reboot")
	}
	if busy, err := s.mountedAt(ctx, mp); err != nil {
		return res, err
	} else if busy != "" {
		return res, fmt.Errorf("%w: %s is already in use by %s", ErrConflict, mp, busy)
	}
	files, dirs, err := s.strays(ctx, mp)
	if err != nil {
		return res, err
	}
	if len(files) > 0 && !recover {
		return res, fmt.Errorf("%w: %d file(s) were written into %s while %s was not mounted (first: %s); mount with recover to move them into the pool",
			ErrConflict, len(files), mp, Name(fs), files[0])
	}
	stamp := s.now().UTC().Format("20060102-150405")
	stash := filepath.Join(StashDir, Name(fs)+"-"+stamp)
	res.Steps = append(res.Steps, types.PoolStep{Argv: btrfs.MkdirArgv(mp), Note: "make sure " + mp + " exists"})
	if len(files) > 0 {
		res.Steps = append(res.Steps,
			types.PoolStep{Argv: btrfs.MkdirArgv(stash), Note: "make a holding folder on the system disk"},
			types.PoolStep{Argv: []string{"find", mp, "-mindepth", "1", "-maxdepth", "1", "-exec", "mv", "-t", stash, "{}", "+"},
				Note: fmt.Sprintf("move the %d stray file(s) out of %s", len(files), mp)},
		)
	} else if dirs > 0 {
		res.Steps = append(res.Steps, types.PoolStep{Argv: []string{"find", mp, "-mindepth", "1", "-depth", "-type", "d", "-empty", "-delete"},
			Note: fmt.Sprintf("remove the %d empty folder(s) apps made in %s", dirs, mp)})
	}
	if s.locked(uuid) {
		res.Steps = append(res.Steps, types.PoolStep{Argv: []string{"chattr", "+i", mp}, Optional: true,
			Note: "lock the empty " + mp + " so nothing writes there while the pool is missing"})
	}
	res.Steps = append(res.Steps, types.PoolStep{Argv: btrfs.MountArgv("UUID="+uuid, mp), Note: "mount at " + mp})
	if len(files) > 0 {
		dst := filepath.Join(mp, "_recovered-"+stamp)
		res.Steps = append(res.Steps,
			types.PoolStep{Argv: btrfs.MkdirArgv(dst), Note: "make " + dst},
			types.PoolStep{Argv: []string{"cp", "-a", stash + "/.", dst + "/"}, Note: "copy the stray files into the pool"},
		)
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d stray file(s) copied into %s; the originals stay in %s until you delete them", len(files), dst, stash))
	}
	return s.execute(ctx, "mount "+Name(fs), res, nil)
}

// StashDir holds stray files moved out of a mount point, on the system disk.
const StashDir = "/var/lib/cortex/recovered"

// strays lists what sits in an unmounted pool's mount point: its files (and
// links, anything not a folder) and how many folders. A missing mount point
// holds nothing.
func (s *Service) strays(ctx context.Context, mp string) (files []string, dirs int, err error) {
	// Detached like execute: a browser leaving must not abort a mount midway.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	out, err := s.d.Run(ctx, []string{"find", mp, "-mindepth", "1", "-printf", `%y %p\n`})
	if err != nil {
		if strings.Contains(out, "No such file") {
			return nil, 0, nil
		}
		return nil, 0, fmt.Errorf("look into %s: %s", mp, strings.TrimSpace(out))
	}
	for _, line := range strings.Split(out, "\n") {
		kind, path, ok := strings.Cut(line, " ")
		switch {
		case !ok:
		case kind == "d":
			dirs++
		default:
			files = append(files, path)
		}
	}
	return files, dirs, nil
}

func (s *Service) now() time.Time {
	if s.d.Now != nil {
		return s.d.Now()
	}
	return time.Now()
}

// FixBootMount sets a pool's /etc/fstab options to Cortex's standard (nofail,
// and a device timeout long enough for USB disks to appear at boot), then
// reloads systemd so the next boot uses them. The pool itself is untouched.
func (s *Service) FixBootMount(ctx context.Context, uuid string) (types.PoolResult, error) {
	res := types.PoolResult{Steps: []types.PoolStep{}, Warnings: []string{}}
	fs, err := s.pool(ctx, uuid)
	if err != nil {
		return res, err
	}
	res.Confirm = Name(fs)
	if s.d.Fstab == nil || s.d.Fstab(uuid) == "" || s.d.FixFstab == nil {
		return res, fmt.Errorf("%w: %s has no /etc/fstab line to fix", ErrInvalid, Name(fs))
	}
	res.Steps = append(res.Steps,
		types.PoolStep{Note: "set the /etc/fstab options of " + Name(fs) + " to " + btrfs.FstabOptions},
		types.PoolStep{Argv: []string{"systemctl", "daemon-reload"}, Note: "make systemd read the new line"},
	)
	return s.execute(ctx, "fix boot mount of "+Name(fs), res, func(int) error { return s.d.FixFstab(uuid) })
}

// mountedAt names the device already mounted at path, "" when it is free.
func (s *Service) mountedAt(ctx context.Context, path string) (string, error) {
	if s.d.Probe == nil {
		return "", nil
	}
	roots, err := s.d.Probe(ctx)
	if err != nil {
		return "", err
	}
	for _, root := range roots {
		for _, n := range root.Flatten() {
			if contains(n.Mounts, path) {
				return n.Path, nil
			}
		}
	}
	return "", nil
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// runTimeout bounds one plan run. Package var so tests can shorten it.
var runTimeout = 10 * time.Minute

// execute runs the plan in order under the host-wide lock. A step with no argv
// is handled by fileStep. The first failure stops the run; every step, its
// output and the outcome are logged as the audit trail. The run is detached
// from the caller's cancellation: a browser that disconnects while sleeping
// disks spin up must not leave a plan half-applied.
func (s *Service) execute(ctx context.Context, what string, res types.PoolResult, fileStep func(i int) error) (types.PoolResult, error) {
	if !s.mu.TryLock() {
		return res, fmt.Errorf("%w: another pool operation is running", ErrConflict)
	}
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), runTimeout)
	defer cancel()
	defer func() {
		if s.d.Refresh != nil {
			s.d.Refresh()
		}
	}()
	log.Printf("pools: %s: start", what)
	for i := range res.Steps {
		st := &res.Steps[i]
		var err error
		if len(st.Argv) > 0 {
			st.Output, err = s.d.Run(ctx, st.Argv)
		} else if fileStep != nil {
			err = fileStep(i)
		}
		log.Printf("pools: %s: step %d %q -> err=%v out=%q", what, i+1, strings.Join(st.Argv, " "), err, st.Output)
		if err != nil && st.Optional {
			st.Error = err.Error()
			res.Warnings = append(res.Warnings, fmt.Sprintf("step %d (%s) failed: %v", i+1, st.Note, err))
			continue
		}
		if err != nil {
			st.Error = err.Error()
			res.Error = fmt.Sprintf("step %d failed: %v", i+1, err)
			return res, nil
		}
		st.Done = true
	}
	log.Printf("pools: %s: done", what)
	return res, nil
}
