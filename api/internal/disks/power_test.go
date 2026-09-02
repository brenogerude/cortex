// internal/disks/power_test.go
package disks

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/smart"
)

// TestMain keeps every test in the package away from the real hdparm: a test
// that forgets to stub it gets a failure, never a command against a disk.
func TestMain(m *testing.M) {
	runHdparm = func(context.Context, ...string) ([]byte, error) {
		return nil, errors.New("hdparm not stubbed in this test")
	}
	os.Exit(m.Run())
}

// fakeHdparm records calls and answers with out/err.
type fakeHdparm struct {
	calls [][]string
	out   string
	err   error
}

func (f *fakeHdparm) install(t *testing.T) {
	old := runHdparm
	runHdparm = func(_ context.Context, args ...string) ([]byte, error) {
		f.calls = append(f.calls, args)
		return []byte(f.out), f.err
	}
	t.Cleanup(func() { runHdparm = old })
}

func TestHdparmArgs(t *testing.T) {
	cases := []struct {
		given, when string
		policy      string
		idle        int
		want        []string
	}{
		{"an always-on disk", "args are built", PolicyAlwaysOn, 0, []string{"-B", "254", "-S", "0", "/dev/sdb"}},
		{"spindown at 10 min", "args are built", PolicySpindown, 10, []string{"-B", "127", "-S", "120", "/dev/sdb"}},
		{"spindown at 20 min", "args are built", PolicySpindown, 20, []string{"-B", "127", "-S", "240", "/dev/sdb"}},
		{"spindown at 30 min", "args are built", PolicySpindown, 30, []string{"-B", "127", "-S", "241", "/dev/sdb"}},
		{"spindown at 60 min", "args are built", PolicySpindown, 60, []string{"-B", "127", "-S", "242", "/dev/sdb"}},
		{"spindown at 120 min", "args are built", PolicySpindown, 120, []string{"-B", "127", "-S", "244", "/dev/sdb"}},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN hdparm gets the matching -B/-S", func(t *testing.T) {
			if got := HdparmArgs(tc.policy, tc.idle, "/dev/sdb"); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestParsePowerState(t *testing.T) {
	cases := []struct {
		given string
		out   string
		want  string
	}{
		{"an idle disk", "\n/dev/sdb:\n drive state is:  active/idle\n", "active/idle"},
		{"a spun-down disk", "\n/dev/sdb:\n drive state is:  standby\n", "standby"},
		{"a bridge that cannot tell", "\n/dev/sde:\n drive state is:  unknown\n", ""},
		{"garbage", "SG_IO: bad/missing sense data", ""},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN hdparm -C is parsed -> THEN state is "+tc.want, func(t *testing.T) {
			if got := parsePowerState(tc.out); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPowerApplierSchedule(t *testing.T) {
	on := powerTarget{ID: "a", Dev: "/dev/sdb", Serial: "S1", Policy: PolicyAlwaysOn}
	down := powerTarget{ID: "a", Dev: "/dev/sdb", Serial: "S1", Policy: PolicySpindown, IdleMin: 20}
	cases := []struct {
		given, when, then string
		first, second     powerTarget
		after             time.Duration
		fail              bool
		wantCalls         int
	}{
		{"an always-on disk just applied", "the next tick runs", "nothing is re-sent", on, on, 15 * time.Second, false, 1},
		{"an always-on disk applied an hour ago", "the next tick runs", "it is re-asserted", on, on, time.Hour, false, 2},
		{"a spindown disk applied an hour ago", "the next tick runs", "it is left alone so it can sleep", down, down, time.Hour, false, 1},
		{"a disk whose policy changed", "the next tick runs", "the new policy is sent", on, down, time.Second, false, 2},
		{"a disk that moved to another node", "the next tick runs", "it is re-applied", on, powerTarget{ID: "a", Dev: "/dev/sdc", Serial: "S1", Policy: PolicyAlwaysOn}, time.Second, false, 2},
		{"a failed apply", "a minute passes", "it does not hammer the bridge", on, on, time.Minute, true, 1},
		{"a failed apply", "ten minutes pass", "it retries", on, on, 10 * time.Minute, true, 2},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			f := &fakeHdparm{}
			if tc.fail {
				f.err = errors.New("exit 5")
			}
			f.install(t)
			a := newPowerApplier()
			a.sync(context.Background(), []powerTarget{tc.first}, t0)
			a.sync(context.Background(), []powerTarget{tc.second}, t0.Add(tc.after))
			if len(f.calls) != tc.wantCalls {
				t.Fatalf("calls = %v, want %d", f.calls, tc.wantCalls)
			}
		})
	}
}

func TestPowerApplierBypass(t *testing.T) {
	on := powerTarget{ID: "a", Dev: "/dev/sdb", Serial: "S1", Policy: PolicyAlwaysOn}
	manual := powerTarget{ID: "a", Dev: "/dev/sdb", Serial: "S1", Policy: PolicyManual}
	down := powerTarget{ID: "a", Dev: "/dev/sdb", Serial: "S1", Policy: PolicySpindown, IdleMin: 20}
	cases := []struct {
		given, when, then string
		first, second     powerTarget
		after             time.Duration
		rejected          bool
		wantCalls         int
		wantStatus        bool
	}{
		{"a bridge that rejected the command", "ten minutes pass", "it is not retried", on, on, 10 * time.Minute, true, 2, true},
		{"a bridge that rejected the command", "a day passes", "it is still not retried", on, on, 24 * time.Hour, true, 2, true},
		{"a bridge that rejected the command", "the policy is edited", "the new policy is tried once", on, down, time.Second, true, 4, true},
		{"a bridge that rejected the command", "the policy is set to manual", "nothing is sent and the error clears", on, manual, time.Second, true, 2, false},
		{"a manual disk", "ticks run for a day", "no command is ever sent", manual, manual, 24 * time.Hour, false, 0, false},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			f := &fakeHdparm{}
			if tc.rejected {
				f.out, f.err = "SG_IO: bad/missing sense data", &exec.ExitError{}
			}
			f.install(t)
			a := newPowerApplier()
			a.sync(context.Background(), []powerTarget{tc.first}, t0)
			a.sync(context.Background(), []powerTarget{tc.second}, t0.Add(tc.after))
			if len(f.calls) != tc.wantCalls {
				t.Fatalf("calls = %v, want %d", f.calls, tc.wantCalls)
			}
			if _, ok := a.get("a"); ok != tc.wantStatus {
				t.Fatalf("status present = %v, want %v", ok, tc.wantStatus)
			}
		})
	}
}

