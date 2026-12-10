package storage

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"cortex/api/internal/types"
)

const (
	stampA = "2026-12-01_03-00-00"
	stampB = "2026-12-02_03-00-00"
)

// browseWorld builds a pool on disk: Documents (a subvolume) with a policy
// snapshot of it (p1), a whole-pool snapshot (p2) and a snapshot whose
// parent is gone (p3).
func browseWorld(t *testing.T) (*world, *Service, string) {
	t.Helper()
	m := t.TempDir()
	put := func(rel, body string) {
		p := filepath.Join(m, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	snapA := ".snapshots/p1/" + stampA
	put("Documents/docs/a.txt", "new a")
	put(snapA+"/docs/a.txt", "old a")
	put(snapA+"/docs/sub/b.txt", "old b")
	put(snapA+"/top.txt", "top")
	if err := os.Symlink("../../../../..", filepath.Join(m, snapA, "out")); err != nil {
		t.Fatal(err)
	}
	put(".snapshots/p2/"+stampB+"/x.txt", "x")
	put(".snapshots/p3/gone/y.txt", "y")

	subs := map[string]bool{m + "/Documents": true, m + "/" + snapA: true, m + "/.snapshots/p2/" + stampB: true, m + "/.snapshots/p3/gone": true}
	ro := map[string]bool{m + "/" + snapA: true, m + "/.snapshots/p2/" + stampB: true, m + "/.snapshots/p3/gone": true}
	list := strings.Join([]string{
		"ID 256 gen 1 parent 5 top level 5 parent_uuid - uuid U-DOC path Documents",
		"ID 300 gen 2 parent 5 top level 5 parent_uuid U-DOC uuid U-S1 path " + snapA,
		"ID 301 gen 3 parent 5 top level 5 parent_uuid U-TOP uuid U-S2 path .snapshots/p2/" + stampB,
		"ID 302 gen 4 parent 5 top level 5 parent_uuid U-GONE uuid U-S3 path .snapshots/p3/gone",
	}, "\n")

	w := &world{fstab: map[string]string{}}
	s := w.svc()
	s.d.Pools = func(context.Context) ([]types.Filesystem, error) {
		return []types.Filesystem{{UUID: "pro-uuid", Label: "PROBOX", Mount: m}}, nil
	}
	s.d.IsSubvolume = func(p string) (bool, error) {
		if _, err := os.Lstat(p); err != nil {
			return false, err
		}
		return subs[p], nil
	}
	s.d.Kind = pathKind
	run := s.d.Run
	s.d.Run = func(ctx context.Context, argv []string) (string, error) {
		cmd := strings.Join(argv, " ")
		switch {
		case strings.HasPrefix(cmd, "btrfs property get -ts "):
			if ro[argv[4]] {
				return "ro=true\n", nil
			}
			return "ro=false\n", nil
		case strings.HasPrefix(cmd, "btrfs subvolume list"):
			return list, nil
		case cmd == "btrfs subvolume show "+m:
			return "/\n\tName: \t\t\t<FS_TREE>\n\tUUID: \t\t\tU-TOP\n", nil
		}
		return run(ctx, argv)
	}
	return w, s, m
}

func names(es []types.SnapshotEntry) string {
	var out []string
	for _, e := range es {
		out = append(out, e.Name+":"+e.Kind)
	}
	return strings.Join(out, " ")
}

func TestBrowseSnapshot(t *testing.T) {
	testCases := []struct {
		given, when, then string
		snap, rel         string
		wantErr           error
		want, origin      string
	}{
		{"a policy snapshot of Documents", "its top is listed", "folders first, links not followed, Documents as origin", ".snapshots/p1/" + stampA, "", nil, "docs:dir out:link top.txt:file", "Documents"},
		{"a policy snapshot of Documents", "a sub folder is listed", "its files show", ".snapshots/p1/" + stampA, "docs", nil, "sub:dir a.txt:file", "Documents"},
		{"a whole-pool snapshot", "its top is listed", "the pool is the origin", ".snapshots/p2/" + stampB, "", nil, "x.txt:file", "."},
		{"a snapshot whose subvolume is gone", "its top is listed", "it lists with no origin", ".snapshots/p3/gone", "/", nil, "y.txt:file", "-"},
		{"a snapshot", "a path climbs out with ..", "it is refused", ".snapshots/p1/" + stampA, "docs/../../x", ErrInvalid, "", ""},
		{"a snapshot", "a link out of it is followed", "it is not found", ".snapshots/p1/" + stampA, "out/etc", ErrNotFound, "", ""},
		{"a snapshot", "a missing folder is listed", "it is not found", ".snapshots/p1/" + stampA, "nope", ErrNotFound, "", ""},
		{"a snapshot", "a file is listed as a folder", "it is refused", ".snapshots/p1/" + stampA, "top.txt", ErrInvalid, "", ""},
		{"a writable subvolume", "it is browsed as a snapshot", "it is refused", "Documents", "", ErrInvalid, "", ""},
		{"the pool itself", "it is browsed as a snapshot", "it is refused", "", "", ErrInvalid, "", ""},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			_, s, m := browseWorld(t)
			got, err := s.BrowseSnapshot(context.Background(), filepath.Join(m, tc.snap), tc.rel)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil || names(got.Entries) != tc.want {
				t.Fatalf("err = %v, entries = %q, want %q", err, names(got.Entries), tc.want)
			}
			want := filepath.Join(m, tc.origin)
			if tc.origin == "-" {
				want = ""
			}
			if got.Origin != want {
				t.Fatalf("origin = %q, want %q", got.Origin, want)
			}
		})
	}
}

