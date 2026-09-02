// internal/disks/powerctl_test.go
package disks

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
)

// powerWorld: sdb is a standalone backup HDD, sdc a member of mounted pool
// PROBOX, nvme0n1 an SSD.
type powerWorld struct {
	unmounted  []string
	holdErr    error
	unmountErr error
}

func (w *powerWorld) service(t *testing.T, f *fakeHdparm) *Service {
	t.Helper()
	f.install(t)
	oldSync, oldWake := runSync, wakeRead
	runSync = func(context.Context) error { return nil }
	wakeRead = func(string) error { return nil }
	t.Cleanup(func() { runSync, wakeRead = oldSync, oldWake })
	s := &Service{reg: New(), locating: map[string]bool{}, power: newPowerApplier(), now: func() time.Time { return t0 },
		discover: func(context.Context) ([]Live, error) {
			return []Live{
				{Kernel: "sdb", Model: "M", Serial: "BK", Rotational: true, ByPath: "p1"},
				{Kernel: "sdc", Model: "M", Serial: "P1", Rotational: true, ByPath: "p2"},
				{Kernel: "nvme0n1", Model: "S", Serial: "SSD"},
			}, nil
		}}
	s.SetPoolGuard(PoolGuard{
		Holding: func(_ context.Context, devs []string) ([]types.PoolHold, error) {
			if w.holdErr != nil {
				return nil, w.holdErr
			}
			for _, d := range devs {
				if d == "/dev/sdc" {
					return []types.PoolHold{{UUID: "u1", Name: "PROBOX", Mount: "/mnt/PROBOX", Members: []string{"/dev/sdc1"}}}, nil
				}
			}
			return []types.PoolHold{}, nil
		},
		Unmount: func(_ context.Context, uuid, confirm string) error {
			if w.unmountErr != nil {
				return w.unmountErr
			}
			w.unmounted = append(w.unmounted, uuid+":"+confirm)
			return nil
		},
	})
	if _, err := s.Collect(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.calls = nil // drop the always-on applies from the first tick
	return s
}

func TestPowerActions(t *testing.T) {
	backup, pooled, ssd := ShortID("sn:M:BK"), ShortID("sn:M:P1"), ShortID("sn:S:SSD")
	cases := []struct {
		given, when, then string
		ids               []string
		req               types.DiskPowerRequest
		world             powerWorld
		wantErr           error
		wantInvalid       bool
		wantHdparm        []string
		wantUnmounted     []string
		wantConfirm       string
		wantResErr        string
	}{
		{"a standalone backup disk", "it is spun down", "hdparm -y runs, no pool is touched",
			[]string{backup}, types.DiskPowerRequest{Action: ActionStandby}, powerWorld{}, nil, false,
			[]string{"-y /dev/sdb"}, nil, "", ""},
		{"a pool member", "a dry run asks", "the pool and the text to type come back, nothing runs",
			[]string{pooled}, types.DiskPowerRequest{Action: ActionStandby, DryRun: true}, powerWorld{}, nil, false,
			nil, nil, "PROBOX", ""},
		{"a pool member", "it is spun down without confirmation", "the pool guard refuses",
			[]string{pooled}, types.DiskPowerRequest{Action: ActionStandby}, powerWorld{}, ErrPoolHeld, false,
			nil, nil, "PROBOX", ""},
		{"a pool member", "the confirmation is wrong", "the pool guard refuses",
			[]string{pooled}, types.DiskPowerRequest{Action: ActionStandby, Confirm: "probox"}, powerWorld{}, ErrPoolHeld, false,
			nil, nil, "PROBOX", ""},
		{"a pool member", "the pool name is typed", "the pool is unmounted, then the disk spun down",
			[]string{pooled}, types.DiskPowerRequest{Action: ActionStandby, Confirm: "PROBOX"}, powerWorld{}, nil, false,
			[]string{"-y /dev/sdc"}, []string{"u1:PROBOX"}, "PROBOX", ""},
		{"a pool member whose unmount fails", "the pool name is typed", "no disk is spun down",
			[]string{pooled}, types.DiskPowerRequest{Action: ActionStandby, Confirm: "PROBOX"}, powerWorld{unmountErr: errors.New("target is busy")}, nil, false,
			nil, nil, "PROBOX", "could not unmount pool PROBOX"},
		{"a pool check that fails", "a disk is spun down", "it fails closed",
			[]string{backup}, types.DiskPowerRequest{Action: ActionStandby}, powerWorld{holdErr: errors.New("lsblk died")}, errors.New("pool check"), false,
			nil, nil, "", ""},
		{"an SSD", "it is spun down", "it is refused",
			[]string{ssd}, types.DiskPowerRequest{Action: ActionStandby}, powerWorld{}, nil, true,
			nil, nil, "", ""},
		{"a pool member", "it is woken", "no guard is needed and no hdparm runs",
			[]string{pooled}, types.DiskPowerRequest{Action: ActionWake}, powerWorld{}, nil, false,
			nil, nil, "", ""},
		{"a disk", "the action is unknown", "it is refused",
			[]string{backup}, types.DiskPowerRequest{Action: "off"}, powerWorld{}, nil, true,
			nil, nil, "", ""},
		{"an unknown id", "it is spun down", "not found",
			[]string{"nope"}, types.DiskPowerRequest{Action: ActionStandby}, powerWorld{}, ErrNotFound, false,
			nil, nil, "", ""},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			w := tc.world
			f := &fakeHdparm{}
			s := w.service(t, f)
			res, err := s.Power(context.Background(), tc.ids, tc.req)
			var inv InvalidError
			switch {
			case tc.wantInvalid:
				if !errors.As(err, &inv) {
					t.Fatalf("want InvalidError, got %v", err)
				}
			case tc.wantErr != nil:
				if err == nil || !strings.Contains(err.Error(), tc.wantErr.Error()) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
			case err != nil:
				t.Fatal(err)
			}
			var standby []string
			for _, c := range f.calls {
				if c[0] == "-y" {
					standby = append(standby, strings.Join(c, " "))
				}
			}
			if strings.Join(standby, ";") != strings.Join(tc.wantHdparm, ";") {
				t.Fatalf("hdparm -y calls = %v, want %v", standby, tc.wantHdparm)
			}
			if strings.Join(w.unmounted, ";") != strings.Join(tc.wantUnmounted, ";") {
				t.Fatalf("unmounted = %v, want %v", w.unmounted, tc.wantUnmounted)
			}
			if res.Confirm != tc.wantConfirm {
				t.Fatalf("confirm = %q, want %q", res.Confirm, tc.wantConfirm)
			}
			if !strings.Contains(res.Error, tc.wantResErr) || (tc.wantResErr == "" && res.Error != "") {
				t.Fatalf("result error = %q, want %q", res.Error, tc.wantResErr)
			}
		})
	}
}

