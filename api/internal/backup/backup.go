// internal/backup/backup.go - the Backup page: jobs that copy folders from
// the pools onto a backup disk with rsync, on demand or on a schedule, and
// restores that copy chosen files back.
//
// Safety rules:
//   - Every path (source, target, restore item, restore destination) must sit
//     on a mounted pool or volume under /mnt and is checked again at run time.
//   - A target can never be inside a source, nor a source inside the target,
//     so a job never copies onto itself. Sources need distinct names, since
//     each one lands in target/<name>.
//   - Mirror mode deletes only inside those target/<name> copies. A restore
//     never deletes anything.
//   - One run (backup or restore) at a time, paced by the job (see
//     types.BackupPacing): bandwidth cap, idle I/O class, lowest CPU
//     priority, rest periods and per-file flushes, so a copy never
//     saturates the USB bus the disks share nor overruns the SMR backup
//     disk's cache. New jobs start with DefaultPacing, all protections on.
//     A scheduled run that finds another running waits for the next tick.
//   - Deleting a job never deletes what it already copied.
package backup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"cortex/api/internal/modules"
	"cortex/api/internal/types"
)

var (
	ErrInvalid  = errors.New("invalid request")
	ErrNotFound = errors.New("not found")
	ErrBusy     = errors.New("busy")
)

// InvalidError carries a message that is safe to show.
type InvalidError struct{ Msg string }

func (e InvalidError) Error() string { return e.Msg }
func (e InvalidError) Unwrap() error { return ErrInvalid }

func invalid(f string, a ...any) error { return InvalidError{Msg: fmt.Sprintf(f, a...)} }

// Limits.
const (
	maxSources  = 20
	maxRuns     = 30   // history kept
	maxLogLines = 300  // per run, kept in the history
	maxEntries  = 2000 // per folder listing
	maxBwKBps   = 1_000_000
	maxMinutes  = 24 * 60
)

// DefaultPacing is what a new job starts with: about 25 MB/s, well under
// what an SMR desktop drive sustains once its cache zone is full and far
// from saturating the USB 3 bus; idle I/O class; and a 5 minute rest after
// every 20 minutes of copying, long enough for the drive to drain its cache.
var DefaultPacing = types.BackupPacing{BwLimitKBps: 25600, IdleIO: true, RunMinutes: 20, RestMinutes: 5}

// Deps is everything the service touches on the host.
type Deps struct {
	// Stream runs argv and hands over each output line (see Exec).
	Stream StreamFunc
	// Signal sends a signal to a process group (rest periods pause and
	// resume the copy with SIGSTOP and SIGCONT).
	Signal func(pgid int, sig syscall.Signal) error
	// Probe checks a destination folder accepts writes (Probe; tests fake it).
	Probe func(dir string) error
	// Minute is the unit of RunMinutes and RestMinutes (tests shorten it).
	Minute time.Duration
	// Roots lists the mounted pools and volumes (absolute, under /mnt).
	Roots func(ctx context.Context) []string
	// LookPath reports whether a tool is installed.
	LookPath func(name string) bool
	Now      func() time.Time
	Loc      *time.Location
	// StateFile holds the jobs and the run history (0600).
	StateFile string
	// OnSave runs after the state file was rewritten (its version grew),
	// with the service's lock held: it must not call back into the service.
	OnSave func()
	// Tick is how often the scheduler looks for due jobs.
	Tick time.Duration
	// ProcDir is /proc, read to spot rsync copies Cortex did not start.
	ProcDir string
	// Detached says Stream runs commands outside Cortex (see lib/detach): a
	// run in progress when Cortex stopped is reattached on start instead of
	// being recorded as interrupted.
	Detached bool
	// Forget drops a finished run's command files (detach.Runner.Forget).
	Forget func(runID string)
}

// job is a saved job plus its schedule reference (see schedule.go).
type job struct {
	types.BackupJobRequest
	Ref      time.Time `json:"ref"`
	RefIsRun bool      `json:"refIsRun"`
}

type state struct {
	// Stamp is the file's version header (the backups module).
	modules.Stamp
	Jobs []job             `json:"jobs"`
	Runs []types.BackupRun `json:"runs"`
	// Active is the run in progress, with what a restarted Cortex needs to
	// pick it up again.
	Active *activeRun `json:"active,omitempty"`
}