func TestOpenDownload(t *testing.T) {
	snap := ".snapshots/p1/" + stampA
	t.Run("GIVEN a file in a snapshot: WHEN downloaded -> THEN its bytes as they were", func(t *testing.T) {
		_, s, m := browseWorld(t)
		d, err := s.OpenDownload(context.Background(), filepath.Join(m, snap), "docs/a.txt")
		var buf bytes.Buffer
		if err == nil {
			err = d.Send(&buf)
		}
		if err != nil || d.Name != "a.txt" || buf.String() != "old a" {
			t.Fatalf("err = %v, name = %q, body = %q", err, d.Name, buf.String())
		}
	})
	t.Run("GIVEN a folder in a snapshot: WHEN downloaded -> THEN a tar.gz of everything under it", func(t *testing.T) {
		_, s, m := browseWorld(t)
		d, err := s.OpenDownload(context.Background(), filepath.Join(m, snap), "docs")
		var buf bytes.Buffer
		if err == nil {
			err = d.Send(&buf)
		}
		if err != nil || d.Name != "docs.tar.gz" {
			t.Fatalf("err = %v, name = %q", err, d.Name)
		}
		gz, err := gzip.NewReader(&buf)
		if err != nil {
			t.Fatal(err)
		}
		tr := tar.NewReader(gz)
		var got []string
		for {
			h, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, h.Name)
		}
		sort.Strings(got)
		if strings.Join(got, " ") != "docs/ docs/a.txt docs/sub/ docs/sub/b.txt" {
			t.Fatalf("tar holds %v", got)
		}
	})
	testCases := []struct {
		given, when, then, rel string
		wantErr                error
	}{
		{"a link in a snapshot", "it is downloaded", "it is refused, never followed", "out", ErrInvalid},
		{"a path through a link out of the snapshot", "it is downloaded", "it is not found", "out/etc/passwd", ErrNotFound},
		{"a path with ..", "it is downloaded", "it is refused", "../p2", ErrInvalid},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			_, s, m := browseWorld(t)
			if _, err := s.OpenDownload(context.Background(), filepath.Join(m, snap), tc.rel); !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestRestoreSnapshot(t *testing.T) {
	snapA := ".snapshots/p1/" + stampA
	testCases := []struct {
		given, when, then string
		snap, rel, mode   string
		wantErr           error
		want              []string // M = the pool mount
	}{
		{"a file changed since the snapshot", "it is restored as a copy", "the old version lands beside it", snapA, "docs/a.txt", "copy", nil, []string{
			"mkdir -p M/Documents/docs",
			"cp -a --reflink=auto -- M/" + snapA + "/docs/a.txt M/Documents/docs/a (restored " + stampA + ").txt",
		}},
		{"a file changed since the snapshot", "it is restored in place", "the subvolume is snapshotted, then the file swapped", snapA, "docs/a.txt", "replace", nil, []string{
			"mkdir -p M/.snapshots/before-restore",
			"btrfs subvolume snapshot -r M/Documents M/.snapshots/before-restore/Documents-2026-11-14_03-30-00",
			"mkdir -p M/Documents/docs",
			"rm -rf --one-file-system -- M/Documents/docs/a.txt",
			"cp -a --reflink=auto -- M/" + snapA + "/docs/a.txt M/Documents/docs/a.txt",
		}},
		{"a folder deleted since the snapshot", "it is restored in place", "it is copied back, nothing removed", snapA, "docs/sub", "replace", nil, []string{
			"mkdir -p M/.snapshots/before-restore",
			"btrfs subvolume snapshot -r M/Documents M/.snapshots/before-restore/Documents-2026-11-14_03-30-00",
			"mkdir -p M/Documents/docs",
			"cp -a --reflink=auto -- M/" + snapA + "/docs/sub M/Documents/docs/sub",
		}},
		{"a whole snapshot", "it is restored as a copy", "its contents land in a new folder in the subvolume", snapA, "", "copy", nil, []string{
			"mkdir -p M/Documents/Documents (restored " + stampA + ")",
			"cp -a --reflink=auto -- M/" + snapA + "/. M/Documents/Documents (restored " + stampA + ")/",
		}},
		{"a whole-pool snapshot", "a file is restored as a copy", "it lands at the pool's top", ".snapshots/p2/" + stampB, "x.txt", "copy", nil, []string{
			"mkdir -p M",
			"cp -a --reflink=auto -- M/.snapshots/p2/" + stampB + "/x.txt M/x (restored " + stampB + ").txt",
		}},
		{"a whole snapshot", "it is restored in place", "it is refused", snapA, "", "replace", ErrInvalid, nil},
		{"a snapshot whose subvolume is gone", "a file is restored", "it is refused", ".snapshots/p3/gone", "y.txt", "copy", ErrConflict, nil},
		{"a snapshot", "a missing file is restored", "it is not found", snapA, "nope.txt", "copy", ErrNotFound, nil},
		{"a snapshot", "an unknown mode is asked", "it is refused", snapA, "top.txt", "merge", ErrInvalid, nil},
		{"a snapshot", "a path with .. is restored", "it is refused", snapA, "../p2", "copy", ErrInvalid, nil},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			w, s, m := browseWorld(t)
			_, err := s.RestoreSnapshot(context.Background(), types.SnapshotRestoreRequest{Snapshot: filepath.Join(m, tc.snap), Path: tc.rel, Mode: tc.mode})
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) || len(w.ran) != 0 {
					t.Fatalf("err = %v, ran = %v; want %v and nothing run", err, w.ran, tc.wantErr)
				}
				return
			}
			want := strings.ReplaceAll(strings.Join(tc.want, "\n"), "M", m)
			if err != nil || strings.Join(w.ran, "\n") != want {
				t.Fatalf("err = %v, ran:\n%s\nwant:\n%s", err, strings.Join(w.ran, "\n"), want)
			}
		})
	}
	t.Run("GIVEN a copy restored before: WHEN restored as a copy again -> THEN it is refused", func(t *testing.T) {
		w, s, m := browseWorld(t)
		if err := os.WriteFile(filepath.Join(m, "Documents/docs/a (restored "+stampA+").txt"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := s.RestoreSnapshot(context.Background(), types.SnapshotRestoreRequest{Snapshot: filepath.Join(m, snapA), Path: "docs/a.txt", Mode: "copy"})
		if !errors.Is(err, ErrConflict) || len(w.ran) != 0 {
			t.Fatalf("err = %v, ran = %v", err, w.ran)
		}
	})
}
