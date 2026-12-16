// internal/moves/run.go - the steps of a move, one after the other.
package moves

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"cortex/api/internal/types"
)

// The steps, in order. The source runs until stepStop.
const (
	stepPull    = "pull"    // the target downloads the images
	stepFolders = "folders" // folders, a first time
	stepCreate  = "create"  // the target makes the containers and volumes
	stepVolumes = "volumes" // volumes, a first time
	stepAgain   = "again"   // all of it again: how long the last one takes
	stepReady   = "ready"   // waits for the user
	stepCatchUp = "catchup" // once more, when it waited
	stepPorts   = "ports"   // the target's ports are free
	stepStop    = "stop"    // the source stops
	stepLast    = "last"    // what changed since
	stepUp      = "up"      // the target starts
	stepHealth  = "health"  // and gets healthy

	stepFinish = "finish" // the source's containers go
	stepDrop   = "drop"   // the target's go
	stepReturn = "return" // the source's start again
)

var next = map[string]string{
	stepPull: stepFolders, stepFolders: stepCreate, stepCreate: stepVolumes, stepVolumes: stepAgain, stepAgain: stepReady,
	stepReady: stepCatchUp, stepCatchUp: stepPorts, stepPorts: stepStop, stepStop: stepLast, stepLast: stepUp, stepUp: stepHealth,
}

// down: the source is stopped in this step, so time counts.
func down(step string) bool {
	return slices.Contains([]string{stepStop, stepLast, stepUp, stepHealth}, step)
}

// readyFresh is how old the last pass may be without another one.
const readyFresh = 30 * time.Second

func (s *Service) run(ctx context.Context, m *move) {
	for ctx.Err() == nil {
		s.mu.Lock()
		state, step := m.State, m.Step
		s.mu.Unlock()
		switch state {
		case "copying", "ready", "switching":
			err := s.patiently(ctx, m, down(step), func() error { return s.step(ctx, m, step) })
			switch {
			case ctx.Err() != nil:
				return
			case errors.As(err, new(portTaken)):
				// The source still runs: the user frees it and says so.
				s.change(m, func() {
					m.Step, m.Auto, m.Blocked = stepReady, false, err.Error()
					s.sayLocked(m, "Not switched over. %v", err)
				})
			case err != nil:
				s.change(m, func() {
					m.Error, m.Then, m.State, m.Step = err.Error(), "failed", "returning", stepDrop
					s.sayLocked(m, "Failed: %v", err)
				})
			case step == stepHealth:
				s.change(m, func() { m.State, m.Step = "finishing", stepFinish })
			default:
				s.change(m, func() { m.Step, m.Job = next[step], "" })
			}
		case "returning":
			if !s.goBack(ctx, m) {
				return
			}
		case "finishing":
			err := s.patiently(ctx, m, false, func() error { return s.finish(ctx, m) })
			if ctx.Err() != nil {
				return
			}
			s.change(m, func() {
				if m.Error = ""; err != nil {
					m.Error = err.Error() // waits for "retry"
					return
				}
				m.State, m.Ended = "finished", now()
			})
			return
		default:
			return
		}
	}
}

// portTaken is why a port of the stack cannot open on the target.
type portTaken string

func (p portTaken) Error() string { return string(p) }

// patiently runs f until it ends well or with a reason of its own. A machine
// that does not answer is tried again: for as long as it takes while the
// source runs, not longer than Lost when people are waiting.
func (s *Service) patiently(ctx context.Context, m *move, hurry bool, f func() error) error {
	var since time.Time // it stopped answering
	pause := s.t.Retry
	for {
		began := time.Now()
		err := f()
		if err == nil || !lost(err) && !errors.Is(err, errBusy) || ctx.Err() != nil {
			s.waits(m, "")
			return err
		}
		if since.IsZero() || time.Since(began) > time.Minute { // it got somewhere
			since = time.Now()
		}
		if hurry && time.Since(since) > s.t.Lost {
			s.waits(m, "")
			return err
		}
		s.waits(m, err.Error())
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pause):
		}
		pause = min(pause*2, 30*time.Second)
		if hurry {
			pause = min(pause, 5*time.Second)
		}
	}
}

func (s *Service) waits(m *move, why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m.Waits = why
}

