// internal/backup/live.go - the run in progress, live: pause and resume,
// rest periods, and the stream of log lines and progress the page tails.
//
// Pausing and resting share one switch. The rsync process group is stopped
// (SIGSTOP) while the user paused it or a rest period is on, and continued
// (SIGCONT) only when neither holds, so a rest that ends during a pause
// never wakes the copy, and resuming during a rest ends the rest early.
package backup

import (
	"context"
	"fmt"
	"log"
	"syscall"
	"time"

	"cortex/api/internal/types"
)

const (
	liveLines   = 1000 // lines a new subscriber gets back (tail -f -n)
	subBuffer   = 512  // events a slow subscriber may lag behind
	runInterval = time.Second
)

// Event is one frame of the live stream: a log line or a run snapshot
// (Run is nil once nothing runs).
type Event struct {
	Line *types.BackupLogLine
	Run  *types.BackupRun
	// Done marks the run snapshot that ended a run.
	Done bool
}

// liveState is the switch and the stream, guarded by Service.mu.
type liveState struct {
	pgid       int  // the running command's process group, 0 between commands
	stopped    bool // SIGSTOP sent and not undone
	userPaused bool
	resting    bool
	skipRest   chan struct{}
	seq        int64
	lines      []types.BackupLogLine
	subs       map[chan Event]struct{}
	lastRunPub time.Time // last progress snapshot (state changes are never held back)
}

// applyLocked sends SIGSTOP or SIGCONT when the wanted state changed.
func (s *Service) applyLocked() {
	want := s.live.userPaused || s.live.resting
	if s.running != nil {
		s.running.Paused = s.live.userPaused
	}
	if s.live.pgid == 0 || want == s.live.stopped {
		return
	}
	sig := syscall.SIGCONT
	if want {
		sig = syscall.SIGSTOP
	}
	if err := s.d.Signal(s.live.pgid, sig); err != nil {
		log.Printf("backup: signal %v to group %d: %v", sig, s.live.pgid, err)
		return
	}
	s.live.stopped = want
}

// startedLocked records a new command's process group and pauses it at once
// when the user paused the run.
func (s *Service) startedLocked(pgid int) {
	s.live.pgid, s.live.stopped = pgid, false
	s.applyLocked()
}

// endedLocked forgets the finished command's process group.
func (s *Service) endedLocked() {
	s.live.pgid, s.live.stopped, s.live.resting = 0, false, false
	if s.running != nil {
		s.running.Resting, s.running.RestUntil = false, ""
	}
}

// Pause stops the copy until Resume. Safe at any point of a run; it takes
// effect on the next command too.
func (s *Service) Pause(ctx context.Context) (types.BackupData, error) {
	s.mu.Lock()
	if s.running == nil {
		s.mu.Unlock()
		return s.Data(ctx), fmt.Errorf("%w: nothing is running", ErrNotFound)
	}
	if !s.live.userPaused {
		s.live.userPaused = true
		s.applyLocked()
		s.lineLocked("-- paused by user")
		s.persistPausedLocked()
		s.publishRunLocked(true)
	}
	s.mu.Unlock()
	log.Printf("backup: paused by user")
	return s.Data(ctx), nil
}

// Resume continues a paused copy, and ends a rest period early.
func (s *Service) Resume(ctx context.Context) (types.BackupData, error) {
	s.mu.Lock()
	if s.running == nil {
		s.mu.Unlock()
		return s.Data(ctx), fmt.Errorf("%w: nothing is running", ErrNotFound)
	}
	if s.live.resting {
		select {
		case s.live.skipRest <- struct{}{}:
		default:
		}
	}
	if s.live.userPaused {
		s.live.userPaused = false
		s.applyLocked()
		s.lineLocked("-- resumed by user")
		s.persistPausedLocked()
		s.publishRunLocked(true)
	}
	s.mu.Unlock()
	log.Printf("backup: resumed by user")
	return s.Data(ctx), nil
}

