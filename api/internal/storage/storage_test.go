package storage

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/modules"
	"cortex/api/internal/persist"
	"cortex/api/internal/types"
	"cortex/api/lib/btrfs"
	"cortex/api/lib/lsblk"
)

// world: PROBOX is a 3-disk btrfs pool on whole disks sdb/sdc/sdd mounted at
// /mnt/PROBOX (only sdb shows the mount, like the real NAS); sdf1 is a
// standalone ext4 backup partition; nvme0n1 is the system disk.
type world struct {
	ran        []string
	scrub      btrfs.Scrub
	fstab      map[string]string // mount -> source
	poolUnmnt  []string
	failOn     string
	mountedAt  map[string]string // device -> mount, extra live mounts
	subvolumes []string
}

func node(name, fstype, uuid string, mounts ...string) lsblk.Node {
	return lsblk.Node{Name: name, Path: "/dev/" + name, Type: "disk", FSType: fstype, UUID: uuid, Mounts: mounts}
}

func (w *world) svc() *Service {
	now := time.Date(2026, 11, 14, 3, 30, 0, 0, time.Local)
	return New(Deps{
		Now: func() time.Time { return now },
		Pools: func(context.Context) ([]types.Filesystem, error) {
			return []types.Filesystem{{UUID: "pro-uuid", Label: "PROBOX", Mount: "/mnt/PROBOX", Devices: []string{"/dev/sdb", "/dev/sdc", "/dev/sdd"}}}, nil
		},
		Scrub: func(context.Context, string) (btrfs.Scrub, error) { return w.scrub, nil },
		Probe: func(context.Context, ...string) ([]lsblk.Node, error) {
			sdf := lsblk.Node{Name: "sdf", Path: "/dev/sdf", Type: "disk", Children: []lsblk.Node{
				{Name: "sdf1", Path: "/dev/sdf1", Type: "part", FSType: "ext4", UUID: "bk-uuid", Mounts: mountsOf(w, "/dev/sdf1")},
			}}
			nvme := lsblk.Node{Name: "nvme0n1", Path: "/dev/nvme0n1", Type: "disk", Children: []lsblk.Node{
				{Name: "nvme0n1p1", Path: "/dev/nvme0n1p1", Type: "part", FSType: "vfat", UUID: "boot-uuid"},
				{Name: "nvme0n1p2", Path: "/dev/nvme0n1p2", Type: "part", FSType: "ext4", UUID: "root-uuid", Mounts: []string{"/"}},
			}}
			return []lsblk.Node{
				node("sdb", "btrfs", "pro-uuid", "/mnt/PROBOX"), node("sdc", "btrfs", "pro-uuid"), node("sdd", "btrfs", "pro-uuid"),
				sdf, nvme, {Name: "loop0", Path: "/dev/loop0", Type: "loop", FSType: "squashfs", Mounts: []string{"/snap/x"}},
			}, nil
		},
		Run: func(ctx context.Context, argv []string) (string, error) {
			if ctx.Err() != nil { // exec.CommandContext refuses a dead context
				return "", ctx.Err()
			}
			cmd := strings.Join(argv, " ")
			w.ran = append(w.ran, cmd)
			if w.failOn != "" && strings.HasPrefix(cmd, w.failOn) {
				return "umount: /mnt/x: target is busy.", errors.New("exit 32")
			}
			return "", nil
		},
		AddFstab:    func(uuid, mount, fstype string) error { w.fstab[mount] = "UUID=" + uuid; return nil },
		RemoveFstab: func(mount string) error { delete(w.fstab, mount); return nil },
		FstabSource: func(mount string) string { return w.fstab[mount] },
		PoolUnmount: func(_ context.Context, uuid, confirm string) error {
			if confirm != "PROBOX" {
				return errors.New("type the pool name")
			}
			w.poolUnmnt = append(w.poolUnmnt, uuid)
			return nil
		},
	}, nil)
}

func mountsOf(w *world, dev string) []string {
	if m, ok := w.mountedAt[dev]; ok {
		return []string{m}
	}
	return nil
}

