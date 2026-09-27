// internal/storage/mounts.go - mount management for standalone filesystems.
// Every mount point lives directly under /mnt/. A btrfs pool member is never
// mounted on its own here (that is the pool manager's job: mounting one member
// of a multi-device pool by itself is how pools get corrupted), and neither is
// anything on the system disk.
package storage

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"cortex/api/internal/types"
	"cortex/api/lib/btrfs"
	"cortex/api/lib/lsblk"
)

// MountRoot is the only parent a managed mount point may have.
const MountRoot = "/mnt/"

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// mountable lists the filesystems the manager will mount.
var mountable = map[string]bool{"ext4": true, "ext3": true, "ext2": true, "xfs": true, "vfat": true, "exfat": true, "ntfs": true, "ntfs3": true, "btrfs": true}

// MountPath validates a mount name and returns /mnt/<name>.
func MountPath(name string) (string, error) {
	name = strings.TrimSpace(name)
	if !nameRe.MatchString(name) || name == "." || name == ".." {
		return "", fmt.Errorf("%w: the folder name must be 1-64 letters, digits, '.', '_' or '-', starting with a letter or digit (no slashes)", ErrInvalid)
	}
	return MountRoot + name, nil
}

// Candidates rates every filesystem on every disk: which can be mounted, and
// why not for the rest.
func (s *Service) Candidates(ctx context.Context) (types.MountCandidates, error) {
	out := types.MountCandidates{Candidates: []types.MountCandidate{}}
	roots, err := s.d.Probe(ctx)
	if err != nil {
		return out, err
	}
	pools, err := s.d.Pools(ctx)
	if err != nil {
		return out, err
	}
	for _, root := range roots {
		if virtual(root) {
			continue
		}
		system := false
		for _, n := range root.Flatten() {
			for _, m := range n.Mounts {
				if m == "/" || strings.HasPrefix(m, "/boot") {
					system = true
				}
			}
		}
		for _, n := range root.Flatten() {
			if len(n.Children) > 0 || n.FSType == "" {
				continue // a partitioned disk, or no filesystem to mount
			}
			out.Candidates = append(out.Candidates, rateNode(n, system, pools))
		}
	}
	sort.Slice(out.Candidates, func(i, j int) bool { return out.Candidates[i].Device < out.Candidates[j].Device })
	return out, nil
}

// virtual skips loop, ram, zram and rom devices: never a disk to mount.
func virtual(n lsblk.Node) bool {
	for _, p := range []string{"loop", "ram", "zram", "mtdblock", "sr"} {
		if strings.HasPrefix(n.Name, p) {
			return true
		}
	}
	return n.Type == "loop" || n.Type == "rom"
}

func rateNode(n lsblk.Node, system bool, pools []types.Filesystem) types.MountCandidate {
	c := types.MountCandidate{Device: n.Path, Fstype: n.FSType, Label: n.Label, UUID: n.UUID}
	for _, fs := range pools {
		member := n.UUID != "" && n.UUID == fs.UUID
		for _, d := range fs.Devices {
			member = member || d == n.Path
		}
		if member {
			where := "not mounted"
			if fs.Mount != "" {
				where = "mounted at " + fs.Mount
			}
			c.Reason = fmt.Sprintf("member of btrfs pool %s (%d device(s), %s); mounting one member on its own can corrupt the pool, use Storage > Pools", poolName(fs), len(fs.Devices), where)
			return c
		}
	}
	switch {
	case system:
		c.Reason = "on the system disk"
	case len(n.Mounts) > 0:
		c.Reason = "already mounted at " + strings.Join(n.Mounts, ", ")
	case !mountable[n.FSType]:
		c.Reason = n.FSType + " is not a filesystem the mount manager handles"
	case n.UUID == "":
		c.Reason = "the filesystem reports no UUID"
	default:
		c.Eligible = true
	}
	return c
}

// Mount mounts a candidate at /mnt/<name>, creating the folder, and when
// Persist is set adds a nofail fstab line so it comes back after a reboot.
func (s *Service) Mount(ctx context.Context, r types.MountRequest) (types.StorageResult, error) {
	res := types.StorageResult{Steps: []types.PoolStep{}}
	path, err := MountPath(r.Name)
	if err != nil {
		return res, err
	}
	cands, err := s.Candidates(ctx)
	if err != nil {
		return res, err
	}
	var c *types.MountCandidate
	for i := range cands.Candidates {
		if cands.Candidates[i].Device == r.Device {
			c = &cands.Candidates[i]
		}
	}
	switch {
	case c == nil:
		return res, fmt.Errorf("%w: %s is not a filesystem on an attached disk", ErrNotFound, r.Device)
	case !c.Eligible:
		return res, fmt.Errorf("%w: %s cannot be mounted: %s", ErrInvalid, r.Device, c.Reason)
	}
	if busy, err := s.pathInUse(ctx, path); err != nil {
		return res, err
	} else if busy != "" {
		return res, fmt.Errorf("%w: %s is already used by %s", ErrConflict, path, busy)
	}
	res, err = s.run(ctx, "mount "+r.Device+" at "+path,
		[]string{"mkdir", "-p", path},
		[]string{"mount", "-t", c.Fstype, "UUID=" + c.UUID, path},
	)
	if err != nil || res.Error != "" || !r.Persist {
		return res, err
	}
	if err := s.d.AddFstab(c.UUID, path, c.Fstype); err != nil {
		res.Error = "mounted, but the fstab line could not be written: " + err.Error()
	} else {
		res.Steps = append(res.Steps, types.PoolStep{Argv: []string{}, Note: "add UUID=" + c.UUID + " " + path + " to /etc/fstab", Done: true})
	}
	return res, nil
}