func TestPowerBaysTargetsBayDisks(t *testing.T) {
	w := powerWorld{}
	f := &fakeHdparm{}
	s := w.service(t, f)
	if _, err := s.PowerBays(context.Background(), types.DiskPowerRequest{Action: ActionStandby}); err == nil {
		t.Fatal("GIVEN no bays: WHEN bays are powered off -> THEN it is refused")
	}
	for id, no := range map[string]int{ShortID("sn:M:BK"): 1, ShortID("sn:M:P1"): 2} {
		if _, err := s.Update(id, Patch{BayNo: ptr(no)}); err != nil {
			t.Fatal(err)
		}
	}
	res, err := s.PowerBays(context.Background(), types.DiskPowerRequest{Action: ActionStandby, DryRun: true})
	if err != nil || len(res.Disks) != 2 || res.Confirm != "PROBOX" {
		t.Fatalf("GIVEN two bays, one holding a PROBOX member: WHEN a dry run asks -> THEN both disks and the pool, got %+v err=%v", res, err)
	}
}

// A disk spun down by hand must not be woken by the policy applier.
func TestApplierLeavesSleepingDiskAsleep(t *testing.T) {
	cases := []struct {
		given, then string
		prior       bool
		priorPolicy string
		wantCalls   int
	}{
		{"an always-on disk asleep after a restart", "nothing is sent until it wakes", false, PolicyAlwaysOn, 0},
		{"an always-on disk asleep an hour after its apply", "the hourly re-assert is skipped", true, PolicyAlwaysOn, 0},
		{"an asleep disk whose policy was just changed", "the change is sent", true, PolicySpindown, 1},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN a tick runs -> THEN "+tc.then, func(t *testing.T) {
			f := &fakeHdparm{}
			f.install(t)
			a := newPowerApplier()
			if tc.prior {
				a.status["a"] = powerStatus{key: powerTarget{ID: "a", Dev: "/dev/sdb", Policy: tc.priorPolicy}.key(), at: t0}
			}
			a.sync(context.Background(), []powerTarget{{ID: "a", Dev: "/dev/sdb", Policy: PolicyAlwaysOn, State: "standby"}}, t0.Add(2*time.Hour))
			if len(f.calls) != tc.wantCalls {
				t.Fatalf("calls = %v", f.calls)
			}
		})
	}
}