func TestPowerApplierSkipsMissingAPM(t *testing.T) {
	cases := []struct {
		given       string
		standbyFail bool
		wantApplied string
		wantErr     string
	}{
		{"a disk without APM", false, "hdparm -S 120 /dev/sdb (no APM on this disk, -B skipped)", ""},
		{"a bridge without pass-through", true, "hdparm -B 127 -S 120 /dev/sdb", noPassThrough},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN -B is rejected -> THEN the standby timer is tried alone", func(t *testing.T) {
			var calls [][]string
			old := runHdparm
			runHdparm = func(_ context.Context, args ...string) ([]byte, error) {
				calls = append(calls, args)
				if args[0] == "-B" || tc.standbyFail {
					return []byte("SG_IO: bad/missing sense data"), &exec.ExitError{}
				}
				return []byte("setting standby to 120"), nil
			}
			t.Cleanup(func() { runHdparm = old })
			a := newPowerApplier()
			a.sync(context.Background(), []powerTarget{{ID: "a", Dev: "/dev/sdb", Policy: PolicySpindown, IdleMin: 10}}, t0)
			st, _ := a.get("a")
			if len(calls) != 2 || st.applied != tc.wantApplied || st.err != tc.wantErr {
				t.Fatalf("calls=%v status=%+v", calls, st)
			}
		})
	}
}