func (s *Service) step(ctx context.Context, m *move, step string) error {
	switch step {
	case stepPull:
		return s.job(ctx, m, "pull", "Downloading the images on %s")
	case stepFolders:
		return s.first(ctx, m, "folders", func(c types.MoveCopy) bool { return c.Volume == "" && !c.Once })
	case stepCreate:
		return s.job(ctx, m, "create", "Making the containers on %s, without starting them")
	case stepVolumes:
		return s.first(ctx, m, "volumes", func(c types.MoveCopy) bool { return c.Volume != "" && !c.Once })
	case stepAgain:
		return s.pass(ctx, m)
	case stepReady:
		return s.ready(ctx, m)
	case stepCatchUp:
		if time.Since(m.fresh) < readyFresh {
			return nil
		}
		return s.pass(ctx, m)
	case stepPorts:
		var v types.MoveHealth
		if err := s.ask(ctx, m.To, "GET", "/ports?id="+m.ID, nil, &v); err != nil || v.Waits == "" {
			return err
		}
		return portTaken(v.Waits)
	case stepStop:
		clean := []string{}
		for _, c := range m.Copies {
			if m.Clean {
				clean = append(clean, c.Source)
			}
		}
		s.change(m, func() {
			m.State = "switching"
			if m.DownAt == "" {
				m.DownAt = now()
				s.sayLocked(m, "Stopping %s on %s", cmp.Or(strings.Join(m.What.Services, ", "), m.Source), m.FromHost)
			}
		})
		return s.ask(ctx, m.From, "POST", "/leave", types.MoveStop{ID: m.ID, What: m.What, To: m.ToHost, Confirm: m.Confirm, Clean: clean}, nil)
	case stepLast:
		return s.copies(ctx, m, all)
	case stepUp:
		return s.job(ctx, m, "start", "Starting it on %s")
	case stepHealth:
		return s.health(ctx, m)
	}
	return fmt.Errorf("no step %q", step)
}

func all(types.MoveCopy) bool { return true }

// first copies what want picks for the first time.
func (s *Service) first(ctx context.Context, m *move, what string, want func(types.MoveCopy) bool) error {
	if !slices.ContainsFunc(m.Copies, want) {
		return nil
	}
	s.say(m, "Copying the %s to %s", what, m.ToHost)
	start := time.Now()
	if err := s.copies(ctx, m, want); err != nil {
		return err
	}
	s.say(m, "Copied the %s in %s", what, took(time.Since(start)))
	return nil
}

// took is a time in words: one under a second is not "0 s".
func took(d time.Duration) string {
	if d < time.Second {
		return "less than 1 s"
	}
	return d.Round(time.Second).String()
}

// pass copies everything again and takes the time.
func (s *Service) pass(ctx context.Context, m *move) error {
	if len(m.Copies) == 0 {
		return nil
	}
	start := time.Now()
	if err := s.copies(ctx, m, all); err != nil {
		return err
	}
	m.fresh = time.Now()
	s.change(m, func() {
		d := time.Since(start)
		m.Pass = int(d.Seconds())
		s.sayLocked(m, "Copied what changed since then in %s", took(d))
	})
	return nil
}

// ready waits for the user, unless they said not to.
func (s *Service) ready(ctx context.Context, m *move) error {
	s.mu.Lock()
	auto := m.Auto
	s.mu.Unlock()
	if !auto {
		s.change(m, func() { m.State = "ready"; s.sayLocked(m, "Ready to switch over") })
		for !auto {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-m.wake:
			}
			s.mu.Lock()
			auto = m.Auto
			s.mu.Unlock()
		}
	}
	s.change(m, func() { m.State = "copying" })
	return nil
}

