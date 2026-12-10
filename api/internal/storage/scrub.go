// internal/storage/scrub.go - scrub actions and the scrub scheduler. A
// schedule starts `btrfs scrub start` at its hour once the last scrub (as btrfs
// itself reports it) is older than the interval, so a manual scrub counts and
// a restart never double-runs one.
package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"time"

	"cortex/api/internal/modules"
	"cortex/api/internal/types"
	"cortex/api/lib/btrfs"
)

var jsonUnmarshal = json.Unmarshal

// Frequencies a schedule can run at.
var intervals = map[string]time.Duration{
	"weekly":  7 * 24 * time.Hour,
	"monthly": 30 * 24 * time.Hour,
}

// DefaultSchedule is what a pool without a saved schedule shows: off, with
// the usual monthly 03:00 preset ready to enable.
func DefaultSchedule(mount string) types.ScrubSchedule {
	return types.ScrubSchedule{Mount: mount, Frequency: "monthly", Hour: 3}
}

// ScrubAction starts, cancels or resumes a scrub on a mounted pool.
func (s *Service) ScrubAction(ctx context.Context, r types.ScrubActionRequest) (types.StorageResult, error) {
	res := types.StorageResult{Steps: []types.PoolStep{}}
	fs, ok, err := s.mountedPool(ctx, r.Mount)
	if err != nil {
		return res, err
	}
	if !ok {
		return res, fmt.Errorf("%w: no mounted pool at %s", ErrNotFound, r.Mount)
	}
	st, err := s.d.Scrub(ctx, fs.Mount)
	if err != nil {
		return res, err
	}
	var argv []string
	switch r.Action {
	case "start":
		if st.Running {
			return res, fmt.Errorf("%w: a scrub is already running on %s", ErrConflict, poolName(fs))
		}
		if fs.BalanceRunning {
			return res, fmt.Errorf("%w: a balance is running on %s; scrub after it finishes", ErrConflict, poolName(fs))
		}
		argv = btrfs.ScrubStartArgv(fs.Mount)
	case "cancel":
		if !st.Running {
			return res, fmt.Errorf("%w: no scrub is running on %s", ErrConflict, poolName(fs))
		}
		argv = btrfs.ScrubCancelArgv(fs.Mount)
	case "resume":
		if st.Running || (st.Status != "aborted" && st.Status != "interrupted") {
			return res, fmt.Errorf("%w: there is no cancelled scrub to resume on %s", ErrConflict, poolName(fs))
		}
		argv = btrfs.ScrubResumeArgv(fs.Mount)
	default:
		return res, fmt.Errorf("%w: action must be start, cancel or resume", ErrInvalid)
	}
	return s.run(ctx, "scrub "+r.Action+" "+poolName(fs), argv)
}

// Schedules lists a schedule for every mounted pool, saved or default.
func (s *Service) Schedules(ctx context.Context) (types.ScrubSchedules, error) {
	out := types.ScrubSchedules{Schedules: []types.ScrubSchedule{}}
	pools, err := s.d.Pools(ctx)
	if err != nil {
		return out, err
	}
	s.schedMu.Lock()
	defer s.schedMu.Unlock()
	for _, fs := range pools {
		if fs.Mount == "" || fs.Mount == "/" {
			continue
		}
		sc, ok := s.sched[fs.Mount]
		if !ok {
			sc = DefaultSchedule(fs.Mount)
		}
		sc.NextRun = ""
		if sc.Enabled {
			last := ""
			if st, err := s.d.Scrub(ctx, fs.Mount); err == nil {
				last = st.LastStart
			}
			sc.NextRun = nextRun(sc, last, s.d.Now()).UTC().Format(time.RFC3339)
		}
		out.Schedules = append(out.Schedules, sc)
	}
	sort.Slice(out.Schedules, func(i, j int) bool { return out.Schedules[i].Mount < out.Schedules[j].Mount })
	return out, nil
}

// SetSchedule saves one pool's schedule.
func (s *Service) SetSchedule(ctx context.Context, sc types.ScrubSchedule) (types.ScrubSchedules, error) {
	if _, ok := intervals[sc.Frequency]; !ok {
		return types.ScrubSchedules{}, fmt.Errorf("%w: frequency must be weekly or monthly", ErrInvalid)
	}
	if sc.Hour < 0 || sc.Hour > 23 {
		return types.ScrubSchedules{}, fmt.Errorf("%w: hour must be 0-23", ErrInvalid)
	}
	if _, ok, err := s.mountedPool(ctx, sc.Mount); err != nil {
		return types.ScrubSchedules{}, err
	} else if !ok {
		return types.ScrubSchedules{}, fmt.Errorf("%w: no mounted pool at %s", ErrNotFound, sc.Mount)
	}
	sc.NextRun = ""
	s.schedMu.Lock()
	s.sched[sc.Mount] = sc
	snap := make([]types.ScrubSchedule, 0, len(s.sched))
	for _, v := range s.sched {
		snap = append(snap, v)
	}
	s.schedMu.Unlock()
	if s.ps != nil {
		if err := s.ps.WriteState(scheduleDataset, s.d.Now(), map[string]any{"schedules": snap}); err != nil {
			log.Printf("storage: save scrub schedules: %v", err)
		}
	}
	log.Printf("storage: scrub schedule %s: enabled=%v %s at %02d:00", sc.Mount, sc.Enabled, sc.Frequency, sc.Hour)
	return s.Schedules(ctx)
}