// rests rests the copy for RestMinutes after every RunMinutes of copying,
// until stop closes.
func (s *Service) rests(ctx context.Context, stop <-chan struct{}, done chan<- struct{}, pc types.BackupPacing) {
	defer close(done)
	if pc.RunMinutes <= 0 || pc.RestMinutes <= 0 {
		return
	}
	run, rest := time.Duration(pc.RunMinutes)*s.d.Minute, time.Duration(pc.RestMinutes)*s.d.Minute
	for {
		select {
		case <-stop:
			return
		case <-ctx.Done():
			return
		case <-time.After(run):
		}
		until := s.d.Now().Add(rest)
		s.mu.Lock()
		s.live.resting = true
		s.running.Resting, s.running.RestUntil = true, until.UTC().Format(time.RFC3339)
		s.applyLocked()
		s.lineLocked(fmt.Sprintf("-- resting %s so the backup disk can drain its cache", rest))
		s.publishRunLocked(true)
		s.mu.Unlock()
		select {
		case <-stop:
		case <-ctx.Done():
		case <-s.live.skipRest:
		case <-time.After(rest):
		}
		s.mu.Lock()
		s.live.resting = false
		s.running.Resting, s.running.RestUntil = false, ""
		s.applyLocked()
		s.lineLocked("-- rest over")
		s.publishRunLocked(true)
		s.mu.Unlock()
		select {
		case <-stop:
			return
		case <-ctx.Done():
			return
		default:
		}
	}
}

// Note adds an outside observation (a kernel event) to the log of the run in
// progress; nothing happens when no run is going.
func (s *Service) Note(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running == nil {
		return
	}
	s.running.Log = append(s.running.Log, text)
	if len(s.running.Log) > maxLogLines {
		s.running.Log = s.running.Log[len(s.running.Log)-maxLogLines:]
	}
	s.lineLocked(text)
}

// --- stream ---

// lineLocked adds a line to the live tail and sends it to every subscriber.
func (s *Service) lineLocked(text string) {
	s.live.seq++
	l := types.BackupLogLine{Seq: s.live.seq, Text: text}
	s.live.lines = append(s.live.lines, l)
	if len(s.live.lines) > liveLines {
		s.live.lines = s.live.lines[len(s.live.lines)-liveLines:]
	}
	s.sendLocked(Event{Line: &l})
}

// publishRunLocked sends a run snapshot: at once when force, otherwise at
// most once per runInterval (progress ticks many times a second).
func (s *Service) publishRunLocked(force bool) {
	if !force {
		now := time.Now()
		if now.Sub(s.live.lastRunPub) < runInterval {
			return
		}
		s.live.lastRunPub = now
	}
	s.sendLocked(Event{Run: s.runCopyLocked()})
}

func (s *Service) runCopyLocked() *types.BackupRun {
	if s.running == nil {
		return nil
	}
	cp := *s.running
	cp.Log = nil // the stream carries lines on their own
	return &cp
}

// sendLocked never blocks: a subscriber that fell subBuffer events behind
// misses lines, the run keeps going.
func (s *Service) sendLocked(e Event) {
	for ch := range s.live.subs {
		select {
		case ch <- e:
		default:
		}
	}
}

// Subscribe returns the run in progress (nil when none), the last lines of
// its log, and a channel of what follows. cancel must be called.
func (s *Service) Subscribe() (run *types.BackupRun, tail []types.BackupLogLine, ch <-chan Event, cancel func()) {
	c := make(chan Event, subBuffer)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.live.subs == nil {
		s.live.subs = map[chan Event]struct{}{}
	}
	s.live.subs[c] = struct{}{}
	tail = append([]types.BackupLogLine{}, s.live.lines...)
	return s.runCopyLocked(), tail, c, func() {
		s.mu.Lock()
		delete(s.live.subs, c)
		s.mu.Unlock()
	}
}

// status sums up the run in progress for the page.
func (s *Service) statusLocked() string {
	switch {
	case s.running == nil:
		return "idle"
	case s.live.userPaused:
		return "paused"
	case s.live.resting:
		return "resting"
	}
	return "running"
}