// activeRun is the persisted half of the run in progress.
type activeRun struct {
	RunID  string      `json:"runId"`
	Plans  []savedPlan `json:"plans"`
	Paused bool        `json:"paused"`
}

type savedPlan struct {
	Argv   []string           `json:"argv"`
	Pacing types.BackupPacing `json:"pacing"`
	Dest   string             `json:"dest"`
}

// Service implements the Backup page.
type Service struct {
	d      Deps
	pacing Pacing

	mu      sync.Mutex // guards st, running and cancel
	st      state
	running *types.BackupRun
	cancel  context.CancelFunc
	done    chan struct{} // closed when the current run ends (tests wait on it)
	live    liveState     // pause switch and live stream (live.go)
}

// New loads the saved jobs. A run that was in progress when Cortex stopped
// is reattached when its copy runs outside Cortex (Deps.Detached), and
// recorded as interrupted otherwise.
func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Loc == nil {
		d.Loc = time.Local
	}
	if d.ProcDir == "" {
		d.ProcDir = "/proc"
	}
	if d.Tick == 0 {
		d.Tick = 30 * time.Second
	}
	if d.Signal == nil {
		d.Signal = func(pgid int, sig syscall.Signal) error { return syscall.Kill(-pgid, sig) }
	}
	if d.Probe == nil {
		d.Probe = Probe
	}
	if d.Minute == 0 {
		d.Minute = time.Minute
	}
	if d.LookPath == nil {
		d.LookPath = func(string) bool { return false }
	}
	s := &Service{d: d, pacing: Pacing{Ionice: d.LookPath("ionice"), Nice: d.LookPath("nice")}}
	s.st = state{Jobs: []job{}, Runs: []types.BackupRun{}}
	if b, err := os.ReadFile(d.StateFile); err == nil {
		if err := json.Unmarshal(b, &s.st); err != nil {
			log.Printf("backup: %s is unreadable, starting empty: %v", d.StateFile, err)
		}
	}
	changed := false
	if a := s.st.Active; a != nil {
		s.st.Active = nil
		changed = true
		if d.Detached && s.reattach(*a) {
			changed = false
		}
	}
	for i := range s.st.Runs {
		if s.st.Runs[i].State == "running" && (s.running == nil || s.running.ID != s.st.Runs[i].ID) {
			s.st.Runs[i].State = "failed"
			s.st.Runs[i].Error = "interrupted: Cortex stopped during the run"
			s.st.Runs[i].Finished = d.Now().UTC().Format(time.RFC3339)
			changed = true
		}
	}
	if changed {
		_ = s.saveLocked()
	}
	return s
}

// reattach takes back the run a previous Cortex left running: its
// commands are followed again from their logs (finished ones replay at once,
// one still copying is followed live, ones not started yet start).
func (s *Service) reattach(a activeRun) bool {
	var run *types.BackupRun
	for i := range s.st.Runs {
		if s.st.Runs[i].ID == a.RunID && s.st.Runs[i].State == "running" {
			cp := s.st.Runs[i]
			run = &cp
		}
	}
	if run == nil || len(a.Plans) == 0 {
		return false
	}
	plans := make([]plan, len(a.Plans))
	for i, p := range a.Plans {
		plans[i] = plan{p.Argv, p.Pacing, p.Dest}
	}
	run.Log, run.Percent, run.Resting, run.RestUntil = []string{}, -1, false, ""
	ctx, cancel := context.WithCancel(context.Background())
	s.running, s.cancel, s.done = run, cancel, make(chan struct{})
	s.st.Active = &a
	s.live.userPaused, s.live.resting, s.live.pgid, s.live.stopped = a.Paused, false, 0, false
	s.live.skipRest = make(chan struct{}, 1)
	s.lineLocked(fmt.Sprintf("-- Cortex restarted: reattached to %s of %s", run.Kind, run.JobName))
	log.Printf("backup: reattached to %s of %s (run %s)", run.Kind, run.JobName, run.ID)
	go s.execute(ctx, plans, true)
	return true
}

// persistPausedLocked records the pause switch so a restart keeps it.
func (s *Service) persistPausedLocked() {
	if s.st.Active != nil && s.st.Active.Paused != s.live.userPaused {
		s.st.Active.Paused = s.live.userPaused
		_ = s.saveLocked()
	}
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// saveLocked writes the state file atomically. s.mu is held.
func (s *Service) saveLocked() error {
	if s.d.StateFile == "" {
		return nil
	}
	next := s.st
	next.Bump(s.d.Now())
	b, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.d.StateFile), 0o700); err != nil {
		return err
	}
	tmp := s.d.StateFile + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.d.StateFile); err != nil {
		return err
	}
	s.st.Stamp = next.Stamp
	if s.d.OnSave != nil {
		s.d.OnSave()
	}
	return nil
}

