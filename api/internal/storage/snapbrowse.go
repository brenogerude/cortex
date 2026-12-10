package storage

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/btrfs"
)

// Snapshots as a file history: browse a read-only snapshot like a folder
// tree, download a file or folder from it, and restore it into the live
// subvolume the snapshot was taken of. Every read goes through an os.Root
// opened on the snapshot, so no path (.., a symlink) can leave it.

const (
	maxEntries = 5000             // one folder listing
	restoreDir = "before-restore" // under .snapshots: the safety snapshots
)

// checkSnapshot validates raw as a read-only snapshot on a mounted pool and
// returns its clean path and pool mount.
func (s *Service) checkSnapshot(ctx context.Context, raw string) (string, string, error) {
	if !filepath.IsAbs(raw) {
		return "", "", fmt.Errorf("%w: snapshot path must be absolute", ErrInvalid)
	}
	snap := filepath.Clean(raw)
	mount, err := s.poolOf(ctx, snap)
	if err != nil {
		return "", "", err
	}
	if mount == "" || snap == mount {
		return "", "", fmt.Errorf("%w: %s is not a snapshot on a mounted pool", ErrInvalid, snap)
	}
	if sub, err := s.d.IsSubvolume(snap); err != nil {
		return "", "", fmt.Errorf("%w: %s does not exist", ErrNotFound, snap)
	} else if !sub {
		return "", "", fmt.Errorf("%w: %s is not a snapshot", ErrInvalid, snap)
	}
	out, err := s.d.Run(ctx, []string{"btrfs", "property", "get", "-ts", snap, "ro"})
	if err != nil || strings.TrimSpace(out) != "ro=true" {
		return "", "", fmt.Errorf("%w: %s is not a read-only snapshot", ErrInvalid, snap)
	}
	return snap, mount, nil
}

// inside cleans a path inside a snapshot: "" and "." are its top; anything
// absolute or climbing out is refused.
func inside(rel string) (string, error) {
	rel = strings.Trim(filepath.ToSlash(rel), "/")
	if rel == "" || rel == "." {
		return "", nil
	}
	if !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%w: %s is not a path inside the snapshot", ErrInvalid, rel)
	}
	return path.Clean(rel), nil
}

// origin finds the live subvolume snap was taken of, from btrfs's parent
// uuid: another subvolume's path, the pool's top level, or "" when the
// snapshot has no parent or its parent is gone.
func (s *Service) origin(ctx context.Context, snap, mount string) string {
	text, err := s.d.Run(ctx, btrfs.SubvolumeListArgv(mount, false))
	if err != nil {
		return ""
	}
	list := btrfs.ParseSubvolumeList(text)
	rel, _ := filepath.Rel(mount, snap)
	parent := ""
	for _, e := range list {
		if e.Rel == rel {
			parent = e.ParentUUID
		}
	}
	if parent == "" {
		return ""
	}
	for _, e := range list {
		if e.UUID == parent {
			return filepath.Join(mount, e.Rel)
		}
	}
	top, err := s.d.Run(ctx, []string{"btrfs", "subvolume", "show", mount})
	if err == nil && showUUID(top) == parent {
		return mount
	}
	return ""
}

