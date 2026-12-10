package storage

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
)

// fsWorld is the pool's folders as the snapshot code sees them: PROBOX has a
// subvolume "media", a plain folder "docs", and policy snapshot folders.
type fsWorld struct {
	subvols map[string]bool     // path -> is a subvolume (absent = does not exist)
	files   map[string]bool     // paths that exist as plain files
	dirs    map[string][]string // folder -> child folder names
}

func newFS() *fsWorld {
	return &fsWorld{
		subvols: map[string]bool{"/mnt/PROBOX": true, "/mnt/PROBOX/media": true, "/mnt/PROBOX/docs": false},
		files:   map[string]bool{"/mnt/PROBOX/notes.txt": true},
		dirs:    map[string][]string{},
	}
}

func (w *world) snapSvc(fs *fsWorld) *Service {
	s := w.svc()
	s.d.IsSubvolume = func(p string) (bool, error) {
		sub, ok := fs.subvols[p]
		if !ok {
			return false, errors.New("no such file or directory")
		}
		return sub, nil
	}
	s.d.ListDir = func(p string) ([]string, error) { return fs.dirs[p], nil }
	s.d.Kind = func(p string) string {
		switch {
		case fs.files[p]:
			return "other"
		case func() bool { _, ok := fs.subvols[p]; return ok }():
			return "dir"
		}
		return ""
	}
	return s
}

func at(h, m int, day int) time.Time { return time.Date(2026, 11, day, h, m, 0, 0, time.Local) }