func newWorld() *world {
	return &world{fstab: map[string]string{"/mnt/PROBOX": "UUID=pro-uuid"}, mountedAt: map[string]string{}}
}

func TestCandidatesGuardPoolMembers(t *testing.T) {
	cases := []struct {
		given, then string
		device      string
		eligible    bool
		reason      string
	}{
		{"an unmounted PROBOX member", "it is refused with the pool named", "/dev/sdc", false, "member of btrfs pool PROBOX"},
		{"the mounted PROBOX member", "it is refused", "/dev/sdb", false, "member of btrfs pool PROBOX"},
		{"a standalone ext4 partition", "it can be mounted", "/dev/sdf1", true, ""},
		{"the boot partition of the system disk", "it is refused", "/dev/nvme0n1p1", false, "system disk"},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN candidates are listed -> THEN "+tc.then, func(t *testing.T) {
			got, err := newWorld().svc().Candidates(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range got.Candidates {
				if c.Device == "/dev/loop0" {
					t.Fatal("loop devices must not be listed")
				}
				if c.Device == tc.device {
					if c.Eligible != tc.eligible || !strings.Contains(c.Reason, tc.reason) {
						t.Fatalf("got %+v", c)
					}
					return
				}
			}
			t.Fatalf("%s not listed: %+v", tc.device, got)
		})
	}
}

func TestMount(t *testing.T) {
	cases := []struct {
		given, when, then string
		req               types.MountRequest
		setup             func(w *world)
		wantErr           error
		wantRan           []string
		wantFstab         string
	}{
		{"a standalone partition", "it is mounted as Backup with persist", "the folder is made, it is mounted by UUID, fstab gets a line",
			types.MountRequest{Name: "Backup", Device: "/dev/sdf1", Persist: true}, nil, nil,
			[]string{"mkdir -p /mnt/Backup", "mount -t ext4 UUID=bk-uuid /mnt/Backup"}, "UUID=bk-uuid"},
		{"a standalone partition", "persist is off", "no fstab line",
			types.MountRequest{Name: "Backup", Device: "/dev/sdf1"}, nil, nil,
			[]string{"mkdir -p /mnt/Backup", "mount -t ext4 UUID=bk-uuid /mnt/Backup"}, ""},
		{"a PROBOX member", "it is mounted on its own", "the guard refuses, nothing runs",
			types.MountRequest{Name: "raw", Device: "/dev/sdc"}, nil, ErrInvalid, nil, ""},
		{"a name with a slash", "it is mounted", "it is refused (the /mnt/ prefix is fixed)",
			types.MountRequest{Name: "../etc", Device: "/dev/sdf1"}, nil, ErrInvalid, nil, ""},
		{"a name with a nested path", "it is mounted", "it is refused",
			types.MountRequest{Name: "a/b", Device: "/dev/sdf1"}, nil, ErrInvalid, nil, ""},
		{"a folder already in fstab", "it is reused", "it is refused",
			types.MountRequest{Name: "PROBOX", Device: "/dev/sdf1"}, nil, ErrConflict, nil, ""},
		{"an unknown device", "it is mounted", "not found",
			types.MountRequest{Name: "x", Device: "/dev/sdz1"}, nil, ErrNotFound, nil, ""},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			w := newWorld()
			res, err := w.svc().Mount(context.Background(), tc.req)
			if !errors.Is(err, tc.wantErr) && !(err == nil && tc.wantErr == nil) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if strings.Join(w.ran, ";") != strings.Join(tc.wantRan, ";") {
				t.Fatalf("ran %v, want %v", w.ran, tc.wantRan)
			}
			if got := w.fstab["/mnt/"+tc.req.Name]; tc.wantErr == nil && got != tc.wantFstab {
				t.Fatalf("fstab = %q, want %q (res %+v)", got, tc.wantFstab, res)
			}
		})
	}
}