func TestPowerApplierStatus(t *testing.T) {
	cases := []struct {
		given     string
		out       string
		err       error
		wantError string
	}{
		{"hdparm succeeds", "setting standby to 0 (off)", nil, ""},
		{"the bridge has no ATA pass-through", "SG_IO: bad/missing sense data", &exec.ExitError{}, "rejected the power command"},
		{"sudo is missing", "", exec.ErrNotFound, "hdparm could not run"},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN the policy is applied -> THEN the status says so", func(t *testing.T) {
			f := &fakeHdparm{out: tc.out, err: tc.err}
			f.install(t)
			a := newPowerApplier()
			a.sync(context.Background(), []powerTarget{{ID: "a", Dev: "/dev/sdb", Policy: PolicyAlwaysOn}}, t0)
			st, ok := a.get("a")
			if !ok || st.applied != "hdparm -B 254 -S 0 /dev/sdb" {
				t.Fatalf("status = %+v", st)
			}
			if (tc.wantError == "") != (st.err == "") || !strings.Contains(st.err, tc.wantError) {
				t.Fatalf("err = %q, want it to contain %q", st.err, tc.wantError)
			}
			a.sync(context.Background(), nil, t0.Add(time.Second))
			if _, ok := a.get("a"); ok {
				t.Fatal("a detached disk must drop out of the status")
			}
		})
	}
}

