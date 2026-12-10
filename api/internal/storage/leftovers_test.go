package storage

import (
	"context"
	"errors"
	"strings"
	"testing"

	"cortex/api/internal/types"
)

// leftWorld is a PROBOX with Documents converted (its original kept aside) and
// a stray .before-subvolume whose subvolume is gone.
func leftWorld(units, find string) (*world, *Service) {
	w := &world{fstab: map[string]string{}}
	fs := newFS()
	fs.subvols["/mnt/PROBOX/Documents"] = true
	fs.subvols["/mnt/PROBOX/Documents.before-subvolume"] = false
	fs.subvols["/mnt/PROBOX/Old.before-subvolume"] = false
	fs.subvols["/mnt/PROBOX/Snap.before-subvolume"] = true
	s := w.snapSvc(fs)
	run := s.d.Run
	s.d.Run = func(ctx context.Context, argv []string) (string, error) {
		cmd := strings.Join(argv, " ")
		switch {
		case strings.HasPrefix(cmd, "systemctl list-units"):
			return units, nil
		case strings.HasPrefix(cmd, "find "):
			return find, nil
		case strings.HasPrefix(cmd, "du -s --inodes /mnt/PROBOX/Documents.before-subvolume"):
			return "1200\t/x\n", nil
		case strings.HasPrefix(cmd, "du -s --inodes"):
			return "1200\t/x\n", nil
		case strings.HasPrefix(cmd, "du -s -b --apparent-size /mnt/PROBOX/Documents.before-subvolume"):
			return "5000\t/x\n", nil
		case strings.HasPrefix(cmd, "du -s -b"):
			return "4000\t/x\n", nil
		}
		return run(ctx, argv)
	}
	return w, s
}

func TestLeftovers(t *testing.T) {
	find := "/mnt/PROBOX/Documents.before-subvolume\n/mnt/PROBOX/Old.before-subvolume\n"
	testCases := []struct {
		given, when, then string
		units             string
		check             func(t *testing.T, got []types.Leftover)
	}{
		{"one finished conversion and one orphan", "the pool is listed", "both show, only the first with its subvolume", "",
			func(t *testing.T, got []types.Leftover) {
				if len(got) != 2 || !got[0].SubvolumeOK || got[1].SubvolumeOK || got[0].Subvolume != "/mnt/PROBOX/Documents" {
					t.Fatalf("got %+v", got)
				}
			}},
		{"a removal running", "the pool is listed", "Documents shows as removing", rmUnitKey("/mnt/PROBOX/Documents.before-subvolume") + "-1.service loaded active running Remove x\n",
			func(t *testing.T, got []types.Leftover) {
				if !got[0].Removing || got[1].Removing {
					t.Fatalf("got %+v", got)
				}
			}},
		{"a removal that failed", "the pool is listed", "Documents carries the failure", rmUnitKey("/mnt/PROBOX/Documents.before-subvolume") + "-1.service loaded failed failed Remove x\n",
			func(t *testing.T, got []types.Leftover) {
				if got[0].Removing || !strings.Contains(got[0].RemoveError, "failed") {
					t.Fatalf("got %+v", got)
				}
			}},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			_, s := leftWorld(tc.units, find)
			got, err := s.Leftovers(context.Background(), "/mnt/PROBOX")
			if err != nil {
				t.Fatal(err)
			}
			tc.check(t, got.Leftovers)
		})
	}
	t.Run("GIVEN a path that is not a pool: WHEN listed -> THEN it is refused", func(t *testing.T) {
		_, s := leftWorld("", find)
		if _, err := s.Leftovers(context.Background(), "/mnt/PROBOX/Documents"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestCompareLeftover(t *testing.T) {
	_, s := leftWorld("", "")
	got, err := s.CompareLeftover(context.Background(), "/mnt/PROBOX/Documents.before-subvolume")
	if err != nil || got.Items != 1200 || got.SubItems != 1200 || got.Bytes != 5000 || got.SubBytes != 4000 || got.Match {
		t.Fatalf("GIVEN a subvolume that lost 1000 bytes: WHEN compared -> THEN both sides and no match; got %+v, %v", got, err)
	}
}

func TestRemoveLeftover(t *testing.T) {
	key := rmUnitKey("/mnt/PROBOX/Documents.before-subvolume")
	testCases := []struct {
		given, when, then string
		path, confirm     string
		units             string
		wantErr           error
		want              []string
	}{
		{"a finished conversion", "removal is confirmed", "the subvolume is snapshotted, then the folder removed in the background",
			"/mnt/PROBOX/Documents.before-subvolume", "Documents.before-subvolume", "", nil, []string{
				"mkdir -p /mnt/PROBOX/.snapshots/before-cleanup",
				"btrfs subvolume snapshot -r /mnt/PROBOX/Documents /mnt/PROBOX/.snapshots/before-cleanup/Documents-2026-11-14_03-30-00",
				"systemd-run --unit=" + key + "-1794652200 --description=Remove /mnt/PROBOX/Documents.before-subvolume rm -rf --one-file-system -- /mnt/PROBOX/Documents.before-subvolume",
			}},
		{"a finished conversion", "the wrong name is typed", "it is refused", "/mnt/PROBOX/Documents.before-subvolume", "Documents", "", ErrInvalid, nil},
		{"the subvolume itself", "it is asked for removal", "it is refused", "/mnt/PROBOX/Documents", "Documents", "", ErrInvalid, nil},
		{"an orphan whose subvolume is gone", "removal is confirmed", "it is left alone", "/mnt/PROBOX/Old.before-subvolume", "Old.before-subvolume", "", ErrConflict, nil},
		{"a subvolume named like an original", "removal is confirmed", "it is refused", "/mnt/PROBOX/Snap.before-subvolume", "Snap.before-subvolume", "", ErrInvalid, nil},
		{"a removal already running", "removal is confirmed again", "it is refused", "/mnt/PROBOX/Documents.before-subvolume", "Documents.before-subvolume",
			key + "-1.service loaded active running Remove x\n", ErrConflict, nil},
		{"a path with ..", "removal is asked", "it is refused", "/mnt/PROBOX/x/../Documents.before-subvolume/..", "..", "", ErrInvalid, nil},
		{"a missing original", "removal is asked", "it is not found", "/mnt/PROBOX/Gone.before-subvolume", "Gone.before-subvolume", "", ErrNotFound, nil},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			w, s := leftWorld(tc.units, "")
			_, err := s.RemoveLeftover(context.Background(), types.LeftoverRemoveRequest{Path: tc.path, Confirm: tc.confirm})
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) || len(w.ran) != 0 {
					t.Fatalf("err = %v, ran = %v; want %v and nothing run", err, w.ran, tc.wantErr)
				}
				return
			}
			if err != nil || strings.Join(w.ran, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("err = %v, ran:\n%s\nwant:\n%s", err, strings.Join(w.ran, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}
