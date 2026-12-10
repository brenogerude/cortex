package storage

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"cortex/api/internal/types"
	"cortex/api/lib/btrfs"
)

// A conversion (ConvertToSubvolume) keeps the original folder aside as
// <name>.before-subvolume. Its files share blocks with the new subvolume, so
// it costs little at first, but it pins every block the subvolume later
// changes or drops. These actions find those originals, compare them with
// their subvolume, and remove them: a read-only snapshot of the subvolume is
// taken first, then the folder is deleted in a transient systemd unit, since
// a big folder takes longer than a request may.

const (
	leftoverDepth = 4 // how deep under the pool top conversions are looked for
	rmUnitPrefix  = "cortex-rmorig-"
	cleanupDir    = "before-cleanup" // under .snapshots: the safety snapshots
)

// rmUnitKey names the removal units of one original: prefix + a hash of its
// path. Each run appends a timestamp, so a failed unit never blocks a retry.
func rmUnitKey(path string) string {
	sum := sha1.Sum([]byte(path))
	return rmUnitPrefix + hex.EncodeToString(sum[:])[:10]
}

// rmUnits reads the removal units systemd knows: key -> "active" or "failed".
// A finished removal's transient unit is gone, so it is simply absent.
func (s *Service) rmUnits(ctx context.Context) map[string]string {
	out := map[string]string{}
	text, err := s.d.Run(ctx, []string{"systemctl", "list-units", "--all", "--plain", "--no-legend", rmUnitPrefix + "*"})
	if err != nil {
		return out
	}
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || len(f[0]) < len(rmUnitKey("")) || !strings.HasPrefix(f[0], rmUnitPrefix) {
			continue
		}
		key := f[0][:len(rmUnitKey(""))]
		switch f[2] { // ACTIVE column
		case "active", "activating", "deactivating":
			out[key] = "active"
		case "failed":
			if out[key] != "active" {
				out[key] = "failed"
			}
		}
	}
	return out
}

// Leftovers lists the kept originals on the pool mounted at mount.
func (s *Service) Leftovers(ctx context.Context, mount string) (types.Leftovers, error) {
	out := types.Leftovers{Mount: mount, Leftovers: []types.Leftover{}}
	m, err := s.poolOf(ctx, mount)
	if err != nil {
		return out, err
	}
	if m == "" || m != filepath.Clean(mount) {
		return out, fmt.Errorf("%w: %s is not a mounted pool", ErrInvalid, mount)
	}
	text, err := s.d.Run(ctx, []string{"find", m, "-maxdepth", strconv.Itoa(leftoverDepth),
		"-path", filepath.Join(m, snapDir), "-prune", "-o", "-type", "d", "-name", "*" + convertedSuffix, "-print", "-prune"})
	if err != nil {
		return out, fmt.Errorf("look for kept originals on %s: %w", m, err)
	}
	units := s.rmUnits(ctx)
	for _, p := range strings.Split(text, "\n") {
		p = strings.TrimSpace(p)
		if !strings.HasSuffix(p, convertedSuffix) || p == convertedSuffix {
			continue
		}
		l := types.Leftover{Path: p, Subvolume: strings.TrimSuffix(p, convertedSuffix)}
		sub, err := s.d.IsSubvolume(l.Subvolume)
		l.SubvolumeOK = err == nil && sub
		switch units[rmUnitKey(p)] {
		case "active":
			l.Removing = true
		case "failed":
			l.RemoveError = "the last removal failed; journalctl -u '" + rmUnitKey(p) + "-*' has the reason"
		}
		out.Leftovers = append(out.Leftovers, l)
	}
	sort.Slice(out.Leftovers, func(i, j int) bool { return out.Leftovers[i].Path < out.Leftovers[j].Path })
	return out, nil
}

