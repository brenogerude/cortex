package pools

import (
	"context"
	"errors"
	"strings"
	"testing"

	"cortex/api/internal/types"
)

// tank on /mnt/tank holds: media, media/photos (nested), a read-only
// snapshot under .snapshots and a writable copy of media.
const tankList = `ID 256 gen 40 parent 5 top level 5 parent_uuid - uuid aaa path media
ID 257 gen 41 parent 256 top level 256 parent_uuid - uuid bbb path media/photos
ID 258 gen 42 parent 5 top level 5 parent_uuid aaa uuid ccc path .snapshots/p1/2026-12-09_03-00-00
ID 259 gen 43 parent 5 top level 5 parent_uuid aaa uuid ddd path media-copy
ID 260 gen 44 parent 5 top level 5 parent_uuid - uuid eee path docs
`
const tankRO = "ID 258 gen 42 top level 5 path .snapshots/p1/2026-12-09_03-00-00\n"

func subvolSvc(w *world) *Service {
	s := w.svc()
	run := s.d.Run
	made := "" // subvolumes created or snapshotted by this test, as list lines
	s.d.Run = func(ctx context.Context, argv []string) (string, error) {
		cmd := strings.Join(argv, " ")
		switch {
		case strings.HasPrefix(cmd, "btrfs subvolume create"), strings.HasPrefix(cmd, "btrfs subvolume snapshot"):
			out, err := run(ctx, argv)
			if err == nil {
				made += "ID 400 gen 60 parent 5 top level 5 parent_uuid - uuid zzz path " + strings.TrimPrefix(argv[len(argv)-1], "/mnt/tank/") + "\n"
			}
			return out, err
		case strings.HasPrefix(cmd, "btrfs subvolume list -r"):
			return tankRO, nil
		case strings.HasPrefix(cmd, "btrfs subvolume list"):
			return tankList + made, nil
		case strings.HasPrefix(cmd, "btrfs subvolume get-default"):
			return "ID 5 (FS_TREE)\n", nil
		}
		return run(ctx, argv)
	}
	return s
}

func TestSubvolumes(t *testing.T) {
	testCases := []struct {
		given, when, then string
		uuid              string
		wantErr           error
		check             func(t *testing.T, got types.PoolSubvolumes)
	}{
		{"a mounted pool", "its subvolumes are listed", "each carries its path, snapshot and read-only flags", "tank-uuid", nil, func(t *testing.T, got types.PoolSubvolumes) {
			if len(got.Subvolumes) != 5 || got.Mount != "/mnt/tank" {
				t.Fatalf("got %+v", got)
			}
			by := map[string]types.Subvolume{}
			for _, sv := range got.Subvolumes {
				by[sv.Rel] = sv
			}
			snap := by[".snapshots/p1/2026-12-09_03-00-00"]
			if !snap.Snapshot || !snap.ReadOnly || snap.Path != "/mnt/tank/.snapshots/p1/2026-12-09_03-00-00" {
				t.Fatalf("snapshot = %+v", snap)
			}
			if m := by["media"]; m.Snapshot || m.ReadOnly || m.Default || m.ID != 256 {
				t.Fatalf("media = %+v", m)
			}
			if by["media/photos"].Parent != 256 || !by["media-copy"].Snapshot {
				t.Fatalf("nested/copy = %+v %+v", by["media/photos"], by["media-copy"])
			}
		}},
		{"a pool that is not mounted", "its subvolumes are listed", "it asks to mount it", "off-uuid", ErrConflict, nil},
		{"an unknown pool", "its subvolumes are listed", "it is not found", "nope", ErrNotFound, nil},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			got, err := subvolSvc(newWorld()).Subvolumes(context.Background(), tc.uuid)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			tc.check(t, got)
		})
	}
}

