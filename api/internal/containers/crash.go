// internal/containers/crash.go - containers that crash again and again.
// Docker starts one anew after each crash, so between two crashes it looks
// like it runs: only its count of restarts gives it away.
package containers

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/docker"
)

const (
	crashEvery = time.Minute
	// crashWindow and crashTimes: this many restarts in that long is a loop.
	crashWindow = 15 * time.Minute
	crashTimes  = 3
)

// youngRe is the status of a container that started within crashWindow.
var youngRe = regexp.MustCompile(`^(Restarting|Up (Less than|\d+ seconds?|About a minute|\d minutes|1[0-5] minutes))`)

type restarts struct {
	at    time.Time
	count int
}

// crashes holds the restarts seen of one container, oldest first.
type crashes struct {
	seen []restarts
	loop int // restarts in the window, 0 when it is no loop
}

// add takes a reading and says whether a loop began with it.
func (c *crashes) add(now time.Time, count int) bool {
	if n := len(c.seen); n > 0 && count < c.seen[n-1].count {
		c.seen = nil // started by hand: the engine counts anew
	}
	c.seen = append(c.seen, restarts{now, count})
	for now.Sub(c.seen[0].at) > crashWindow {
		c.seen = c.seen[1:]
	}
	was := c.loop
	if c.loop = count - c.seen[0].count; c.loop < crashTimes {
		c.loop = 0
	}
	return was == 0 && c.loop > 0
}

// RunCrashes looks for crash loops for as long as Cortex runs, page open or
// not, so the log of activity has them.
func (s *Service) RunCrashes(ctx context.Context) {
	for {
		one, cancel := context.WithTimeout(ctx, readTimeout)
		if s.readable(one) == nil {
			if list, err := s.d.Client.Containers(one); err == nil {
				s.countCrashes(one, list, time.Now())
			}
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-time.After(crashEvery):
		}
	}
}

func (s *Service) countCrashes(ctx context.Context, list []docker.Container, now time.Time) {
	kept := map[string]*crashes{}
	changed := false
	for _, c := range list {
		s.mu.Lock()
		was := s.crashes[c.ID]
		s.mu.Unlock()
		if !youngRe.MatchString(c.Status) {
			continue // it stays up, or it stopped for good
		}
		r, _, err := s.record(ctx, c.ID)
		if err != nil {
			continue
		}
		if was == nil {
			was = &crashes{}
		}
		s.mu.Lock()
		began := was.add(now, r.RestartCount)
		s.mu.Unlock()
		if began {
			s.note("crash loop", name(c), c.Labels[labelProject], "", fmt.Errorf("%d restarts in %d minutes, last exit code %d", was.loop, int(crashWindow.Minutes()), r.State.ExitCode))
			changed = true
		}
		kept[c.ID] = was
	}
	s.mu.Lock()
	s.crashes = kept
	s.mu.Unlock()
	if changed {
		s.reread()
	}
}

// looping says how a running container crashes, "" when it does not.
func (s *Service) looping(c types.Container) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v := s.crashes[c.ID]; v != nil && v.loop > 0 {
		return fmt.Sprintf("Keeps crashing: %d restarts in the last %d minutes", v.loop, int(crashWindow.Minutes()))
	}
	return ""
}