func TestUnmountRemountRemove(t *testing.T) {
	cases := []struct {
		given, when, then string
		act               func(s *Service) (types.StorageResult, error)
		setup             func(w *world)
		wantErr           error
		wantRan           []string
		wantPool          bool
		wantResErr        string
	}{
		{"a mounted standalone folder", "it is unmounted", "umount runs",
			func(s *Service) (types.StorageResult, error) {
				return s.Unmount(context.Background(), types.UnmountRequest{Path: "/mnt/Backup"})
			}, nil, nil, []string{"umount /mnt/Backup"}, false, ""},
		{"a busy folder", "it is unmounted", "the failure is reported",
			func(s *Service) (types.StorageResult, error) {
				return s.Unmount(context.Background(), types.UnmountRequest{Path: "/mnt/Backup"})
			}, func(w *world) { w.failOn = "umount" }, nil, []string{"umount /mnt/Backup"}, false, "target is busy"},
		{"the PROBOX pool", "it is unmounted with its name", "the pool manager does it",
			func(s *Service) (types.StorageResult, error) {
				return s.Unmount(context.Background(), types.UnmountRequest{Path: "/mnt/PROBOX", Confirm: "PROBOX"})
			}, nil, nil, nil, true, ""},
		{"the PROBOX pool", "it is unmounted without its name", "the pool guard refuses",
			func(s *Service) (types.StorageResult, error) {
				return s.Unmount(context.Background(), types.UnmountRequest{Path: "/mnt/PROBOX"})
			}, nil, errors.New("type the pool name"), nil, false, ""},
		{"a path outside /mnt/", "it is unmounted", "it is refused",
			func(s *Service) (types.StorageResult, error) {
				return s.Unmount(context.Background(), types.UnmountRequest{Path: "/home"})
			}, nil, ErrInvalid, nil, false, ""},
		{"the /mnt/.. path", "it is unmounted", "it is refused before any command runs",
			func(s *Service) (types.StorageResult, error) {
				return s.Unmount(context.Background(), types.UnmountRequest{Path: "/mnt/.."})
			}, nil, ErrInvalid, nil, false, ""},
		{"a path climbing out of /mnt/", "it is unmounted", "it is refused before any command runs",
			func(s *Service) (types.StorageResult, error) {
				return s.Unmount(context.Background(), types.UnmountRequest{Path: "/mnt/a/../../etc"})
			}, nil, ErrInvalid, nil, false, ""},
		{"/mnt/ itself", "it is remounted", "it is refused before any command runs",
			func(s *Service) (types.StorageResult, error) { return s.Remount(context.Background(), "/mnt/") },
			nil, ErrInvalid, nil, false, ""},
		{"a path climbing out of /mnt/", "it is removed", "it is refused before any command runs",
			func(s *Service) (types.StorageResult, error) {
				return s.Remove(context.Background(), "/mnt/a/../../etc")
			},
			nil, ErrInvalid, nil, false, ""},
		{"an unmounted fstab entry", "it is remounted", "mount runs from fstab",
			func(s *Service) (types.StorageResult, error) { return s.Remount(context.Background(), "/mnt/Old") },
			func(w *world) { w.fstab["/mnt/Old"] = "UUID=old" }, nil, []string{"mkdir -p /mnt/Old", "mount /mnt/Old"}, false, ""},
		{"an unmounted fstab entry and a caller that already went away", "it is remounted", "mount still runs to the end",
			func(s *Service) (types.StorageResult, error) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return s.Remount(ctx, "/mnt/Old")
			},
			func(w *world) { w.fstab["/mnt/Old"] = "UUID=old" }, nil, []string{"mkdir -p /mnt/Old", "mount /mnt/Old"}, false, ""},
		{"an unmounted fstab entry", "it is removed", "its line goes and the empty folder is removed",
			func(s *Service) (types.StorageResult, error) { return s.Remove(context.Background(), "/mnt/Old") },
			func(w *world) { w.fstab["/mnt/Old"] = "UUID=old" }, nil, []string{"rmdir /mnt/Old"}, false, ""},
		{"the PROBOX fstab line", "it is removed here", "it is refused (pool manager owns it)",
			func(s *Service) (types.StorageResult, error) { return s.Remove(context.Background(), "/mnt/OldPool") },
			func(w *world) { w.fstab["/mnt/OldPool"] = "UUID=pro-uuid" }, ErrInvalid, nil, false, ""},
		{"a mounted folder", "it is removed", "unmount first",
			func(s *Service) (types.StorageResult, error) { return s.Remove(context.Background(), "/mnt/Live") },
			func(w *world) { w.mountedAt["/dev/sdf1"] = "/mnt/Live" }, ErrConflict, nil, false, ""},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			w := newWorld()
			if tc.setup != nil {
				tc.setup(w)
			}
			res, err := tc.act(w.svc())
			switch {
			case tc.wantErr == nil && err != nil:
				t.Fatal(err)
			case tc.wantErr != nil && (err == nil || (!errors.Is(err, tc.wantErr) && err.Error() != tc.wantErr.Error())):
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if strings.Join(w.ran, ";") != strings.Join(tc.wantRan, ";") {
				t.Fatalf("ran %v, want %v", w.ran, tc.wantRan)
			}
			if (len(w.poolUnmnt) > 0) != tc.wantPool {
				t.Fatalf("pool unmount = %v", w.poolUnmnt)
			}
			if !strings.Contains(res.Error, tc.wantResErr) || (tc.wantResErr == "" && res.Error != "") {
				t.Fatalf("result error %q, want %q", res.Error, tc.wantResErr)
			}
		})
	}
}