func TestSubvolumeLanded(t *testing.T) {
	testCases := []struct {
		given, when, then string
		listAfter         bool // btrfs lists the new subvolume once created
		wantErr           string
	}{
		{"btrfs lists the new subvolume", "a subvolume is created", "it succeeds", true, ""},
		{"the create exits 0 but nothing is listed", "a subvolume is created", "the result carries the error", false, "does not list backups as a subvolume of tank"},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			w := newWorld()
			s := subvolSvc(w)
			if !tc.listAfter {
				list := s.d.Run
				s.d.Run = func(ctx context.Context, argv []string) (string, error) {
					if strings.HasPrefix(strings.Join(argv, " "), "btrfs subvolume list -p") {
						return tankList, nil // the create left nothing behind
					}
					return list(ctx, argv)
				}
			}
			res, err := s.CreateSubvolume(context.Background(), "tank-uuid", types.SubvolumeRequest{Rel: "backups"})
			if err != nil || !strings.Contains(res.Error, tc.wantErr) || (tc.wantErr == "" && res.Error != "") {
				t.Fatalf("err = %v, res.Error = %q, want %q", err, res.Error, tc.wantErr)
			}
		})
	}
}

func TestSubvolumeTargetTaken(t *testing.T) {
	testCases := []struct {
		given, when, then string
		act               func(s *Service) (types.PoolResult, error)
		wantErr           string
	}{
		{"Documents is a plain folder", "a subvolume named Documents is created", "it is refused with a convert hint",
			func(s *Service) (types.PoolResult, error) {
				return s.CreateSubvolume(context.Background(), "tank-uuid", types.SubvolumeRequest{Rel: "Documents"})
			}, "Documents already exists as a plain folder; convert it"},
		{"Documents is a plain folder", "a snapshot is taken into it", "it is refused, not nested inside",
			func(s *Service) (types.PoolResult, error) {
				return s.SnapshotSubvolume(context.Background(), "tank-uuid", types.SubvolumeRequest{Rel: "docs", Target: "Documents"})
			}, "Documents already exists; pick a new name"},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			s := subvolSvc(newWorld())
			s.d.Exists = func(p string) bool { return p == "/mnt/tank/Documents" }
			res, err := tc.act(s)
			if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), tc.wantErr) || len(res.Steps) != 0 {
				t.Fatalf("err = %v, steps = %v, want conflict %q", err, res.Steps, tc.wantErr)
			}
		})
	}
}