// Stamp is the state file's version (the backups module).
func (s *Service) Stamp() modules.Stamp {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.Stamp
}

// --- paths ---

// roots are the usable mount points, longest first.
func (s *Service) roots(ctx context.Context) []string {
	var out []string
	if s.d.Roots != nil {
		for _, r := range s.d.Roots(ctx) {
			r = filepath.Clean(r)
			if filepath.IsAbs(r) && r != "/" {
				out = append(out, r)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

// within reports whether p is base or inside it.
func within(p, base string) bool { return p == base || strings.HasPrefix(p, base+"/") }

// rootOf is the mount a path lives on, "" when it is on none.
func rootOf(p string, roots []string) string {
	for _, r := range roots {
		if within(p, r) {
			return r
		}
	}
	return ""
}

// cleanPath checks that p is a usable absolute path on a pool and returns it
// cleaned. what names it in messages.
func cleanPath(p, what string, roots []string) (string, error) {
	if p == "" {
		return "", invalid("%s is empty", what)
	}
	if strings.ContainsAny(p, "\x00\n\r") {
		return "", invalid("%s has a control character in it", what)
	}
	if !filepath.IsAbs(p) {
		return "", invalid("%s %q is not an absolute path", what, p)
	}
	c := filepath.Clean(p)
	if rootOf(c, roots) == "" || !realWithin(c, roots) {
		return "", invalid("%s %s is not on a mounted pool or volume", what, c)
	}
	return c, nil
}

// realWithin follows symlinks in the part of p that exists and checks the
// result is still on a root, so a link inside a pool never leads a listing,
// a copy or a restore out of it.
func realWithin(p string, roots []string) bool {
	existing := p
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return false
		}
		existing = parent
	}
	real, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return false
	}
	for _, r := range roots {
		rr, err := filepath.EvalSymlinks(r)
		if err != nil {
			rr = r
		}
		if within(real, rr) {
			return true
		}
	}
	return false
}

// --- jobs ---

func validName(n string) bool {
	if n == "" || len(n) > 60 {
		return false
	}
	for _, r := range n {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func validSchedule(sc types.BackupSchedule) error {
	if !frequencies[sc.Frequency] {
		return invalid("frequency must be manual, weekly, biweekly or monthly")
	}
	if sc.Weekday < 0 || sc.Weekday > 6 {
		return invalid("weekday must be 0 (Sunday) to 6 (Saturday)")
	}
	if sc.Frequency == "monthly" && (sc.Day < 1 || sc.Day > 28) {
		return invalid("the day of the month must be 1-28, so every month has it")
	}
	if sc.Hour < 0 || sc.Hour > 23 || sc.Minute < 0 || sc.Minute > 59 {
		return invalid("the time must be 00:00-23:59")
	}
	return nil
}

// validate checks and normalizes a job against the mounted pools.
func (s *Service) validate(ctx context.Context, r types.BackupJobRequest) (types.BackupJobRequest, error) {
	r.Name = strings.TrimSpace(r.Name)
	if !validName(r.Name) {
		return r, invalid("the name must be 1-60 characters on one line")
	}
	if r.Mode != "incremental" && r.Mode != "mirror" {
		return r, invalid("mode must be incremental or mirror")
	}
	pc := r.Pacing
	if pc.BwLimitKBps < 0 || pc.BwLimitKBps > maxBwKBps {
		return r, invalid("the bandwidth limit must be 0 (none) to %d KB/s", maxBwKBps)
	}
	if pc.RunMinutes < 0 || pc.RunMinutes > maxMinutes || pc.RestMinutes < 0 || pc.RestMinutes > maxMinutes {
		return r, invalid("copy and rest periods must be 0 (off) to %d minutes", maxMinutes)
	}
	if err := validSchedule(r.Schedule); err != nil {
		return r, err
	}
	if len(r.Sources) == 0 || len(r.Sources) > maxSources {
		return r, invalid("pick 1 to %d sources", maxSources)
	}
	roots := s.roots(ctx)
	target, err := cleanPath(r.Target, "the target", roots)
	if err != nil {
		return r, err
	}
	names := map[string]string{}
	srcs := make([]string, 0, len(r.Sources))
	for _, raw := range r.Sources {
		src, err := cleanPath(raw, "the source", roots)
		if err != nil {
			return r, err
		}
		fi, err := os.Lstat(src)
		if err != nil {
			return r, invalid("the source %s does not exist", src)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return r, invalid("the source %s is a symlink; pick the folder it points to", src)
		}
		if within(target, src) {
			return r, invalid("the target %s is inside the source %s; the job would copy onto itself", target, src)
		}
		if within(src, target) {
			return r, invalid("the source %s is inside the target %s; the job would copy onto itself", src, target)
		}
		base := filepath.Base(src)
		if other, ok := names[base]; ok {
			return r, invalid("%s and %s are both called %q and would land in the same folder of the target", other, src, base)
		}
		names[base] = src
		srcs = append(srcs, src)
	}
	for i, a := range srcs {
		for _, b := range srcs[i+1:] {
			if within(a, b) || within(b, a) {
				return r, invalid("%s and %s overlap; pick only one of them", a, b)
			}
		}
	}
	r.Sources, r.Target = srcs, target
	return r, nil
}

// Save adds a job (ID empty) or replaces one.
func (s *Service) Save(ctx context.Context, r types.BackupJobRequest) (types.BackupData, error) {
	r, err := s.validate(ctx, r)
	if err != nil {
		return s.Data(ctx), err
	}
	s.mu.Lock()
	now := s.d.Now()
	if r.ID == "" {
		r.ID = newID()
		s.st.Jobs = append(s.st.Jobs, job{BackupJobRequest: r, Ref: now})
	} else {
		i := s.findLocked(r.ID)
		if i < 0 {
			s.mu.Unlock()
			return s.Data(ctx), fmt.Errorf("%w: job %s", ErrNotFound, r.ID)
		}
		j := &s.st.Jobs[i]
		// A new schedule (or switching it back on) counts from now, so an
		// edit never fires a run for a slot that already passed.
		if j.Schedule != r.Schedule || (r.Enabled && !j.Enabled) {
			j.Ref, j.RefIsRun = now, false
		}
		j.BackupJobRequest = r
	}
	err = s.saveLocked()
	s.mu.Unlock()
	log.Printf("backup: saved job %s (%s): %v -> %s, %s, pacing %+v, %s", r.ID, r.Name, r.Sources, r.Target, r.Mode, r.Pacing, r.Schedule.Frequency)
	return s.Data(ctx), err
}

// Delete removes a job. What it copied stays on the target.
func (s *Service) Delete(ctx context.Context, id string) (types.BackupData, error) {
	s.mu.Lock()
	i := s.findLocked(id)
	if i < 0 {
		s.mu.Unlock()
		return s.Data(ctx), fmt.Errorf("%w: job %s", ErrNotFound, id)
	}
	if s.running != nil && s.running.JobID == id {
		s.mu.Unlock()
		return s.Data(ctx), fmt.Errorf("%w: this job is running; cancel it first", ErrBusy)
	}
	s.st.Jobs = append(s.st.Jobs[:i], s.st.Jobs[i+1:]...)
	err := s.saveLocked()
	s.mu.Unlock()
	log.Printf("backup: deleted job %s", id)
	return s.Data(ctx), err
}

func (s *Service) findLocked(id string) int {
	for i, j := range s.st.Jobs {
		if j.ID == id {
			return i
		}
	}
	return -1
}

// Data is the whole page.
func (s *Service) Data(ctx context.Context) types.BackupData {
	out := types.BackupData{Jobs: []types.BackupJob{}, Runs: []types.BackupRun{}, Roots: []types.BackupRoot{},
		TimeZone: s.d.Now().In(s.d.Loc).Format("MST -07:00"), IdleIO: s.pacing.Ionice, Defaults: DefaultPacing}
	roots := s.roots(ctx)
	sort.Strings(roots)
	for _, r := range roots {
		out.Roots = append(out.Roots, types.BackupRoot{Path: r, Name: filepath.Base(r)})
	}
	s.mu.Lock()
	own := s.live.pgid
	s.mu.Unlock()
	out.External = scanRsync(s.d.ProcDir, roots, own)
	s.mu.Lock()
	defer s.mu.Unlock()
	out.Status = s.statusLocked()
	last := map[string]types.BackupRun{}
	for _, r := range s.st.Runs {
		if _, ok := last[r.JobID]; !ok && r.Kind == "backup" {
			last[r.JobID] = r
		}
	}
	if s.running != nil {
		cp := *s.running
		cp.Log = append([]string{}, cp.Log...)
		out.Running = &cp
		if cp.Kind == "backup" {
			last[cp.JobID] = cp
		}
	}
	for _, j := range s.st.Jobs {
		bj := types.BackupJob{ID: j.ID, Name: j.Name, Sources: j.Sources, Target: j.Target, Mode: j.Mode,
			Pacing: j.Pacing, Schedule: j.Schedule, Enabled: j.Enabled}
		if j.Enabled {
			if t := nextSlot(j.Schedule, j.Ref, j.RefIsRun, s.d.Loc); !t.IsZero() {
				bj.NextRun = t.Format(time.RFC3339)
			}
		}
		if r, ok := last[j.ID]; ok {
			r := r
			bj.LastRun = &r
		}
		out.Jobs = append(out.Jobs, bj)
	}
	sort.SliceStable(out.Jobs, func(i, k int) bool { return strings.ToLower(out.Jobs[i].Name) < strings.ToLower(out.Jobs[k].Name) })
	out.Runs = append(out.Runs, s.st.Runs...)
	return out
}

// --- runs ---

// plan is one rsync command of a run, with the job's rest periods and the
// folder it writes into (checked before it starts).
type plan struct {
	argv []string
	pc   types.BackupPacing
	dest string
}

// RunNow starts a backup of one job.
func (s *Service) RunNow(ctx context.Context, id string) (types.BackupData, error) {
	if err := s.startBackup(ctx, id, "manual"); err != nil {
		return s.Data(ctx), err
	}
	return s.Data(ctx), nil
}

func (s *Service) startBackup(ctx context.Context, id, trigger string) error {
	s.mu.Lock()
	i := s.findLocked(id)
	if i < 0 {
		s.mu.Unlock()
		return fmt.Errorf("%w: job %s", ErrNotFound, id)
	}
	j := s.st.Jobs[i].BackupJobRequest
	s.mu.Unlock()
	// The pools may have changed since the job was saved: check again.
	j2, err := s.validate(ctx, j)
	if err != nil {
		return err
	}
	argv := BackupArgv(s.pacing, j2.Pacing, j2.Mode == "mirror", j2.Sources, j2.Target)
	return s.start(types.BackupRun{JobID: j.ID, JobName: j.Name, Kind: "backup", Trigger: trigger}, []plan{{argv, j2.Pacing, j2.Target}})
}

// Restore copies items from a job's target back to where they came from, or
// into another folder.
func (s *Service) Restore(ctx context.Context, r types.RestoreRequest) (types.BackupData, error) {
	s.mu.Lock()
	i := s.findLocked(r.JobID)
	var j types.BackupJobRequest
	if i >= 0 {
		j = s.st.Jobs[i].BackupJobRequest
	}
	s.mu.Unlock()
	if i < 0 {
		return s.Data(ctx), fmt.Errorf("%w: job %s", ErrNotFound, r.JobID)
	}
	plans, err := s.restorePlans(ctx, j, r)
	if err != nil {
		return s.Data(ctx), err
	}
	run := types.BackupRun{JobID: j.ID, JobName: j.Name, Kind: "restore", Trigger: "manual"}
	if err := s.start(run, plans); err != nil {
		return s.Data(ctx), err
	}
	return s.Data(ctx), nil
}

// restorePlans maps every chosen item to its destination folder and groups
// them into one rsync per folder.
func (s *Service) restorePlans(ctx context.Context, j types.BackupJobRequest, r types.RestoreRequest) ([]plan, error) {
	if len(r.Paths) == 0 {
		return nil, invalid("pick at least one file or folder to restore")
	}
	if len(r.Paths) > 500 {
		return nil, invalid("pick at most 500 items at once; restore their folder instead")
	}
	roots := s.roots(ctx)
	target := filepath.Clean(j.Target)
	bySource := map[string]string{}
	for _, src := range j.Sources {
		bySource[filepath.Base(src)] = src
	}
	dest := ""
	if r.Destination != "" {
		d, err := cleanPath(r.Destination, "the destination", roots)
		if err != nil {
			return nil, err
		}
		if within(d, target) {
			return nil, invalid("the destination %s is inside the backup itself", d)
		}
		dest = d
	}
	groups := map[string][]string{}
	var order []string
	for _, raw := range r.Paths {
		p, err := cleanPath(raw, "the item", roots)
		if err != nil {
			return nil, err
		}
		if p == target || !within(p, target) {
			return nil, invalid("%s is not inside this job's backup (%s)", p, target)
		}
		if _, err := os.Lstat(p); err != nil {
			return nil, invalid("%s is not in the backup", p)
		}
		to := dest
		if to == "" {
			rel := strings.TrimPrefix(p, target+"/")
			top, _, _ := strings.Cut(rel, "/")
			src, ok := bySource[top]
			if !ok {
				return nil, invalid("%s did not come from this job's sources, so it has no original place; restore it to a folder instead", p)
			}
			// target/<name>/a/b -> <dir of source>/<name>/a, then rsync adds b.
			to = filepath.Dir(filepath.Join(filepath.Dir(src), rel))
			if rootOf(to, roots) == "" {
				return nil, invalid("the original place of %s (%s) is not on a mounted pool", p, to)
			}
		}
		if _, ok := groups[to]; !ok {
			order = append(order, to)
		}
		groups[to] = append(groups[to], p)
	}
	plans := make([]plan, 0, len(order))
	for _, to := range order {
		plans = append(plans, plan{RestoreArgv(s.pacing, j.Pacing, r.KeepExisting, groups[to], to), j.Pacing, to})
	}
	return plans, nil
}

// start claims the single run slot and runs plans in the background.
func (s *Service) start(run types.BackupRun, plans []plan) error {
	s.mu.Lock()
	if s.running != nil {
		cur := s.running
		s.mu.Unlock()
		return fmt.Errorf("%w: %s of %s is running; one copy at a time keeps the disks responsive", ErrBusy, cur.Kind, cur.JobName)
	}
	cmds := make([]string, len(plans))
	for i, p := range plans {
		cmds[i] = shellQuote(p.argv)
	}
	run.ID = newID()
	run.State = "running"
	run.Started = s.d.Now().UTC().Format(time.RFC3339)
	run.Percent = -1
	run.Command = strings.Join(cmds, "\n")
	run.Log = []string{}
	ctx, cancel := context.WithCancel(context.Background())
	s.running, s.cancel, s.done = &run, cancel, make(chan struct{})
	s.live.userPaused, s.live.resting, s.live.pgid, s.live.stopped = false, false, 0, false
	s.live.skipRest = make(chan struct{}, 1)
	s.live.lines, s.live.lastRunPub = nil, time.Time{}
	s.lineLocked(fmt.Sprintf("-- %s of %s started (%s)", run.Kind, run.JobName, run.Trigger))
	for _, c := range cmds {
		s.lineLocked("$ " + c)
	}
	s.publishRunLocked(true)
	s.pushRunLocked(run)
	saved := make([]savedPlan, len(plans))
	for i, p := range plans {
		saved[i] = savedPlan{p.argv, p.pc, p.dest}
	}
	s.st.Active = &activeRun{RunID: run.ID, Plans: saved}
	_ = s.saveLocked()
	s.mu.Unlock()
	log.Printf("backup: %s of %s started (%s): %s", run.Kind, run.JobName, run.Trigger, run.Command)
	go s.execute(ctx, plans, false)
	return nil
}

// pushRunLocked puts a run at the head of the history (replacing an older
// copy of the same run).
func (s *Service) pushRunLocked(r types.BackupRun) {
	runs := []types.BackupRun{r}
	for _, o := range s.st.Runs {
		if o.ID != r.ID {
			runs = append(runs, o)
		}
	}
	if len(runs) > maxRuns {
		runs = runs[:maxRuns]
	}
	s.st.Runs = runs
}

// execute runs each command in turn and records the outcome. resumed skips
// the destination check: the copy already passed it before Cortex restarted.
func (s *Service) execute(ctx context.Context, plans []plan, resumed bool) {
	var failure string
	checked := map[string]bool{}
	s.mu.Lock()
	runID := s.running.ID
	s.mu.Unlock()
	for _, p := range plans {
		if resumed {
			break
		}
		if checked[p.dest] {
			continue
		}
		checked[p.dest] = true
		s.mu.Lock()
		s.lineLocked("-- checking that " + p.dest + " accepts writes")
		s.mu.Unlock()
		if err := s.d.Probe(p.dest); err != nil {
			failure = "Not started: " + err.Error()
			break
		}
	}
	for i, p := range plans {
		if failure != "" {
			break
		}
		if len(plans) > 1 {
			s.update(func(r *types.BackupRun) { r.Percent = -1; r.Rate = ""; r.Done = "" })
		}
		var lastMsg string
		stopRests := make(chan struct{})
		restsDone := make(chan struct{})
		go s.rests(ctx, stopRests, restsDone, p.pc)
		err := s.d.Stream(ctx, runID+"-"+strconv.Itoa(i), p.argv, func(line string) {
			s.mu.Lock()
			defer s.mu.Unlock()
			r := s.running
			if pr, ok := parseProgress(line); ok {
				// Several commands: show overall progress through them.
				r.Percent = (i*100 + pr.Percent) / len(plans)
				r.Rate, r.Done = pr.Rate, pr.Done
				s.publishRunLocked(false)
				return
			}
			if strings.TrimSpace(line) == "" {
				return
			}
			if strings.HasPrefix(line, "rsync:") || strings.HasPrefix(line, "rsync error") {
				lastMsg = line
			}
			r.Log = append(r.Log, line)
			if len(r.Log) > maxLogLines {
				r.Log = r.Log[len(r.Log)-maxLogLines:]
			}
			s.lineLocked(line)
		}, func(pgid int) {
			s.mu.Lock()
			s.startedLocked(pgid)
			s.mu.Unlock()
		})
		close(stopRests)
		<-restsDone
		s.mu.Lock()
		s.endedLocked()
		s.mu.Unlock()
		if ctx.Err() != nil {
			failure = "cancelled"
			break
		}
		if err != nil {
			code := exitCode(err)
			if code == 24 { // files vanished mid-copy: the rest is fine
				s.update(func(r *types.BackupRun) { r.Log = append(r.Log, "note: "+exitMessage(24)) })
				continue
			}
			failure = err.Error()
			if code > 0 {
				failure = exitMessage(code)
			}
			if lastMsg != "" {
				failure += ": " + firstWords(lastMsg, 300)
			}
			failure = explainFailure(failure, s.d.Probe(p.dest))
			break
		}
	}
	s.mu.Lock()
	r := s.running
	r.Finished = s.d.Now().UTC().Format(time.RFC3339)
	switch {
	case failure == "cancelled":
		r.State = "cancelled"
	case failure != "":
		r.State, r.Error = "failed", failure
	default:
		r.State, r.Percent = "ok", 100
	}
	s.pushRunLocked(*r)
	s.st.Active = nil
	if err := s.saveLocked(); err != nil {
		log.Printf("backup: save state: %v", err)
	}
	if s.d.Forget != nil {
		s.d.Forget(runID)
	}
	end := "-- " + r.State
	if r.Error != "" {
		end += ": " + r.Error
	}
	s.lineLocked(end)
	final := s.runCopyLocked()
	s.sendLocked(Event{Run: final, Done: true})
	s.live.userPaused = false
	done := s.done
	s.running, s.cancel, s.done = nil, nil, nil
	s.mu.Unlock()
	log.Printf("backup: %s of %s finished: %s %s", r.Kind, r.JobName, r.State, r.Error)
	close(done)
}

func (s *Service) update(f func(r *types.BackupRun)) {
	s.mu.Lock()
	if s.running != nil {
		f(s.running)
	}
	s.mu.Unlock()
}

// Cancel stops the run in progress.
func (s *Service) Cancel(ctx context.Context) (types.BackupData, error) {
	s.mu.Lock()
	cancel := s.cancel
	s.mu.Unlock()
	if cancel == nil {
		return s.Data(ctx), fmt.Errorf("%w: nothing is running", ErrNotFound)
	}
	s.mu.Lock()
	s.lineLocked("-- cancel requested")
	s.mu.Unlock()
	cancel()
	log.Printf("backup: cancel requested")
	return s.Data(ctx), nil
}

// DeleteRun removes one finished run from the history. The run in progress
// cannot be removed (cancel it first).
func (s *Service) DeleteRun(ctx context.Context, id string) (types.BackupData, error) {
	s.mu.Lock()
	if s.running != nil && s.running.ID == id {
		s.mu.Unlock()
		return s.Data(ctx), fmt.Errorf("%w: that run is still going; cancel it first", ErrBusy)
	}
	kept := make([]types.BackupRun, 0, len(s.st.Runs))
	for _, r := range s.st.Runs {
		if r.ID != id {
			kept = append(kept, r)
		}
	}
	if len(kept) == len(s.st.Runs) {
		s.mu.Unlock()
		return s.Data(ctx), fmt.Errorf("%w: no run %s in the history", ErrNotFound, id)
	}
	s.st.Runs = kept
	err := s.saveLocked()
	s.mu.Unlock()
	log.Printf("backup: run %s removed from the history", id)
	return s.Data(ctx), err
}

// ClearHistory removes every finished run; the run in progress stays.
func (s *Service) ClearHistory(ctx context.Context) (types.BackupData, error) {
	s.mu.Lock()
	kept := []types.BackupRun{}
	for _, r := range s.st.Runs {
		if s.running != nil && r.ID == s.running.ID {
			kept = append(kept, r)
		}
	}
	n := len(s.st.Runs) - len(kept)
	s.st.Runs = kept
	err := s.saveLocked()
	s.mu.Unlock()
	log.Printf("backup: history cleared (%d runs)", n)
	return s.Data(ctx), err
}

// wait blocks until the current run (if any) ends. Tests use it.
func (s *Service) wait() {
	s.mu.Lock()
	done := s.done
	s.mu.Unlock()
	if done != nil {
		<-done
	}
}

// --- scheduler ---

// Tick starts the first job that is due. One at a time: the others stay due
// and start on a later tick.
func (s *Service) Tick(ctx context.Context) {
	now := s.d.Now()
	s.mu.Lock()
	if s.running != nil {
		s.mu.Unlock()
		return
	}
	var dueID string
	var slot time.Time
	for _, j := range s.st.Jobs {
		if !j.Enabled {
			continue
		}
		next := nextSlot(j.Schedule, j.Ref, j.RefIsRun, s.d.Loc)
		if !next.IsZero() && !next.After(now) {
			dueID, slot = j.ID, lastDueSlot(j.Schedule, next, now, s.d.Loc)
			break
		}
	}
	s.mu.Unlock()
	if dueID == "" {
		return
	}
	if err := s.startBackup(ctx, dueID, "schedule"); err != nil {
		if errors.Is(err, ErrBusy) {
			return
		}
		// Not runnable (a pool is gone): record it once and move on to the
		// next slot instead of retrying every tick.
		log.Printf("backup: scheduled run of %s not started: %v", dueID, err)
		s.mu.Lock()
		if i := s.findLocked(dueID); i >= 0 {
			j := s.st.Jobs[i]
			ts := now.UTC().Format(time.RFC3339)
			s.pushRunLocked(types.BackupRun{ID: newID(), JobID: j.ID, JobName: j.Name, Kind: "backup", Trigger: "schedule",
				State: "failed", Started: ts, Finished: ts, Percent: -1, Error: err.Error(), Log: []string{}})
		}
	} else {
		s.mu.Lock()
	}
	if i := s.findLocked(dueID); i >= 0 {
		s.st.Jobs[i].Ref, s.st.Jobs[i].RefIsRun = slot, true
	}
	_ = s.saveLocked()
	s.mu.Unlock()
}

// RunScheduler ticks until ctx ends.
func (s *Service) RunScheduler(ctx context.Context) {
	t := time.NewTicker(s.d.Tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Tick(ctx)
		}
	}
}

// Sync is the backup jobs as a syncable dataset (the master keeps a copy).
// The export carries the whole state file; a restore takes back only the
// jobs and keeps this daemon's run history and the run in progress.
func (s *Service) Sync() modules.Syncable { return backupSync{s} }

type backupSync struct{ s *Service }

func (x backupSync) Export() (modules.Stamp, json.RawMessage, error) {
	x.s.mu.Lock()
	defer x.s.mu.Unlock()
	b, err := json.Marshal(x.s.st)
	return x.s.st.Stamp, b, err
}

func (x backupSync) Import(_ context.Context, from modules.Stamp, data json.RawMessage) error {
	var in state
	if err := json.Unmarshal(data, &in); err != nil {
		return fmt.Errorf("backup jobs: %w", err)
	}
	if in.Jobs == nil {
		in.Jobs = []job{}
	}
	x.s.mu.Lock()
	defer x.s.mu.Unlock()
	x.s.st.Jobs = in.Jobs
	if x.s.st.Version < from.Version {
		x.s.st.Version = from.Version
	}
	log.Printf("backup: %d jobs restored from the master's copy (v%d)", len(in.Jobs), from.Version)
	return x.s.saveLocked()
}
