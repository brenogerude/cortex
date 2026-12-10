// internal/pools/subvolumes.go - subvolume management on a mounted pool:
// list (snapshots included), create, snapshot, read-only flag and delete.
// Paths are given from the pool's top level (Rel) and checked to stay inside
// it; the pool must be mounted at its top level for Rel to map onto disk.
package pools

import (
	"context"
	"fmt"
	"log"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"cortex/api/internal/types"
	"cortex/api/lib/btrfs"
)

// relPart is one path component a user may name: no leading dot (hidden
// names like .snapshots stay Cortex's), no slash, no control characters.
var relPart = regexp.MustCompile(`^[^./\x00-\x1f][^/\x00-\x1f]{0,254}$`)

// cleanRel checks a path from the pool's top level: relative, no "..", each
// part a plain name. The top level itself ("") is not a valid target.
func cleanRel(rel string) (string, error) {
	rel = strings.Trim(strings.TrimSpace(rel), "/")
	if rel == "" {
		return "", fmt.Errorf("%w: name the subvolume", ErrInvalid)
	}
	if path.Clean(rel) != rel {
		return "", fmt.Errorf("%w: %q is not a plain path", ErrInvalid, rel)
	}
	for _, p := range strings.Split(rel, "/") {
		if !relPart.MatchString(p) {
			return "", fmt.Errorf("%w: %q is not a valid name (no leading dot, no control characters)", ErrInvalid, p)
		}
	}
	return rel, nil
}

// existingRel checks a path naming a subvolume that must already exist: it
// may be hidden (a policy snapshot under .snapshots), since it is matched
// against btrfs's own list before anything runs.
func existingRel(rel string) (string, error) {
	rel = strings.Trim(strings.TrimSpace(rel), "/")
	if rel == "" || path.Clean(rel) != rel || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", fmt.Errorf("%w: %q is not a subvolume path", ErrInvalid, rel)
	}
	return rel, nil
}

// mountedPool resolves a pool that must be mounted for subvolume work.
func (s *Service) mountedPool(ctx context.Context, uuid string) (types.Filesystem, error) {
	fs, err := s.pool(ctx, uuid)
	if err != nil {
		return fs, err
	}
	if fs.Mount == "" {
		return fs, fmt.Errorf("%w: pool %s is not mounted; mount it first", ErrConflict, Name(fs))
	}
	return fs, nil
}

// Subvolumes lists a mounted pool's subvolumes and snapshots, sorted by path.
func (s *Service) Subvolumes(ctx context.Context, uuid string) (types.PoolSubvolumes, error) {
	out := types.PoolSubvolumes{Subvolumes: []types.Subvolume{}}
	fs, err := s.mountedPool(ctx, uuid)
	if err != nil {
		return out, err
	}
	out.Mount = fs.Mount
	all, err := s.d.Run(ctx, btrfs.SubvolumeListArgv(fs.Mount, false))
	if err != nil {
		return out, fmt.Errorf("list subvolumes of %s: %w", Name(fs), err)
	}
	ro := map[int]bool{}
	if text, err := s.d.Run(ctx, btrfs.SubvolumeListArgv(fs.Mount, true)); err == nil {
		for _, e := range btrfs.ParseSubvolumeList(text) {
			ro[e.ID] = true
		}
	}
	def := 5
	if text, err := s.d.Run(ctx, btrfs.GetDefaultArgv(fs.Mount)); err == nil {
		if id := btrfs.ParseDefaultID(text); id > 0 {
			def = id
		}
	}
	for _, e := range btrfs.ParseSubvolumeList(all) {
		out.Subvolumes = append(out.Subvolumes, types.Subvolume{
			ID: e.ID, Rel: e.Rel, Path: filepath.Join(fs.Mount, e.Rel), Parent: e.Parent, Gen: e.Gen,
			UUID: e.UUID, ParentUUID: e.ParentUUID, Snapshot: e.ParentUUID != "", ReadOnly: ro[e.ID], Default: e.ID == def,
		})
	}
	sort.Slice(out.Subvolumes, func(i, j int) bool { return out.Subvolumes[i].Rel < out.Subvolumes[j].Rel })
	return out, nil
}