// nextRun is the first hour slot at or after both now and last+interval.
func nextRun(sc types.ScrubSchedule, lastStart string, now time.Time) time.Time {
	earliest := now
	if t, err := time.Parse(time.RFC3339, lastStart); err == nil {
		if due := t.Add(intervals[sc.Frequency]).Add(-12 * time.Hour); due.After(earliest) {
			earliest = due
		}
	}
	local := earliest.Local()
	slot := time.Date(local.Year(), local.Month(), local.Day(), sc.Hour, 0, 0, 0, time.Local)
	if slot.Before(local.Truncate(time.Hour)) {
		slot = slot.Add(24 * time.Hour)
	}
	return slot
}

// due reports whether a schedule should start a scrub now: enabled, inside
// its hour, and the last scrub older than the interval (minus 12 h slack so
// "monthly at 03:00" does not drift a day later each run).
func due(sc types.ScrubSchedule, st btrfs.Scrub, now time.Time) bool {
	if !sc.Enabled || st.Running || now.Local().Hour() != sc.Hour {
		return false
	}
	last, err := time.Parse(time.RFC3339, st.LastStart)
	if err != nil {
		return true // never scrubbed
	}
	return now.Sub(last) >= intervals[sc.Frequency]-12*time.Hour
}

// Tick starts every scrub that is due. Run from RunScheduler.
func (s *Service) Tick(ctx context.Context) {
	pools, err := s.d.Pools(ctx)
	if err != nil {
		return
	}
	now := s.d.Now()
	for _, fs := range pools {
		s.schedMu.Lock()
		sc, ok := s.sched[fs.Mount]
		s.schedMu.Unlock()
		if !ok || fs.Mount == "" || fs.BalanceRunning {
			continue
		}
		st, err := s.d.Scrub(ctx, fs.Mount)
		if err != nil || !due(sc, st, now) {
			continue
		}
		log.Printf("storage: scheduled scrub of %s (%s)", poolName(fs), sc.Frequency)
		if res, err := s.run(ctx, "scheduled scrub "+poolName(fs), btrfs.ScrubStartArgv(fs.Mount)); err != nil || res.Error != "" {
			log.Printf("storage: scheduled scrub of %s failed: %v %s", poolName(fs), err, res.Error)
		}
	}
}

// RunScheduler ticks the scrub schedules and the snapshot policies every 5
// minutes until ctx ends.
func (s *Service) RunScheduler(ctx context.Context) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Tick(ctx)
			s.snapTick(ctx)
		}
	}
}

// SchedulesSync is the scrub schedules as a syncable dataset (the master
// keeps a copy of them).
func (s *Service) SchedulesSync() modules.Syncable { return schedSync{s} }

type schedSync struct{ s *Service }

func (x schedSync) Export() (modules.Stamp, json.RawMessage, error) {
	if x.s.ps == nil {
		return modules.Stamp{}, json.RawMessage(`{"schedules":[]}`), nil
	}
	sm, ok, err := x.s.ps.ReadState(scheduleDataset)
	if err != nil || !ok {
		return modules.Stamp{}, json.RawMessage(`{"schedules":[]}`), err
	}
	return modules.Stamp{Version: sm.Version, LastModified: sm.Changed}, sm.Data, nil
}

func (x schedSync) Import(_ context.Context, from modules.Stamp, data json.RawMessage) error {
	var in struct {
		Schedules []types.ScrubSchedule `json:"schedules"`
	}
	if err := json.Unmarshal(data, &in); err != nil {
		return fmt.Errorf("%w: scrub schedules: %v", ErrInvalid, err)
	}
	next := map[string]types.ScrubSchedule{}
	for _, sc := range in.Schedules {
		if _, ok := intervals[sc.Frequency]; !ok || sc.Mount == "" || sc.Hour < 0 || sc.Hour > 23 {
			return fmt.Errorf("%w: scrub schedule %q is not valid", ErrInvalid, sc.Mount)
		}
		sc.NextRun = ""
		next[sc.Mount] = sc
	}
	x.s.schedMu.Lock()
	x.s.sched = next
	x.s.schedMu.Unlock()
	if x.s.ps == nil {
		return nil
	}
	if in.Schedules == nil {
		in.Schedules = []types.ScrubSchedule{}
	}
	log.Printf("storage: scrub schedules restored from the master's copy (v%d)", from.Version)
	return x.s.ps.Restore(scheduleDataset, x.s.d.Now(), map[string]any{"schedules": in.Schedules}, from.Version)
}
