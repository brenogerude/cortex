// internal/health/health.go - judges telemetry against the user's thresholds.
// Pure functions plus a small Settings holder persisted as a state dataset.
// The provider measures; this package decides what "healthy" means.
package health

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"cortex/api/internal/persist"
	"cortex/api/internal/types"
)

// Dataset is the persist state dataset holding the thresholds.
const Dataset = "health-thresholds"

// Defaults: warning from 75%, critical ("Unhealthy") at 100%, for both CPU
// and memory.
var Defaults = types.HealthThresholds{
	Cpu: types.Threshold{WarnPct: 75, CritPct: 100},
	Mem: types.Threshold{WarnPct: 75, CritPct: 100},
}

// ErrInvalid marks thresholds the API refuses.
var ErrInvalid = errors.New("invalid thresholds")

// Level judges one percentage: at or above CritPct is critical, at or above
// WarnPct is a warning, anything below is healthy.
func Level(pct float64, t types.Threshold) types.SystemStatus {
	switch {
	case pct >= float64(t.CritPct):
		return types.StatusCritical
	case pct >= float64(t.WarnPct):
		return types.StatusWarning
	default:
		return types.StatusHealthy
	}
}

var rank = map[types.SystemStatus]int{types.StatusHealthy: 0, types.StatusWarning: 1, types.StatusCritical: 2}

// Worst returns the more severe of two statuses.
func Worst(a, b types.SystemStatus) types.SystemStatus {
	if rank[b] > rank[a] {
		return b
	}
	return a
}

// MemPct is used memory over total, 0 when the total is unknown.
func MemPct(m types.MemBreakdown) float64 {
	if m.TotalBytes <= 0 {
		return 0
	}
	return float64(m.UsedBytes) / float64(m.TotalBytes) * 100
}

// Judge returns the overall, CPU and memory status of a snapshot.
func Judge(s types.ResourceSnapshot, th types.HealthThresholds) (overall, cpu, mem types.SystemStatus) {
	cpu = Level(float64(s.Cpu.OverallPct), th.Cpu)
	mem = Level(MemPct(s.Mem), th.Mem)
	return Worst(cpu, mem), cpu, mem
}

// Frame builds one System Health stream event. procs is the full process
// table; the snapshot itself only carries the top few.
func Frame(s types.ResourceSnapshot, procs []types.ProcInfo, th types.HealthThresholds, now time.Time) types.HealthFrame {
	overall, cpu, mem := Judge(s, th)
	if procs == nil {
		procs = []types.ProcInfo{}
	}
	cores := s.Cpu.Cores
	if cores == nil {
		cores = []int{}
	}
	return types.HealthFrame{
		At:         now.UTC().Format(time.RFC3339),
		Status:     overall,
		CpuPct:     s.Cpu.OverallPct,
		CpuStatus:  cpu,
		Cores:      cores,
		MemPct:     MemPct(s.Mem),
		MemStatus:  mem,
		Mem:        s.Mem,
		CpuTempC:   s.CpuTempC,
		UptimeSec:  s.UptimeSec,
		Load1:      s.Load1,
		Load5:      s.Load5,
		Load15:     s.Load15,
		Gpu:        s.Gpu,
		Npu:        s.Npu,
		Vpu:        s.Vpu,
		Processes:  procs,
		Thresholds: th,
	}
}

// Validate refuses limits outside 1..100 or a warning that is not below the
// critical limit.
func Validate(th types.HealthThresholds) error {
	for name, t := range map[string]types.Threshold{"cpu": th.Cpu, "memory": th.Mem} {
		if t.WarnPct < 1 || t.CritPct > 100 || t.WarnPct >= t.CritPct {
			return fmt.Errorf("%w: %s warning must be 1-99 and below critical (max 100), got %d / %d",
				ErrInvalid, name, t.WarnPct, t.CritPct)
		}
	}
	return nil
}

// Persister is the slice of persist.Store the settings need.
type Persister interface {
	ReadState(dataset string) (persist.Sample, bool, error)
	WriteState(dataset string, t time.Time, data any) error
}

// Settings holds the current thresholds, loaded once and written through.
type Settings struct {
	mu  sync.RWMutex
	cur types.HealthThresholds
	ps  Persister
}

// NewSettings loads saved thresholds, falling back to Defaults when none are
// saved or the saved value no longer validates. ps may be nil (memory only).
func NewSettings(ps Persister) *Settings {
	s := &Settings{cur: Defaults, ps: ps}
	if ps == nil {
		return s
	}
	if sm, ok, err := ps.ReadState(Dataset); err == nil && ok {
		var th types.HealthThresholds
		if json.Unmarshal(sm.Data, &th) == nil && Validate(th) == nil {
			s.cur = th
		}
	}
	return s
}

// Get returns the current thresholds.
func (s *Settings) Get() types.HealthThresholds {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cur
}

// Set validates, persists, then applies new thresholds. Nothing changes when
// validation or the write fails.
func (s *Settings) Set(th types.HealthThresholds) error {
	if err := Validate(th); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ps != nil {
		if err := s.ps.WriteState(Dataset, time.Now().UTC(), th); err != nil {
			return fmt.Errorf("save thresholds: %w", err)
		}
	}
	s.cur = th
	return nil
}