// find returns the subvolume at rel, if any.
func (s *Service) findSubvolume(ctx context.Context, uuid, rel string) (types.Subvolume, bool, error) {
	list, err := s.Subvolumes(ctx, uuid)
	if err != nil {
		return types.Subvolume{}, false, err
	}
	for _, sv := range list.Subvolumes {
		if sv.Rel == rel {
			return sv, true, nil
		}
	}
	return types.Subvolume{}, false, nil
}

func (s *Service) runOne(ctx context.Context, what string, steps ...types.PoolStep) (types.PoolResult, error) {
	return s.execute(ctx, what, types.PoolResult{Steps: steps, Warnings: []string{}}, nil)
}

// landed checks a create or snapshot after its commands exit 0: success
// means btrfs now lists rel as a subvolume of the pool, not that the tools
// returned cleanly. A miss becomes the result's error with every step's output.
func (s *Service) landed(ctx context.Context, uuid, rel string, fs types.Filesystem) func(types.PoolResult, error) (types.PoolResult, error) {
	return func(res types.PoolResult, err error) (types.PoolResult, error) {
		if err != nil || res.Error != "" {
			return res, err
		}
		if _, ok, lerr := s.findSubvolume(ctx, uuid, rel); lerr != nil || !ok {
			var out []string
			for _, st := range res.Steps {
				if o := strings.TrimSpace(st.Output); o != "" {
					out = append(out, o)
				}
			}
			res.Error = fmt.Sprintf("the commands finished but btrfs does not list %s as a subvolume of %s", rel, Name(fs))
			if lerr != nil {
				res.Error += ": " + lerr.Error()
			}
			if len(out) > 0 {
				res.Error += " (output: " + strings.Join(out, "; ") + ")"
			}
			log.Printf("pools: %s", res.Error)
		}
		return res, nil
	}
}

// CreateSubvolume makes an empty subvolume at Rel, creating missing parent
// folders first. Rel must not exist yet: an existing folder is converted
// instead (storage.ConvertToSubvolume), never shadowed.
func (s *Service) CreateSubvolume(ctx context.Context, uuid string, r types.SubvolumeRequest) (types.PoolResult, error) {
	fs, err := s.mountedPool(ctx, uuid)
	if err != nil {
		return types.PoolResult{Steps: []types.PoolStep{}}, err
	}
	rel, err := cleanRel(r.Rel)
	if err != nil {
		return types.PoolResult{Steps: []types.PoolStep{}}, err
	}
	if _, ok, err := s.findSubvolume(ctx, uuid, rel); err != nil {
		return types.PoolResult{Steps: []types.PoolStep{}}, err
	} else if ok {
		return types.PoolResult{Steps: []types.PoolStep{}}, fmt.Errorf("%w: %s is already a subvolume", ErrConflict, rel)
	}
	target := filepath.Join(fs.Mount, rel)
	if s.d.Exists(target) {
		return types.PoolResult{Steps: []types.PoolStep{}}, fmt.Errorf("%w: %s already exists as a plain folder; convert it to a subvolume instead, which keeps its files and its path", ErrConflict, rel)
	}
	var steps []types.PoolStep
	if dir := filepath.Dir(rel); dir != "." {
		steps = append(steps, types.PoolStep{Argv: []string{"mkdir", "-p", filepath.Join(fs.Mount, dir)}, Note: "create the parent folders"})
	}
	steps = append(steps, types.PoolStep{Argv: btrfs.SubvolumeCreateArgv(target), Note: "create subvolume " + rel})
	return s.landed(ctx, uuid, rel, fs)(s.runOne(ctx, "create subvolume "+rel+" on "+Name(fs), steps...))
}

