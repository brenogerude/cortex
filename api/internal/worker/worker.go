// internal/worker/worker.go
package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"time"
)

type Kind int

const (
	TimeSeries Kind = iota
	State
)

// Task describes one polled dataset.
type Task struct {
	Name     string
	Kind     Kind
	Interval time.Duration
	Collect  func(ctx context.Context) (any, error)
	Persist  func(name string, kind Kind, t time.Time, data any)
	Publish  func(name string, data any)
	// Kick, when set, runs a collect right away. The sender passes a channel
	// that is closed once the fresh value is published (see Kicker).
	Kick <-chan chan struct{}
}

// Kicker runs a group of tasks now (the manual Refresh) instead of waiting
// for their next tick. Each kicked collect runs on its task's own goroutine,
// so it never overlaps a scheduled one.
type Kicker struct{ chans []chan chan struct{} }

// Channel registers one task; put the result in Task.Kick.
func (k *Kicker) Channel() chan chan struct{} {
	c := make(chan chan struct{})
	k.chans = append(k.chans, c)
	return c
}

// Now kicks every registered task and waits until all have published, or
// until ctx ends.
func (k *Kicker) Now(ctx context.Context) error {
	var dones []chan struct{}
	for _, c := range k.chans {
		done := make(chan struct{})
		select {
		case c <- done:
			dones = append(dones, done)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	for _, d := range dones {
		select {
		case <-d:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// Run polls on Interval until ctx is cancelled. It carries the previous
// marshaled value across ticks so State datasets can dedupe.
func Run(ctx context.Context, t Task) {
	tick := time.NewTicker(t.Interval)
	defer tick.Stop()
	var prev []byte
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			prev = t.Step(ctx, prev)
		case done := <-t.Kick:
			// nil prev: a State value is published even when unchanged, so
			// the card's last-run time moves and the UI sees the refresh.
			prev = t.Step(ctx, nil)
			close(done)
		}
	}
}

// Step runs one collect/compare/emit cycle and returns the marshaled current
// value for the next comparison. A collect error keeps the previous value
// (logged once per occurrence) rather than emitting a zeroed frame.
func (t Task) Step(ctx context.Context, prev []byte) []byte {
	v, err := t.Collect(ctx)
	if err != nil {
		log.Printf("worker %s collect: %v", t.Name, err)
		return prev
	}
	cur, err := json.Marshal(v)
	if err != nil {
		log.Printf("worker %s marshal: %v", t.Name, err)
		return prev
	}
	now := time.Now().UTC()
	switch t.Kind {
	case TimeSeries:
		t.Persist(t.Name, t.Kind, now, v)
		t.Publish(t.Name, v)
	case State:
		if !bytes.Equal(prev, cur) {
			t.Persist(t.Name, t.Kind, now, v)
			t.Publish(t.Name, v)
		}
	}
	return cur
}