func TestScrubActions(t *testing.T) {
	cases := []struct {
		given, when, then string
		scrub             btrfs.Scrub
		action            string
		wantErr           error
		wantRan           string
	}{
		{"an idle pool", "start", "scrub starts", btrfs.Scrub{Status: "finished"}, "start", nil, "btrfs scrub start /mnt/PROBOX"},
		{"a running scrub", "start", "refused", btrfs.Scrub{Running: true, Status: "running"}, "start", ErrConflict, ""},
		{"a running scrub", "cancel", "scrub is cancelled", btrfs.Scrub{Running: true, Status: "running"}, "cancel", nil, "btrfs scrub cancel /mnt/PROBOX"},
		{"an idle pool", "cancel", "refused", btrfs.Scrub{Status: "finished"}, "cancel", ErrConflict, ""},
		{"a cancelled scrub", "resume", "scrub resumes", btrfs.Scrub{Status: "aborted"}, "resume", nil, "btrfs scrub resume /mnt/PROBOX"},
		{"a finished scrub", "resume", "refused", btrfs.Scrub{Status: "finished"}, "resume", ErrConflict, ""},
		{"an idle pool", "an unknown action", "refused", btrfs.Scrub{}, "pause", ErrInvalid, ""},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			w := newWorld()
			w.scrub = tc.scrub
			_, err := w.svc().ScrubAction(context.Background(), types.ScrubActionRequest{Mount: "/mnt/PROBOX", Action: tc.action})
			if !errors.Is(err, tc.wantErr) && !(err == nil && tc.wantErr == nil) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if strings.Join(w.ran, ";") != tc.wantRan {
				t.Fatalf("ran %v, want %q", w.ran, tc.wantRan)
			}
		})
	}
}