// SnapshotSubvolume copies the subvolume at Rel (or the whole pool when Rel
// is "/") to Target, read-only when asked. Target must not exist.
func (s *Service) SnapshotSubvolume(ctx context.Context, uuid string, r types.SubvolumeRequest) (types.PoolResult, error) {
	none := types.PoolResult{Steps: []types.PoolStep{}}
	fs, err := s.mountedPool(ctx, uuid)
	if err != nil {
		return none, err
	}
	src := fs.Mount
	if strings.Trim(r.Rel, "/ ") != "" {
		rel, err := existingRel(r.Rel)
		if err != nil {
			return none, err
		}
		if _, ok, err := s.findSubvolume(ctx, uuid, rel); err != nil {
			return none, err
		} else if !ok {
			return none, fmt.Errorf("%w: %s is not a subvolume", ErrNotFound, rel)
		}
		src = filepath.Join(fs.Mount, rel)
	}
	target, err := cleanRel(r.Target)
	if err != nil {
		return none, err
	}
	if _, ok, err := s.findSubvolume(ctx, uuid, target); err != nil {
		return none, err
	} else if ok {
		return none, fmt.Errorf("%w: %s already exists", ErrConflict, target)
	}
	dst := filepath.Join(fs.Mount, target)
	if s.d.Exists(dst) {
		return none, fmt.Errorf("%w: %s already exists; pick a new name", ErrConflict, target)
	}
	argv := btrfs.SnapshotRWArgv(src, dst)
	if r.ReadOnly {
		argv = btrfs.SnapshotArgv(src, dst)
	}
	var steps []types.PoolStep
	if dir := filepath.Dir(target); dir != "." {
		steps = append(steps, types.PoolStep{Argv: []string{"mkdir", "-p", filepath.Join(fs.Mount, dir)}, Note: "create the parent folders"})
	}
	steps = append(steps, types.PoolStep{Argv: argv, Note: "snapshot to " + target})
	return s.landed(ctx, uuid, target, fs)(s.runOne(ctx, "snapshot "+src+" to "+target, steps...))
}

// SetSubvolumeReadOnly sets or clears a subvolume's read-only flag.
func (s *Service) SetSubvolumeReadOnly(ctx context.Context, uuid string, r types.SubvolumeRequest) (types.PoolResult, error) {
	none := types.PoolResult{Steps: []types.PoolStep{}}
	rel, err := existingRel(r.Rel)
	if err != nil {
		return none, err
	}
	sv, ok, err := s.findSubvolume(ctx, uuid, rel)
	if err != nil {
		return none, err
	}
	if !ok {
		return none, fmt.Errorf("%w: %s is not a subvolume", ErrNotFound, rel)
	}
	if sv.ReadOnly == r.ReadOnly {
		return none, fmt.Errorf("%w: %s is already %s", ErrConflict, rel, map[bool]string{true: "read-only", false: "writable"}[r.ReadOnly])
	}
	return s.runOne(ctx, "set "+rel+" read-only="+fmt.Sprint(r.ReadOnly), types.PoolStep{Argv: btrfs.SetReadOnlyArgv(sv.Path, r.ReadOnly), Note: "set read-only " + fmt.Sprint(r.ReadOnly)})
}

// DeleteSubvolume deletes a subvolume or snapshot and everything in it. It
// needs Confirm = Rel, refuses the pool's default subvolume and one that
// still holds other subvolumes (they would be orphaned as plain folders).
func (s *Service) DeleteSubvolume(ctx context.Context, uuid string, r types.SubvolumeRequest) (types.PoolResult, error) {
	none := types.PoolResult{Steps: []types.PoolStep{}}
	fs, err := s.mountedPool(ctx, uuid)
	if err != nil {
		return none, err
	}
	rel, err := existingRel(r.Rel)
	if err != nil {
		return none, err
	}
	list, err := s.Subvolumes(ctx, uuid)
	if err != nil {
		return none, err
	}
	var sv *types.Subvolume
	var nested []string
	for i := range list.Subvolumes {
		x := list.Subvolumes[i]
		if x.Rel == rel {
			sv = &list.Subvolumes[i]
		} else if strings.HasPrefix(x.Rel, rel+"/") {
			nested = append(nested, x.Rel)
		}
	}
	switch {
	case sv == nil:
		return none, fmt.Errorf("%w: %s is not a subvolume", ErrNotFound, rel)
	case sv.Default:
		return none, fmt.Errorf("%w: %s is the pool's default subvolume", ErrConflict, rel)
	case len(nested) > 0:
		return none, fmt.Errorf("%w: %s holds other subvolumes (%s); delete those first", ErrConflict, rel, strings.Join(nested, ", "))
	case r.Confirm != rel:
		return none, fmt.Errorf("%w: type %q to confirm", ErrInvalid, rel)
	}
	return s.runOne(ctx, "delete subvolume "+rel+" on "+Name(fs), types.PoolStep{Argv: btrfs.SubvolumeDeleteArgv(sv.Path), Note: "delete " + rel})
}