// leftover checks that raw is a kept original Cortex may touch: on a mounted
// pool, a plain folder (never a subvolume), named <name>.before-subvolume,
// with <name> an existing subvolume beside it.
func (s *Service) leftover(ctx context.Context, raw string) (path, sub, mount string, err error) {
	path, mount, err = s.checkPath(ctx, raw)
	if err != nil {
		return "", "", "", err
	}
	base := filepath.Base(path)
	if !strings.HasSuffix(base, convertedSuffix) || base == convertedSuffix {
		return "", "", "", fmt.Errorf("%w: %s is not a kept original (<name>%s)", ErrInvalid, path, convertedSuffix)
	}
	if s.d.Kind(path) != "dir" {
		return "", "", "", fmt.Errorf("%w: %s does not exist", ErrNotFound, path)
	}
	if isSub, err := s.d.IsSubvolume(path); err != nil || isSub {
		return "", "", "", fmt.Errorf("%w: %s is a subvolume, not a kept folder; delete it from the pool's subvolumes", ErrInvalid, path)
	}
	sub = strings.TrimSuffix(path, convertedSuffix)
	if isSub, err := s.d.IsSubvolume(sub); err != nil || !isSub {
		return "", "", "", fmt.Errorf("%w: %s is not a subvolume, so %s is not a finished conversion; it is left alone", ErrConflict, sub, base)
	}
	return path, sub, mount, nil
}

// duNumber reads the first field of `du -s` output.
func duNumber(text string) (int64, error) {
	f := strings.Fields(text)
	if len(f) == 0 {
		return 0, fmt.Errorf("empty du output")
	}
	return strconv.ParseInt(f[0], 10, 64)
}

func (s *Service) measure(ctx context.Context, path string) (items, bytes int64, err error) {
	text, err := s.d.Run(ctx, []string{"du", "-s", "--inodes", path})
	if err == nil {
		items, err = duNumber(text)
	}
	if err != nil {
		return 0, 0, fmt.Errorf("count %s: %w", path, err)
	}
	text, err = s.d.Run(ctx, []string{"du", "-s", "-b", "--apparent-size", path})
	if err == nil {
		bytes, err = duNumber(text)
	}
	if err != nil {
		return 0, 0, fmt.Errorf("size %s: %w", path, err)
	}
	return items, bytes, nil
}

// CompareLeftover counts the files and bytes on both sides.
func (s *Service) CompareLeftover(ctx context.Context, raw string) (types.LeftoverCompare, error) {
	path, sub, _, err := s.leftover(ctx, raw)
	if err != nil {
		return types.LeftoverCompare{Path: raw}, err
	}
	out := types.LeftoverCompare{Path: path, Subvolume: sub}
	if out.Items, out.Bytes, err = s.measure(ctx, path); err != nil {
		return out, err
	}
	if out.SubItems, out.SubBytes, err = s.measure(ctx, sub); err != nil {
		return out, err
	}
	out.Match = out.Items == out.SubItems && out.Bytes == out.SubBytes
	return out, nil
}

// RemoveLeftover snapshots the subvolume read-only, then deletes the kept
// original in the background. Confirm must be the original's folder name.
func (s *Service) RemoveLeftover(ctx context.Context, r types.LeftoverRemoveRequest) (types.StorageResult, error) {
	none := types.StorageResult{Steps: []types.PoolStep{}}
	path, sub, mount, err := s.leftover(ctx, r.Path)
	if err != nil {
		return none, err
	}
	if r.Confirm != filepath.Base(path) {
		return none, fmt.Errorf("%w: type %s to confirm", ErrInvalid, filepath.Base(path))
	}
	key := rmUnitKey(path)
	if s.rmUnits(ctx)[key] == "active" {
		return none, fmt.Errorf("%w: %s is already being removed", ErrConflict, path)
	}
	rel, _ := filepath.Rel(mount, sub)
	stamp := s.d.Now().Format(stampLayout)
	dir := filepath.Join(mount, snapDir, cleanupDir)
	snap := filepath.Join(dir, strings.ReplaceAll(rel, "/", "_")+"-"+stamp)
	unit := key + "-" + strconv.FormatInt(s.d.Now().Unix(), 10)
	return s.run(ctx, "remove kept original "+path,
		[]string{"mkdir", "-p", dir},
		btrfs.SnapshotArgv(sub, snap),
		[]string{"systemd-run", "--unit=" + unit, "--description=Remove " + path, "rm", "-rf", "--one-file-system", "--", path},
	)
}