// pathInUse names what already claims a mount point: a live mount or an
// fstab line. "" when free.
func (s *Service) pathInUse(ctx context.Context, path string) (string, error) {
	roots, err := s.d.Probe(ctx)
	if err != nil {
		return "", err
	}
	for _, root := range roots {
		for _, n := range root.Flatten() {
			for _, m := range n.Mounts {
				if m == path {
					return n.Path, nil
				}
			}
		}
	}
	if src := s.d.FstabSource(path); src != "" {
		return "the fstab line " + src, nil
	}
	return "", nil
}

// managed reports whether path is a mount point this manager may act on: an
// already clean path directly under /mnt/, with no ".." element, so a request
// can never name /mnt itself or climb out of it (/mnt/.., /mnt/a/../../etc).
func managed(path string) bool {
	if filepath.Clean(path) != path || !strings.HasPrefix(path, MountRoot) {
		return false
	}
	elems := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for _, e := range elems {
		if e == ".." || e == "." || e == "" {
			return false
		}
	}
	return len(elems) == 2
}

// Unmount unmounts a path under /mnt/. A btrfs pool goes through the pool
// manager, which wants the pool name typed.
func (s *Service) Unmount(ctx context.Context, r types.UnmountRequest) (types.StorageResult, error) {
	res := types.StorageResult{Steps: []types.PoolStep{}}
	if !managed(r.Path) {
		return res, fmt.Errorf("%w: only mount points directly under /mnt/ can be unmounted here", ErrInvalid)
	}
	if fs, ok, err := s.mountedPool(ctx, r.Path); err != nil {
		return res, err
	} else if ok {
		if s.d.PoolUnmount == nil {
			return res, fmt.Errorf("pool manager unavailable")
		}
		if err := s.d.PoolUnmount(ctx, fs.UUID, r.Confirm); err != nil {
			return res, err
		}
		res.Steps = append(res.Steps, types.PoolStep{Argv: btrfs.UmountArgv(r.Path), Note: "unmount pool " + poolName(fs), Done: true})
		return res, nil
	}
	return s.run(ctx, "unmount "+r.Path, btrfs.UmountArgv(r.Path))
}

// Remount mounts an unmounted fstab entry under /mnt/ again.
func (s *Service) Remount(ctx context.Context, path string) (types.StorageResult, error) {
	res := types.StorageResult{Steps: []types.PoolStep{}}
	if !managed(path) {
		return res, fmt.Errorf("%w: only mount points directly under /mnt/ are managed here", ErrInvalid)
	}
	if s.d.FstabSource(path) == "" {
		return res, fmt.Errorf("%w: %s has no fstab line to mount from", ErrNotFound, path)
	}
	if busy, err := s.pathInUse(ctx, path); err != nil {
		return res, err
	} else if strings.HasPrefix(busy, "/dev/") {
		return res, fmt.Errorf("%w: %s is already mounted", ErrConflict, path)
	}
	return s.run(ctx, "remount "+path, []string{"mkdir", "-p", path}, []string{"mount", path})
}

// Remove forgets an unmounted entry: drops its fstab line and removes the
// folder if it is empty. A btrfs pool's line belongs to the pool manager.
func (s *Service) Remove(ctx context.Context, path string) (types.StorageResult, error) {
	res := types.StorageResult{Steps: []types.PoolStep{}}
	if !managed(path) {
		return res, fmt.Errorf("%w: only mount points directly under /mnt/ are managed here", ErrInvalid)
	}
	if busy, err := s.pathInUse(ctx, path); err != nil {
		return res, err
	} else if strings.HasPrefix(busy, "/dev/") {
		return res, fmt.Errorf("%w: unmount %s first", ErrConflict, path)
	}
	src := s.d.FstabSource(path)
	pools, err := s.d.Pools(ctx)
	if err != nil {
		return res, err
	}
	for _, fs := range pools {
		if src == "UUID="+fs.UUID {
			return res, fmt.Errorf("%w: %s is btrfs pool %s; delete the pool from Storage > Pools instead", ErrInvalid, path, poolName(fs))
		}
	}
	if src != "" {
		if err := s.d.RemoveFstab(path); err != nil {
			return res, err
		}
		res.Steps = append(res.Steps, types.PoolStep{Argv: []string{}, Note: "remove " + path + " from /etc/fstab", Done: true})
	}
	// rmdir only removes an empty folder; a non-empty one is left alone.
	out, err := s.run(ctx, "remove folder "+path, []string{"rmdir", path})
	out.Steps = append(res.Steps, out.Steps...)
	if out.Error != "" {
		out.Error = "" // an absent or non-empty folder is not a failure here
	}
	return out, err
}