// showUUID reads the "UUID:" line of `btrfs subvolume show`.
func showUUID(text string) string {
	for _, line := range strings.Split(text, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if ok && k == "UUID" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func kindOf(m fs.FileMode) string {
	switch {
	case m.IsDir():
		return "dir"
	case m.IsRegular():
		return "file"
	case m&fs.ModeSymlink != 0:
		return "link"
	}
	return "other"
}

// BrowseSnapshot lists one folder of a snapshot: folders first, then by name.
func (s *Service) BrowseSnapshot(ctx context.Context, rawSnap, rawRel string) (types.SnapshotBrowse, error) {
	out := types.SnapshotBrowse{Snapshot: rawSnap, Entries: []types.SnapshotEntry{}}
	snap, mount, err := s.checkSnapshot(ctx, rawSnap)
	if err != nil {
		return out, err
	}
	rel, err := inside(rawRel)
	if err != nil {
		return out, err
	}
	root, err := os.OpenRoot(snap)
	if err != nil {
		return out, fmt.Errorf("open %s: %w", snap, err)
	}
	defer root.Close()
	dir, err := root.Open(orDot(rel))
	if err != nil {
		return out, fmt.Errorf("%w: %s is not in the snapshot", ErrNotFound, rel)
	}
	defer dir.Close()
	ents, err := dir.ReadDir(-1)
	if err != nil {
		return out, fmt.Errorf("%w: %s is not a folder", ErrInvalid, rel)
	}
	out.Snapshot, out.Path, out.Origin = snap, rel, s.origin(ctx, snap, mount)
	sort.Slice(ents, func(i, j int) bool {
		di, dj := ents[i].IsDir(), ents[j].IsDir()
		if di != dj {
			return di
		}
		return strings.ToLower(ents[i].Name()) < strings.ToLower(ents[j].Name())
	})
	if len(ents) > maxEntries {
		ents, out.Truncated = ents[:maxEntries], true
	}
	for _, e := range ents {
		en := types.SnapshotEntry{Name: e.Name(), Kind: kindOf(e.Type())}
		if info, err := e.Info(); err == nil {
			en.Modified = info.ModTime().UTC().Format(time.RFC3339)
			if en.Kind == "file" {
				en.Size = info.Size()
			}
		}
		out.Entries = append(out.Entries, en)
	}
	return out, nil
}

func orDot(rel string) string {
	if rel == "" {
		return "."
	}
	return rel
}

// SnapshotDownload is a file or folder ready to stream out of a snapshot.
type SnapshotDownload struct {
	Name        string // the file name a browser should save
	ContentType string
	Size        int64 // bytes of a file, -1 for a folder archive
	write       func(io.Writer) error
	close       func()
}

// Send streams the download to w and releases it.
func (d *SnapshotDownload) Send(w io.Writer) error {
	defer d.close()
	return d.write(w)
}

// OpenDownload opens a file (sent as is) or a folder (sent as a .tar.gz) in
// a snapshot. The caller must call Send.
func (s *Service) OpenDownload(ctx context.Context, rawSnap, rawRel string) (*SnapshotDownload, error) {
	snap, _, err := s.checkSnapshot(ctx, rawSnap)
	if err != nil {
		return nil, err
	}
	rel, err := inside(rawRel)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(snap)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", snap, err)
	}
	info, err := root.Lstat(orDot(rel))
	if err != nil {
		root.Close()
		return nil, fmt.Errorf("%w: %s is not in the snapshot", ErrNotFound, rel)
	}
	name := path.Base(orDot(rel))
	if rel == "" {
		name = filepath.Base(snap)
	}
	switch {
	case info.Mode().IsRegular():
		f, err := root.Open(rel)
		if err != nil {
			root.Close()
			return nil, fmt.Errorf("open %s: %w", rel, err)
		}
		return &SnapshotDownload{Name: name, ContentType: "application/octet-stream", Size: info.Size(),
			write: func(w io.Writer) error { _, err := io.Copy(w, f); return err },
			close: func() { f.Close(); root.Close() }}, nil
	case info.IsDir():
		sub, err := root.OpenRoot(orDot(rel))
		if err != nil {
			root.Close()
			return nil, fmt.Errorf("open %s: %w", rel, err)
		}
		return &SnapshotDownload{Name: name + ".tar.gz", ContentType: "application/gzip", Size: -1,
			write: func(w io.Writer) error { return tarFolder(w, sub.FS(), name) },
			close: func() { sub.Close(); root.Close() }}, nil
	}
	root.Close()
	return nil, fmt.Errorf("%w: %s is neither a file nor a folder", ErrInvalid, rel)
}

// tarFolder writes every entry under fsys as a gzip'd tar, prefixed by top.
// Links are stored as links, never followed.
func tarFolder(w io.Writer, fsys fs.FS, top string) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		link := ""
		if d.Type()&fs.ModeSymlink != 0 {
			if link, err = fs.ReadLink(fsys, p); err != nil {
				return err
			}
		} else if !d.IsDir() && !d.Type().IsRegular() {
			return nil // devices, sockets, fifos: not data
		}
		h, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		h.Name = path.Join(top, p)
		if d.IsDir() {
			h.Name += "/"
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		f, err := fsys.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(tw, f)
		return err
	})
	if err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