func TestScrubSchedule(t *testing.T) {
	at := func(d string) string { return d }
	cases := []struct {
		given, then string
		sched       *types.ScrubSchedule
		scrub       btrfs.Scrub
		wantStart   bool
	}{
		{"no saved schedule", "nothing starts (off by default)", nil, btrfs.Scrub{}, false},
		{"monthly at 03:00, never scrubbed", "a scrub starts in the 03:00 hour", &types.ScrubSchedule{Mount: "/mnt/PROBOX", Enabled: true, Frequency: "monthly", Hour: 3}, btrfs.Scrub{}, true},
		{"monthly at 03:00, scrubbed 10 days ago", "nothing starts", &types.ScrubSchedule{Mount: "/mnt/PROBOX", Enabled: true, Frequency: "monthly", Hour: 3}, btrfs.Scrub{LastStart: at(time.Date(2026, 11, 4, 3, 0, 0, 0, time.Local).UTC().Format(time.RFC3339))}, false},
		{"weekly at 03:00, scrubbed 7 days ago", "a scrub starts", &types.ScrubSchedule{Mount: "/mnt/PROBOX", Enabled: true, Frequency: "weekly", Hour: 3}, btrfs.Scrub{LastStart: time.Date(2026, 11, 7, 3, 5, 0, 0, time.Local).UTC().Format(time.RFC3339)}, true},
		{"weekly at 04:00, due", "nothing starts outside its hour", &types.ScrubSchedule{Mount: "/mnt/PROBOX", Enabled: true, Frequency: "weekly", Hour: 4}, btrfs.Scrub{}, false},
		{"a disabled schedule, due", "nothing starts", &types.ScrubSchedule{Mount: "/mnt/PROBOX", Frequency: "weekly", Hour: 3}, btrfs.Scrub{}, false},
		{"monthly at 03:00, a scrub running", "nothing starts", &types.ScrubSchedule{Mount: "/mnt/PROBOX", Enabled: true, Frequency: "monthly", Hour: 3}, btrfs.Scrub{Running: true}, false},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN the scheduler ticks at 03:30 -> THEN "+tc.then, func(t *testing.T) {
			w := newWorld()
			w.scrub = tc.scrub
			s := w.svc()
			if tc.sched != nil {
				if _, err := s.SetSchedule(context.Background(), *tc.sched); err != nil {
					t.Fatal(err)
				}
			}
			s.Tick(context.Background())
			if started := strings.Join(w.ran, ";") == "btrfs scrub start /mnt/PROBOX"; started != tc.wantStart {
				t.Fatalf("ran %v", w.ran)
			}
		})
	}
}

func TestScheduleValidationAndNextRun(t *testing.T) {
	w := newWorld()
	s := w.svc()
	for _, bad := range []types.ScrubSchedule{
		{Mount: "/mnt/PROBOX", Frequency: "daily", Hour: 3},
		{Mount: "/mnt/PROBOX", Frequency: "weekly", Hour: 24},
		{Mount: "/mnt/nope", Frequency: "weekly", Hour: 3},
	} {
		if _, err := s.SetSchedule(context.Background(), bad); err == nil {
			t.Fatalf("GIVEN %+v: WHEN saved -> THEN it is refused", bad)
		}
	}
	got, err := s.SetSchedule(context.Background(), types.ScrubSchedule{Mount: "/mnt/PROBOX", Enabled: true, Frequency: "weekly", Hour: 2})
	if err != nil || len(got.Schedules) != 1 {
		t.Fatal(err)
	}
	next, _ := time.Parse(time.RFC3339, got.Schedules[0].NextRun)
	if want := time.Date(2026, 11, 15, 2, 0, 0, 0, time.Local); !next.Equal(want) {
		t.Fatalf("GIVEN weekly at 02:00 never scrubbed, now 03:30: WHEN listed -> THEN next run is tomorrow 02:00, got %s", next.Local())
	}
}

// A restore of the master's copy replaces the scrub schedules and persists
// them above the copy's version; an invalid copy changes nothing.
func TestScrubSchedulesSync(t *testing.T) {
	ps, err := persist.New(t.TempDir(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s := New(Deps{Now: time.Now}, ps)
	sync := s.SchedulesSync()
	in := json.RawMessage(`{"schedules":[{"mount":"/mnt/PROBOX","enabled":true,"frequency":"monthly","hour":3}]}`)
	cases := []struct {
		given, when, then string
		data              json.RawMessage
		wantErr           bool
		want              int
	}{
		{"the master's copy at v9", "restored", "one schedule, above v9", in, false, 1},
		{"a copy with a bad frequency", "restored", "refused, nothing changes", json.RawMessage(`{"schedules":[{"mount":"/x","frequency":"daily","hour":3}]}`), true, 1},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			err := sync.Import(context.Background(), modules.Stamp{Version: 9}, c.data)
			if (err != nil) != c.wantErr {
				t.Fatalf("err = %v", err)
			}
			st, _, _ := sync.Export()
			if len(s.sched) != c.want || st.Version != 10 {
				t.Fatalf("%d schedules, v%d", len(s.sched), st.Version)
			}
		})
	}
}
