package health

import (
	"errors"
	"testing"
	"time"

	"cortex/api/internal/persist"
	"cortex/api/internal/types"
)

func TestLevel(t *testing.T) {
	th := types.Threshold{WarnPct: 75, CritPct: 100}
	cases := []struct {
		given string
		pct   float64
		want  types.SystemStatus
	}{
		{"74.9% under the default limits", 74.9, types.StatusHealthy},
		{"75% under the default limits", 75, types.StatusWarning},
		{"99.9% under the default limits", 99.9, types.StatusWarning},
		{"100% under the default limits", 100, types.StatusCritical},
		{"0%", 0, types.StatusHealthy},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN judged -> THEN "+string(tc.want), func(t *testing.T) {
			if got := Level(tc.pct, th); got != tc.want {
				t.Fatalf("Level(%v) = %s, want %s", tc.pct, got, tc.want)
			}
		})
	}
}

func TestJudge(t *testing.T) {
	gib := int64(1 << 30)
	cases := []struct {
		given              string
		cpu                int
		used               int64
		th                 types.HealthThresholds
		overall, cpuS, mem types.SystemStatus
	}{
		{"low CPU and memory", 20, 2 * gib, Defaults, types.StatusHealthy, types.StatusHealthy, types.StatusHealthy},
		{"CPU at 80% and memory at 25%", 80, 2 * gib, Defaults, types.StatusWarning, types.StatusWarning, types.StatusHealthy},
		{"CPU at 100% and memory at 80%", 100, 6 * gib, Defaults, types.StatusCritical, types.StatusCritical, types.StatusWarning},
		{"CPU at 80% with a 90% warning limit", 80, 2 * gib,
			types.HealthThresholds{Cpu: types.Threshold{WarnPct: 90, CritPct: 95}, Mem: Defaults.Mem},
			types.StatusHealthy, types.StatusHealthy, types.StatusHealthy},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN judged -> THEN the worst metric wins", func(t *testing.T) {
			s := types.ResourceSnapshot{Cpu: types.CpuInfo{OverallPct: tc.cpu}, Mem: types.MemBreakdown{UsedBytes: tc.used, TotalBytes: 8 * gib}}
			o, c, m := Judge(s, tc.th)
			if o != tc.overall || c != tc.cpuS || m != tc.mem {
				t.Fatalf("got %s/%s/%s, want %s/%s/%s", o, c, m, tc.overall, tc.cpuS, tc.mem)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	ok := types.Threshold{WarnPct: 75, CritPct: 100}
	cases := []struct {
		given   string
		th      types.HealthThresholds
		wantErr bool
	}{
		{"the defaults", Defaults, false},
		{"warning equal to critical", types.HealthThresholds{Cpu: types.Threshold{WarnPct: 90, CritPct: 90}, Mem: ok}, true},
		{"critical above 100", types.HealthThresholds{Cpu: ok, Mem: types.Threshold{WarnPct: 80, CritPct: 120}}, true},
		{"a zero warning", types.HealthThresholds{Cpu: types.Threshold{WarnPct: 0, CritPct: 50}, Mem: ok}, true},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN validated -> THEN accepted or refused", func(t *testing.T) {
			err := Validate(tc.th)
			if (err != nil) != tc.wantErr || (err != nil && !errors.Is(err, ErrInvalid)) {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestSettingsPersist(t *testing.T) {
	ps, err := persist.New(t.TempDir(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s := NewSettings(ps)
	if s.Get() != Defaults {
		t.Fatalf("GIVEN nothing saved: WHEN loaded -> THEN defaults; got %+v", s.Get())
	}
	custom := types.HealthThresholds{Cpu: types.Threshold{WarnPct: 60, CritPct: 90}, Mem: types.Threshold{WarnPct: 70, CritPct: 95}}
	if err := s.Set(custom); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(types.HealthThresholds{}); err == nil || s.Get() != custom {
		t.Fatalf("GIVEN invalid thresholds: WHEN set -> THEN refused and unchanged; err %v got %+v", err, s.Get())
	}
	if got := NewSettings(ps).Get(); got != custom {
		t.Fatalf("GIVEN saved thresholds: WHEN reloaded -> THEN kept; got %+v", got)
	}
}