// restoredName names a copy restored beside the current one:
// "report (restored 2026-12-09_03-00-00).pdf".
func restoredName(name, stamp string) string {
	ext := path.Ext(name)
	if ext == name || len(ext) > 8 || strings.Contains(ext, " ") {
		ext = ""
	}
	return strings.TrimSuffix(name, ext) + " (restored " + stamp + ")" + ext
}

// RestoreSnapshot brings a file or folder from a snapshot back into the
// subvolume it was taken of. "copy" never overwrites: it lands beside the
// current one under a new name. "replace" snapshots the live subvolume
// first (.snapshots/before-restore), then swaps the item for the snapshot's.
func (s *Service) RestoreSnapshot(ctx context.Context, r types.SnapshotRestoreRequest) (types.StorageResult, error) {
	none := types.StorageResult{Steps: []types.PoolStep{}}
	snap, mount, err := s.checkSnapshot(ctx, r.Snapshot)
	if err != nil {
		return none, err
	}
	rel, err := inside(r.Path)
	if err != nil {
		return none, err
	}
	if r.Mode != "copy" && r.Mode != "replace" {
		return none, fmt.Errorf("%w: mode must be copy or replace", ErrInvalid)
	}
	if rel == "" && r.Mode == "replace" {
		return none, fmt.Errorf("%w: the whole snapshot can only be restored as a copy", ErrInvalid)
	}
	src := filepath.Join(snap, filepath.FromSlash(rel))
	if s.d.Kind(src) == "" {
		return none, fmt.Errorf("%w: %s is not in the snapshot", ErrNotFound, rel)
	}
	org := s.origin(ctx, snap, mount)
	if org == "" {
		return none, fmt.Errorf("%w: the subvolume this snapshot was taken of is gone; download the files instead", ErrConflict)
	}
	if org == mount && (rel == snapDir || strings.HasPrefix(rel, snapDir+"/")) {
		return none, fmt.Errorf("%w: the snapshots folder cannot be restored", ErrInvalid)
	}
	stamp := filepath.Base(snap)
	target := filepath.Join(org, filepath.FromSlash(rel))
	if rel == "" {
		target = org
	}
	parent := filepath.Dir(target)
	if r.Mode == "copy" {
		name := filepath.Base(target)
		if rel == "" {
			name = filepath.Base(org)
			if org == mount {
				name = "pool"
			}
		}
		dst := filepath.Join(parent, restoredName(name, stamp))
		if rel == "" {
			dst = filepath.Join(org, restoredName(name, stamp))
		}
		if s.d.Kind(dst) != "" {
			return none, fmt.Errorf("%w: %s already exists; it was restored before", ErrConflict, dst)
		}
		from := src
		if rel == "" {
			from = snap + "/." // the snapshot's contents, into a new folder
			return s.run(ctx, "restore "+snap+" as a copy",
				[]string{"mkdir", "-p", dst},
				[]string{"cp", "-a", "--reflink=auto", "--", from, dst + "/"})
		}
		return s.run(ctx, "restore "+src+" as a copy",
			[]string{"mkdir", "-p", parent},
			[]string{"cp", "-a", "--reflink=auto", "--", from, dst})
	}
	orgRel, _ := filepath.Rel(mount, org)
	if org == mount {
		orgRel = "pool"
	}
	dir := filepath.Join(mount, snapDir, restoreDir)
	safety := filepath.Join(dir, strings.ReplaceAll(orgRel, "/", "_")+"-"+s.d.Now().Format(stampLayout))
	steps := [][]string{{"mkdir", "-p", dir}, btrfs.SnapshotArgv(org, safety), {"mkdir", "-p", parent}}
	if s.d.Kind(target) != "" {
		steps = append(steps, []string{"rm", "-rf", "--one-file-system", "--", target})
	}
	steps = append(steps, []string{"cp", "-a", "--reflink=auto", "--", src, target})
	return s.run(ctx, "restore "+src+" in place", steps...)
}