func TestSnapDue(t *testing.T) {
	daily := types.SnapshotPolicy{Enabled: true, Every: 1, Unit: "days", Hour: 3}
	testCases := []struct {
		given, when, then string
		p                 types.SnapshotPolicy
		last, now         time.Time
		want              bool
	}{
		{"an hourly policy last run 55 min ago", "it ticks", "it runs (inside the slack)", types.SnapshotPolicy{Enabled: true, Every: 1, Unit: "hours"}, at(2, 0, 14), at(2, 55, 14), true},
		{"an hourly policy last run 30 min ago", "it ticks", "it waits", types.SnapshotPolicy{Enabled: true, Every: 1, Unit: "hours"}, at(2, 0, 14), at(2, 30, 14), false},
		{"a daily 03:00 policy never run", "it ticks at 03:05", "it runs", daily, time.Time{}, at(3, 5, 14), true},
		{"a daily 03:00 policy never run", "it ticks at 04:05", "it waits for its hour", daily, time.Time{}, at(4, 5, 14), false},
		{"a daily 03:00 policy run yesterday 03:04", "it ticks at 03:00", "it runs", daily, at(3, 4, 13), at(3, 0, 14), true},
		{"a daily 03:00 policy run today 03:00", "it ticks at 03:05", "it does not run twice", daily, at(3, 0, 14), at(3, 5, 14), false},
		{"a 2-week policy run 10 days ago", "it ticks in its hour", "it waits", types.SnapshotPolicy{Enabled: true, Every: 2, Unit: "weeks", Hour: 3}, at(3, 0, 4), at(3, 0, 14), false},
		{"a 2-week policy run 14 days ago", "it ticks in its hour", "it runs", types.SnapshotPolicy{Enabled: true, Every: 2, Unit: "weeks", Hour: 3}, time.Date(2026, 10, 31, 3, 0, 0, 0, time.Local), at(3, 0, 14), true},
		{"a monthly policy run last month on the 14th", "it ticks in its hour", "it runs", types.SnapshotPolicy{Enabled: true, Every: 1, Unit: "months", Hour: 3}, time.Date(2026, 10, 14, 3, 0, 0, 0, time.Local), at(3, 0, 14), true},
		{"a disabled policy never run", "it ticks in its hour", "it does nothing", types.SnapshotPolicy{Every: 1, Unit: "days", Hour: 3}, time.Time{}, at(3, 0, 14), false},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			if got := snapDue(tc.p, tc.last, tc.now); got != tc.want {
				t.Fatalf("snapDue = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSnapNext(t *testing.T) {
	testCases := []struct {
		given, when, then string
		p                 types.SnapshotPolicy
		last, now         time.Time
		want              time.Time
	}{
		{"a daily 03:00 policy never run", "asked at 01:00", "it runs today at 03:00", types.SnapshotPolicy{Every: 1, Unit: "days", Hour: 3}, time.Time{}, at(1, 0, 14), at(3, 0, 14)},
		{"a daily 03:00 policy never run", "asked at 05:00", "it runs tomorrow at 03:00", types.SnapshotPolicy{Every: 1, Unit: "days", Hour: 3}, time.Time{}, at(5, 0, 14), at(3, 0, 15)},
		{"a monthly 03:00 policy run on the 1st", "asked on the 14th", "it runs on the 1st of next month", types.SnapshotPolicy{Every: 1, Unit: "months", Hour: 3}, at(3, 0, 1), at(5, 0, 14), time.Date(2026, 12, 1, 3, 0, 0, 0, time.Local)},
		{"a 6-hour policy run at 02:00", "asked at 03:00", "it runs at 07:50 (less the slack)", types.SnapshotPolicy{Every: 6, Unit: "hours"}, at(2, 0, 14), at(3, 0, 14), at(7, 50, 14)},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			if got := snapNext(tc.p, tc.last, tc.now); !got.Equal(tc.want) {
				t.Fatalf("snapNext = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSavePolicy(t *testing.T) {
	ok := types.SnapshotPolicy{Path: "/mnt/PROBOX/media", Enabled: true, Every: 1, Unit: "days", Hour: 3, Keep: 7}
	with := func(f func(*types.SnapshotPolicy)) types.SnapshotPolicy { p := ok; f(&p); return p }
	testCases := []struct {
		given, when, then string
		p                 types.SnapshotPolicy
		wantErr           error
		errText           string
	}{
		{"a subvolume folder", "a policy is saved", "it is created with the folder name", ok, nil, ""},
		{"the top of the pool", "a policy is saved", "it is created with the pool folder name", with(func(p *types.SnapshotPolicy) { p.Path = "/mnt/PROBOX/" }), nil, ""},
		{"a plain folder", "a policy is saved", "it asks for a conversion", with(func(p *types.SnapshotPolicy) { p.Path = "/mnt/PROBOX/docs" }), ErrInvalid, "convert it to a subvolume"},
		{"a missing folder", "a policy is saved", "it is refused", with(func(p *types.SnapshotPolicy) { p.Path = "/mnt/PROBOX/gone" }), ErrInvalid, "does not exist"},
		{"a folder off the pools", "a policy is saved", "it is refused", with(func(p *types.SnapshotPolicy) { p.Path = "/etc" }), ErrInvalid, "not on a mounted pool"},
		{"a relative path", "a policy is saved", "it is refused", with(func(p *types.SnapshotPolicy) { p.Path = "media" }), ErrInvalid, "absolute"},
		{"the snapshots folder", "a policy is saved", "it is refused", with(func(p *types.SnapshotPolicy) { p.Path = "/mnt/PROBOX/.snapshots/x" }), ErrInvalid, "snapshots folder"},
		{"an unknown unit", "a policy is saved", "it is refused", with(func(p *types.SnapshotPolicy) { p.Unit = "fortnights" }), ErrInvalid, "unit"},
		{"keep 0", "a policy is saved", "it is refused", with(func(p *types.SnapshotPolicy) { p.Keep = 0 }), ErrInvalid, "keep"},
		{"an unknown id", "a policy is saved", "it is not found", with(func(p *types.SnapshotPolicy) { p.ID = "nope" }), ErrNotFound, "nope"},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			w := &world{fstab: map[string]string{}}
			s := w.snapSvc(newFS())
			got, err := s.SavePolicy(context.Background(), tc.p)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) || !strings.Contains(err.Error(), tc.errText) {
					t.Fatalf("err = %v, want %v containing %q", err, tc.wantErr, tc.errText)
				}
				return
			}
			if err != nil || len(got.Policies) != 1 {
				t.Fatalf("err = %v, policies = %+v", err, got.Policies)
			}
			p := got.Policies[0]
			if p.ID == "" || p.Mount != "/mnt/PROBOX" || p.Name != filepath.Base(filepath.Clean(tc.p.Path)) || !p.Subvolume || p.NextRun == "" {
				t.Fatalf("policy = %+v", p)
			}
		})
	}
}

func TestSavePolicyKeepsItsFolder(t *testing.T) {
	w := &world{fstab: map[string]string{}}
	s := w.snapSvc(newFS())
	got, err := s.SavePolicy(context.Background(), types.SnapshotPolicy{Path: "/mnt/PROBOX/media", Every: 1, Unit: "days", Keep: 3})
	if err != nil {
		t.Fatal(err)
	}
	p := got.Policies[0]
	p.Path = "/mnt/PROBOX"
	if _, err := s.SavePolicy(context.Background(), p); !errors.Is(err, ErrInvalid) {
		t.Fatalf("moving a policy to another folder: err = %v, want ErrInvalid", err)
	}
	p.Path, p.Keep, p.Name = "/mnt/PROBOX/media", 10, "Media nightly"
	got, err = s.SavePolicy(context.Background(), p)
	if err != nil || got.Policies[0].Keep != 10 || got.Policies[0].Name != "Media nightly" {
		t.Fatalf("update: err = %v, policies = %+v", err, got.Policies)
	}
}

func TestRunPolicy(t *testing.T) {
	testCases := []struct {
		given, when, then string
		existing          []string
		keep              int
		want              []string
	}{
		{"no snapshots yet", "the policy runs", "it takes one and deletes nothing", nil, 3, []string{
			"mkdir -p /mnt/PROBOX/.snapshots/p1",
			"btrfs subvolume snapshot -r /mnt/PROBOX/media /mnt/PROBOX/.snapshots/p1/2026-11-14_03-30-00",
		}},
		{"three snapshots and keep 2", "the policy runs", "it takes one, then deletes the two oldest", []string{"2026-11-13_03-00-00", "2026-11-11_03-00-00", "2026-11-12_03-00-00", "not-ours"}, 2, []string{
			"mkdir -p /mnt/PROBOX/.snapshots/p1",
			"btrfs subvolume snapshot -r /mnt/PROBOX/media /mnt/PROBOX/.snapshots/p1/2026-11-14_03-30-00",
			"btrfs subvolume delete /mnt/PROBOX/.snapshots/p1/2026-11-11_03-00-00",
			"btrfs subvolume delete /mnt/PROBOX/.snapshots/p1/2026-11-12_03-00-00",
		}},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			w := &world{fstab: map[string]string{}}
			fs := newFS()
			fs.dirs["/mnt/PROBOX/.snapshots/p1"] = tc.existing
			s := w.snapSvc(fs)
			s.policies["p1"] = types.SnapshotPolicy{ID: "p1", Name: "media", Path: "/mnt/PROBOX/media", Mount: "/mnt/PROBOX", Every: 1, Unit: "days", Keep: tc.keep}
			res, err := s.RunPolicy(context.Background(), "p1")
			if err != nil || res.Error != "" {
				t.Fatalf("err = %v, res = %+v", err, res)
			}
			if strings.Join(w.ran, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("ran:\n%s\nwant:\n%s", strings.Join(w.ran, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}

func TestRunPolicyFailedSnapshotDeletesNothing(t *testing.T) {
	w := &world{fstab: map[string]string{}, failOn: "btrfs subvolume snapshot"}
	fs := newFS()
	fs.dirs["/mnt/PROBOX/.snapshots/p1"] = []string{"2026-11-12_03-00-00", "2026-11-13_03-00-00"}
	s := w.snapSvc(fs)
	s.policies["p1"] = types.SnapshotPolicy{ID: "p1", Name: "media", Path: "/mnt/PROBOX/media", Mount: "/mnt/PROBOX", Every: 1, Unit: "days", Keep: 1}
	res, _ := s.RunPolicy(context.Background(), "p1")
	if res.Error == "" || strings.Contains(strings.Join(w.ran, "\n"), "delete") {
		t.Fatalf("res = %+v, ran = %v", res, w.ran)
	}
}

func TestConvertToSubvolume(t *testing.T) {
	testCases := []struct {
		given, when, then string
		path              string
		setup             func(*fsWorld, *world)
		wantErr           error
		want              []string
	}{
		{"a plain folder", "it is converted", "a reflink copy swaps in and the original is kept aside", "/mnt/PROBOX/docs", nil, nil, []string{
			"btrfs subvolume create /mnt/PROBOX/docs.cortex-subvolume",
			"cp -a --reflink=always /mnt/PROBOX/docs/. /mnt/PROBOX/docs.cortex-subvolume/",
			"mv /mnt/PROBOX/docs /mnt/PROBOX/docs.before-subvolume",
			"mv /mnt/PROBOX/docs.cortex-subvolume /mnt/PROBOX/docs",
		}},
		{"a plain folder whose copy fails", "it is converted", "the new subvolume is removed and the folder left alone", "/mnt/PROBOX/docs", func(_ *fsWorld, w *world) { w.failOn = "cp " }, nil, []string{
			"btrfs subvolume create /mnt/PROBOX/docs.cortex-subvolume",
			"cp -a --reflink=always /mnt/PROBOX/docs/. /mnt/PROBOX/docs.cortex-subvolume/",
			"btrfs subvolume delete /mnt/PROBOX/docs.cortex-subvolume",
		}},
		{"a folder already a subvolume", "it is converted", "it is refused", "/mnt/PROBOX/media", nil, ErrConflict, nil},
		{"a kept original in the way", "it is converted", "it is refused", "/mnt/PROBOX/docs", func(f *fsWorld, _ *world) { f.subvols["/mnt/PROBOX/docs.before-subvolume"] = false }, ErrConflict, nil},
		{"the top of the pool", "it is converted", "it is refused", "/mnt/PROBOX", nil, ErrInvalid, nil},
		{"a file", "it is converted", "it is refused", "/mnt/PROBOX/notes.txt", nil, ErrInvalid, nil},
		{"a missing folder", "it is converted", "it is not found", "/mnt/PROBOX/gone", nil, ErrNotFound, nil},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			w := &world{fstab: map[string]string{}}
			fs := newFS()
			if tc.setup != nil {
				tc.setup(fs, w)
			}
			_, err := w.snapSvc(fs).ConvertToSubvolume(context.Background(), tc.path)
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

func TestSnapTick(t *testing.T) {
	testCases := []struct {
		given, when, then string
		policy            types.SnapshotPolicy
		existing          []string
		wantRuns          int
	}{
		{"a daily 03:00 policy never run", "the scheduler ticks at 03:30", "it takes a snapshot", types.SnapshotPolicy{ID: "p1", Path: "/mnt/PROBOX/media", Mount: "/mnt/PROBOX", Enabled: true, Every: 1, Unit: "days", Hour: 3, Keep: 5}, nil, 1},
		{"a daily 03:00 policy that ran at 03:00", "the scheduler ticks at 03:30", "it waits", types.SnapshotPolicy{ID: "p1", Path: "/mnt/PROBOX/media", Mount: "/mnt/PROBOX", Enabled: true, Every: 1, Unit: "days", Hour: 3, Keep: 5}, []string{"2026-11-14_03-00-00"}, 0},
		{"a policy on a pool no longer mounted", "the scheduler ticks", "it waits", types.SnapshotPolicy{ID: "p1", Path: "/mnt/OLD/media", Mount: "/mnt/OLD", Enabled: true, Every: 1, Unit: "hours", Keep: 5}, nil, 0},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			w := &world{fstab: map[string]string{}}
			fs := newFS()
			fs.dirs["/mnt/PROBOX/.snapshots/p1"] = tc.existing
			s := w.snapSvc(fs)
			s.policies["p1"] = tc.policy
			s.snapTick(context.Background())
			runs := strings.Count(strings.Join(w.ran, "\n"), "subvolume snapshot")
			if runs != tc.wantRuns {
				t.Fatalf("snapshots taken = %d, want %d (ran %v)", runs, tc.wantRuns, w.ran)
			}
		})
	}
}