func TestSubvolumeActions(t *testing.T) {
	type act func(s *Service) (types.PoolResult, error)
	ctx := context.Background()
	testCases := []struct {
		given, when, then string
		do                act
		wantErr           error
		wantRan           []string
	}{
		{"a free name", "a subvolume is created", "it is made at the top level", func(s *Service) (types.PoolResult, error) {
			return s.CreateSubvolume(ctx, "tank-uuid", types.SubvolumeRequest{Rel: "backups"})
		}, nil, []string{"btrfs subvolume create /mnt/tank/backups"}},
		{"a nested free name", "a subvolume is created", "its parent folders are made first", func(s *Service) (types.PoolResult, error) {
			return s.CreateSubvolume(ctx, "tank-uuid", types.SubvolumeRequest{Rel: "shares/family"})
		}, nil, []string{"mkdir -p /mnt/tank/shares", "btrfs subvolume create /mnt/tank/shares/family"}},
		{"an existing subvolume name", "a subvolume is created", "it is refused", func(s *Service) (types.PoolResult, error) {
			return s.CreateSubvolume(ctx, "tank-uuid", types.SubvolumeRequest{Rel: "media"})
		}, ErrConflict, nil},
		{"a path climbing out of the pool", "a subvolume is created", "it is refused", func(s *Service) (types.PoolResult, error) {
			return s.CreateSubvolume(ctx, "tank-uuid", types.SubvolumeRequest{Rel: "../etc"})
		}, ErrInvalid, nil},
		{"a hidden name", "a subvolume is created", "it is refused (reserved for Cortex)", func(s *Service) (types.PoolResult, error) {
			return s.CreateSubvolume(ctx, "tank-uuid", types.SubvolumeRequest{Rel: ".snapshots/x"})
		}, ErrInvalid, nil},
		{"a subvolume", "a read-only snapshot is taken", "btrfs snapshots it with -r", func(s *Service) (types.PoolResult, error) {
			return s.SnapshotSubvolume(ctx, "tank-uuid", types.SubvolumeRequest{Rel: "docs", Target: "docs-before-cleanup", ReadOnly: true})
		}, nil, []string{"btrfs subvolume snapshot -r /mnt/tank/docs /mnt/tank/docs-before-cleanup"}},
		{"the whole pool", "a writable snapshot is taken", "the top level is the source", func(s *Service) (types.PoolResult, error) {
			return s.SnapshotSubvolume(ctx, "tank-uuid", types.SubvolumeRequest{Rel: "/", Target: "copies/all"})
		}, nil, []string{"mkdir -p /mnt/tank/copies", "btrfs subvolume snapshot /mnt/tank /mnt/tank/copies/all"}},
		{"a plain folder as source", "a snapshot is taken", "it is not found", func(s *Service) (types.PoolResult, error) {
			return s.SnapshotSubvolume(ctx, "tank-uuid", types.SubvolumeRequest{Rel: "music", Target: "music-copy"})
		}, ErrNotFound, nil},
		{"a read-only policy snapshot", "it is made writable", "the ro property is cleared", func(s *Service) (types.PoolResult, error) {
			return s.SetSubvolumeReadOnly(ctx, "tank-uuid", types.SubvolumeRequest{Rel: ".snapshots/p1/2026-12-09_03-00-00", ReadOnly: false})
		}, nil, []string{"btrfs property set -ts /mnt/tank/.snapshots/p1/2026-12-09_03-00-00 ro false"}},
		{"a path climbing out of the pool", "it is deleted", "it is refused", func(s *Service) (types.PoolResult, error) {
			return s.DeleteSubvolume(ctx, "tank-uuid", types.SubvolumeRequest{Rel: "../x", Confirm: "../x"})
		}, ErrInvalid, nil},
		{"a writable subvolume", "it is made read-only", "the ro property is set", func(s *Service) (types.PoolResult, error) {
			return s.SetSubvolumeReadOnly(ctx, "tank-uuid", types.SubvolumeRequest{Rel: "docs", ReadOnly: true})
		}, nil, []string{"btrfs property set -ts /mnt/tank/docs ro true"}},
		{"a writable subvolume", "it is made writable again", "it is refused as a no-op", func(s *Service) (types.PoolResult, error) {
			return s.SetSubvolumeReadOnly(ctx, "tank-uuid", types.SubvolumeRequest{Rel: "docs", ReadOnly: false})
		}, ErrConflict, nil},
		{"a leaf subvolume with its name typed", "it is deleted", "btrfs deletes it", func(s *Service) (types.PoolResult, error) {
			return s.DeleteSubvolume(ctx, "tank-uuid", types.SubvolumeRequest{Rel: "media-copy", Confirm: "media-copy"})
		}, nil, []string{"btrfs subvolume delete /mnt/tank/media-copy"}},
		{"a leaf subvolume without its name typed", "it is deleted", "it asks for the name", func(s *Service) (types.PoolResult, error) {
			return s.DeleteSubvolume(ctx, "tank-uuid", types.SubvolumeRequest{Rel: "media-copy"})
		}, ErrInvalid, nil},
		{"a subvolume holding another", "it is deleted", "it is refused", func(s *Service) (types.PoolResult, error) {
			return s.DeleteSubvolume(ctx, "tank-uuid", types.SubvolumeRequest{Rel: "media", Confirm: "media"})
		}, ErrConflict, nil},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			w := newWorld()
			res, err := tc.do(subvolSvc(w))
			var ran []string
			for _, c := range w.ran {
				if !strings.HasPrefix(c, "btrfs subvolume list") && !strings.HasPrefix(c, "btrfs subvolume get-default") {
					ran = append(ran, c)
				}
			}
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) || len(ran) != 0 {
					t.Fatalf("err = %v, ran = %v; want %v and nothing run", err, ran, tc.wantErr)
				}
				return
			}
			if err != nil || res.Error != "" || strings.Join(ran, "\n") != strings.Join(tc.wantRan, "\n") {
				t.Fatalf("err = %v, res = %+v\nran:\n%s\nwant:\n%s", err, res, strings.Join(ran, "\n"), strings.Join(tc.wantRan, "\n"))
			}
		})
	}
}