func TestUpdatePowerPolicy(t *testing.T) {
	cases := []struct {
		given, then string
		patches     []Patch
		wantErr     bool
		want        types.DiskPower
	}{
		{"a new disk", "it defaults to always-on", nil, false, types.DiskPower{Policy: PolicyAlwaysOn}},
		{"spindown with no idle time", "the idle time defaults to 20 min", []Patch{{Power: ptr(PolicySpindown)}}, false, types.DiskPower{Policy: PolicySpindown, IdleMin: 20}},
		{"spindown at 60 min", "60 min is kept", []Patch{{Power: ptr(PolicySpindown), IdleMin: ptr(60)}}, false, types.DiskPower{Policy: PolicySpindown, IdleMin: 60}},
		{"a spindown disk", "an idle-only edit keeps spindown", []Patch{{Power: ptr(PolicySpindown)}, {IdleMin: ptr(30)}}, false, types.DiskPower{Policy: PolicySpindown, IdleMin: 30}},
		{"a spindown disk", "always-on clears the idle time", []Patch{{Power: ptr(PolicySpindown), IdleMin: ptr(60)}, {Power: ptr(PolicyAlwaysOn)}}, false, types.DiskPower{Policy: PolicyAlwaysOn}},
		{"an idle time hdparm cannot express", "it is rejected", []Patch{{Power: ptr(PolicySpindown), IdleMin: ptr(45)}}, true, types.DiskPower{}},
		{"an unknown policy", "it is rejected", []Patch{{Power: ptr("eco")}}, true, types.DiskPower{}},
		{"a disk behind a bridge without pass-through", "manual bypass is kept", []Patch{{Power: ptr(PolicyManual)}}, false, types.DiskPower{Policy: PolicyManual}},
		{"a spindown disk", "manual clears the idle time", []Patch{{Power: ptr(PolicySpindown), IdleMin: ptr(60)}, {Power: ptr(PolicyManual)}}, false, types.DiskPower{Policy: PolicyManual}},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN the disk is edited -> THEN "+tc.then, func(t *testing.T) {
			r := New()
			r.Observe([]Live{{Kernel: "sda", Model: "M", Serial: "A1", Rotational: true}}, t0)
			id := ShortID("sn:M:A1")
			v := r.View()
			var err error
			for _, p := range tc.patches {
				if v, err = r.Update(id, p); err != nil {
					break
				}
			}
			var inv InvalidError
			if tc.wantErr {
				if !errors.As(err, &inv) {
					t.Fatalf("want InvalidError, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := v.Disks[0].Power
			got.Supported, got.State = false, ""
			if got != tc.want {
				t.Fatalf("power = %+v, want %+v", got, tc.want)
			}
			// The choice survives a restart.
			again := New()
			again.load(r.Snapshot().(snapshot))
			if p := powerOf(again.recordByIDLocked(id)); p != tc.want {
				t.Fatalf("after reload: %+v, want %+v", p, tc.want)
			}
		})
	}
}

func TestPowerTargets(t *testing.T) {
	r := New()
	r.Observe([]Live{
		{Kernel: "sda", Model: "HDD", Serial: "A", Rotational: true},
		{Kernel: "nvme0n1", Model: "SSD", Serial: "B"},
		{Kernel: "sdc", Rotational: true}, // unidentifiable: default policy
	}, t0)
	if _, err := r.Update(ShortID("sn:HDD:A"), Patch{Power: ptr(PolicySpindown), IdleMin: ptr(10)}); err != nil {
		t.Fatal(err)
	}
	got := r.powerTargets()
	want := []powerTarget{
		{ID: ShortID("sn:HDD:A"), Dev: "/dev/sda", Serial: "A", Policy: PolicySpindown, IdleMin: 10},
		{ID: ShortID("dev:sdc"), Dev: "/dev/sdc", Policy: PolicyAlwaysOn},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("GIVEN an HDD, an SSD and an unidentified HDD: WHEN targets are listed -> THEN only HDDs, got %+v", got)
	}
}

func TestSmartCacheLetsSleepingDiskSleep(t *testing.T) {
	cases := []struct {
		given, then string
		warm        bool
		wantCalls   int
		wantErr     error
	}{
		{"a sleeping disk read before", "the old report is served without a read", true, 1, nil},
		{"a sleeping disk never read", "no read happens and it reports asleep", false, 0, errAsleep},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN the TTL has passed -> THEN "+tc.then, func(t *testing.T) {
			calls := 0
			c := newSmartCache(time.Minute, func(context.Context, string) (smart.Report, error) {
				calls++
				return smart.Report{Model: "M"}, nil
			})
			now := t0
			c.now = func() time.Time { return now }
			if tc.warm {
				c.get(context.Background(), "/dev/sdb", "S", false)
			}
			now = now.Add(time.Hour)
			_, _, err := c.get(context.Background(), "/dev/sdb", "S", true)
			if calls != tc.wantCalls || !errors.Is(err, tc.wantErr) {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
		})
	}
}

// An edit to the power policy reaches the disk at once, and the view carries
// what was applied.
func TestServiceAppliesPolicyOnEdit(t *testing.T) {
	f := &fakeHdparm{}
	f.install(t)
	s := &Service{reg: New(), locating: map[string]bool{}, power: newPowerApplier(), now: func() time.Time { return t0 },
		discover: func(context.Context) ([]Live, error) {
			return []Live{{Kernel: "sdb", Model: "M", Serial: "A1", Rotational: true}}, nil
		}}
	v, err := s.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if p := v.(types.DisksData).Disks[0].Power; p.Applied != "hdparm -B 254 -S 0 /dev/sdb" || !p.Supported {
		t.Fatalf("GIVEN a new HDD: WHEN collected -> THEN always-on is applied, got %+v", p)
	}
	out, err := s.Update(ShortID("sn:M:A1"), Patch{Power: ptr(PolicySpindown), IdleMin: ptr(30)})
	if err != nil {
		t.Fatal(err)
	}
	if p := out.Disks[0].Power; p.Applied != "hdparm -B 127 -S 241 /dev/sdb" || p.Policy != PolicySpindown {
		t.Fatalf("GIVEN an HDD: WHEN set to spindown -> THEN it is applied now, got %+v", p)
	}
	if len(f.calls) != 2 {
		t.Fatalf("calls = %v", f.calls)
	}
}