// job has the target run a part and follows it to its end.
func (s *Service) job(ctx context.Context, m *move, part, about string) error {
	if m.Job == "" {
		s.say(m, about, m.ToHost)
		var j types.StackJob
		if err := s.ask(ctx, m.To, "POST", "/prepare", types.MoveStep{ID: m.ID, Part: part}, &j); err != nil {
			return err
		}
		s.change(m, func() { m.Job = j.ID })
	}
	for {
		var v types.StackJobNow
		err := s.ask(ctx, m.To, "GET", "/job?stack="+m.Name, nil, &v)
		var no refusal
		if errors.As(err, &no) && no.code == 404 || err == nil && v.Job.ID != m.Job {
			// Cortex restarted there and forgot it: once more.
			s.change(m, func() { m.Job = "" })
			return s.job(ctx, m, part, about)
		}
		if err != nil {
			return err
		}
		switch v.Job.State {
		case "done":
			return nil
		case "failed":
			s.change(m, func() {
				for _, l := range v.Lines[max(0, len(v.Lines)-8):] {
					s.sayLocked(m, "%s: %s", m.ToHost, l)
				}
			})
			return errors.New(v.Job.Error)
		}
		if !sleep(ctx, s.t.Poll) {
			return ctx.Err()
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// health waits until everything of the stack runs and stays so.
func (s *Service) health(ctx context.Context, m *move) error {
	wait := s.t.Wait
	if m.Wait > 0 {
		wait = time.Duration(m.Wait) * time.Second
	}
	end := time.Now().Add(wait)
	var good, bad time.Time
	for {
		var h types.MoveHealth
		if err := s.ask(ctx, m.To, "GET", "/health?id="+m.ID, nil, &h); err != nil {
			return err
		}
		n := time.Now()
		if h.Broken == "" {
			bad = time.Time{}
		} else if bad.IsZero() {
			bad = n
		} else if n.Sub(bad) >= s.t.Steady {
			return fmt.Errorf("it does not stay up on %s: %s", m.ToHost, h.Broken)
		}
		switch {
		case h.Broken != "" || h.Waits != "":
			good = time.Time{}
		case good.IsZero():
			good = n
		case n.Sub(good) >= s.t.Steady:
			at, _ := time.Parse(time.RFC3339, m.DownAt)
			s.change(m, func() {
				m.Down = max(1, int(good.Sub(at).Seconds()))
				s.sayLocked(m, "It runs on %s. Nothing answered for %d s", m.ToHost, m.Down)
			})
			return nil
		}
		if n.After(end) && good.IsZero() {
			return fmt.Errorf("it was not ready on %s in %s: %s", m.ToHost, wait, strings.TrimPrefix(h.Broken+h.Waits, " "))
		}
		if !sleep(ctx, s.t.Poll) {
			return ctx.Err()
		}
	}
}

// goBack takes the target's part down and starts the source again. The
// source does not wait for a target that is off; the target's part is then
// taken down when it is back. False: it stops here.
func (s *Service) goBack(ctx context.Context, m *move) bool {
	id := types.MoveStep{ID: m.ID}
	drop := func() error {
		err := s.ask(ctx, m.To, "POST", "/drop", id, nil)
		return err
	}
	stopped := m.DownAt != ""
	if m.Step == stepDrop {
		err := drop()
		for busy := time.Now(); errors.Is(err, errBusy) && (!stopped || time.Since(busy) < s.t.Lost); err = drop() {
			s.waits(m, "Waiting for "+m.ToHost+" to end what it does")
			if !sleep(ctx, s.t.Retry) {
				return false
			}
		}
		dropped := err == nil
		if err != nil {
			s.say(m, "%s still has its part: %v", m.ToHost, err)
		}
		if stopped {
			err := s.patiently(ctx, m, false, func() error {
				return s.ask(ctx, m.From, "POST", "/return", id, nil)
			})
			if ctx.Err() != nil {
				return false
			}
			s.change(m, func() {
				if err == nil {
					s.sayLocked(m, "It runs on %s again", m.FromHost)
				} else {
					m.Error = "It could not be started on " + m.FromHost + " again: " + err.Error()
					s.sayLocked(m, "%s", m.Error)
				}
			})
			if err != nil {
				return false // waits for "retry"
			}
		}
		if !dropped {
			s.change(m, func() { m.Step = stepReturn })
		}
	}
	if m.Step == stepReturn {
		if err := s.patiently(ctx, m, false, drop); err != nil {
			if ctx.Err() == nil {
				s.change(m, func() { m.Error = m.ToHost + " still has its part: " + err.Error() })
			}
			return false
		}
	}
	s.change(m, func() {
		m.State, m.Ended = m.Then, now()
		if len(m.Copies) > 0 {
			s.sayLocked(m, "What was copied is still on %s", m.ToHost)
		}
	})
	return true
}

// finish takes it off the source, now that it runs on the target.
func (s *Service) finish(ctx context.Context, m *move) error {
	var v types.MoveLeft
	if err := s.ask(ctx, m.From, "POST", "/forget", types.MoveStep{ID: m.ID}, &v); err != nil {
		return err
	}
	s.change(m, func() {
		s.sayLocked(m, "Removed from %s", m.FromHost)
		if m.Clean && len(v.Left) == 0 {
			s.sayLocked(m, "Deleted what was copied from %s", m.FromHost)
		}
		for _, l := range v.Left {
			s.sayLocked(m, "Kept on %s: %s", m.FromHost, l)
		}
	})
	return s.ask(ctx, m.To, "POST", "/arrived", types.MoveStep{ID: m.ID}, nil)
}
