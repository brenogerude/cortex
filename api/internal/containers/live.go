// internal/containers/live.go - what is read only while someone looks: what
// the containers use, and what they write.
package containers

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/docker"
)

const (
	// useEvery is the pause between two readings of the usage.
	useEvery = 2 * time.Second
	// useAtOnce is how many containers are read at the same time.
	useAtOnce = 6
	// logEvery groups lines into one frame.
	logEvery = 150 * time.Millisecond
	// logHeld is how many lines wait for a slow reader before lines drop.
	logHeld = 20000
	// logFrame is the most lines of one frame.
	logFrame = 1000
	// revive is how often a container that ended is looked at, to follow it
	// again when it runs again.
	revive = 2 * time.Second
)

// SubscribeUse follows what the running containers use. Nothing is read
// while nobody is subscribed. The containers come from the page's own watch,
// so a reader of this also holds a Subscribe.
func (s *Service) SubscribeUse() (<-chan types.ContainerUsage, func()) {
	ch := make(chan types.ContainerUsage, 1)
	s.mu.Lock()
	s.users[ch] = true
	if s.stopUse == nil {
		ctx, cancel := context.WithCancel(context.Background())
		s.stopUse = cancel
		go s.measure(ctx)
	}
	s.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			delete(s.users, ch)
			if len(s.users) == 0 {
				s.stopUse()
				s.stopUse = nil
			}
		})
	}
}

func (s *Service) measure(ctx context.Context) {
	before := map[string]docker.Sample{}
	for {
		now := s.samples(ctx)
		out := types.ContainerUsage{Use: map[string]types.ContainerUse{}}
		for id, b := range now {
			if a, ok := before[id]; ok {
				out.Use[id] = use(a, b)
			}
		}
		s.mu.Lock()
		if ctx.Err() != nil {
			s.mu.Unlock()
			return
		}
		if len(before) > 0 {
			for ch := range s.users {
				select {
				case <-ch:
				default:
				}
				ch <- out
			}
		}
		s.mu.Unlock()
		pause := useEvery
		if len(before) == 0 {
			pause /= 4 // the first figures need two readings
		}
		before = now
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

// samples reads every running container once. One that cannot be read (it
// just ended) is left out.
func (s *Service) samples(ctx context.Context) map[string]docker.Sample {
	s.mu.Lock()
	var ids []string
	if s.have && s.last.Engine.State == types.EngineRunning {
		for _, c := range s.last.Containers {
			if c.State == "running" {
				ids = append(ids, c.ID)
			}
		}
	}
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	out := map[string]docker.Sample{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	gate := make(chan struct{}, useAtOnce)
	for _, id := range ids {
		gate <- struct{}{}
		wg.Go(func() {
			defer func() { <-gate }()
			if v, err := s.d.Client.Sample(ctx, id); err == nil {
				mu.Lock()
				out[id] = v
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return out
}

// use is what a container used between two samples. Counters that went back
// (it restarted) count as nothing used.
func use(a, b docker.Sample) types.ContainerUse {
	u := types.ContainerUse{Memory: b.Memory, MemoryLimit: b.MemoryLimit, PIDs: b.PIDs}
	if b.CPU > a.CPU && b.System > a.System {
		u.CPU = float64(b.CPU-a.CPU) / float64(b.System-a.System) * float64(b.CPUs) * 100
	}
	sec := b.At.Sub(a.At).Seconds()
	rate := func(x, y int64) int64 {
		if sec <= 0 || y < x {
			return 0
		}
		return int64(float64(y-x) / sec)
	}
	u.Rx, u.Tx, u.Read, u.Write = rate(a.Rx, b.Rx), rate(a.Tx, b.Tx), rate(a.Read, b.Read), rate(a.Write, b.Write)
	return u
}

// Logs follows what the containers ids write, merged by time: the last tail
// lines of each, then what comes. A container that stops is followed again
// when it starts. It returns when ctx ends.
func (s *Service) Logs(ctx context.Context, ids []string, tail int, emit func(types.ContainerLogs)) error {
	if err := s.readable(ctx); err != nil {
		return err
	}
	lines := make(chan types.ContainerLogLine, logHeld)
	var mu sync.Mutex
	dropped := 0
	for _, id := range ids {
		go s.follow(ctx, id, tail, func(l docker.Line) {
			select {
			case lines <- types.ContainerLogLine{ID: id, At: l.At, Err: l.Err, Text: l.Text}:
			default:
				mu.Lock()
				dropped++
				mu.Unlock()
			}
		})
	}
	t := time.NewTicker(logEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
		for more := true; more; {
			f := types.ContainerLogs{Lines: make([]types.ContainerLogLine, 0, len(lines))}
			for more = false; len(lines) > 0; {
				f.Lines = append(f.Lines, <-lines)
				if more = len(f.Lines) == logFrame; more {
					break
				}
			}
			mu.Lock()
			f.Dropped, dropped = dropped, 0
			mu.Unlock()
			if len(f.Lines) == 0 && f.Dropped == 0 {
				break
			}
			// The engine writes fixed-width UTC times: they sort as text.
			slices.SortStableFunc(f.Lines, func(a, b types.ContainerLogLine) int { return strings.Compare(a.At, b.At) })
			emit(f)
		}
	}
}

func (s *Service) follow(ctx context.Context, id string, tail int, line func(docker.Line)) {
	o := docker.LogOptions{Tail: tail}
	for {
		raw, err := s.d.Client.Inspect(ctx, id)
		if errors.Is(err, docker.ErrNotFound) || ctx.Err() != nil {
			return
		}
		var running, first bool
		if err == nil {
			running, o.TTY = runs(raw)
			first = o.Since == ""
		}
		if running || first {
			_ = s.d.Client.Logs(ctx, id, o, func(l docker.Line) {
				o.Since = l.At
				line(l)
			})
			if o.Since == "" { // it wrote nothing yet
				o.Since = time.Now().UTC().Format(time.RFC3339Nano)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(revive):
		}
	}
}
