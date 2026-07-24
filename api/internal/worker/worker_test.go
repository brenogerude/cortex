// internal/worker/worker_test.go
package worker

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestStepStateDedup(t *testing.T) {
	var published, persisted int
	seq := []any{
		map[string]int{"v": 1}, // A -> change (prev empty)
		map[string]int{"v": 1}, // A -> no change
		map[string]int{"v": 2}, // B -> change
	}
	i := 0
	task := Task{
		Name: "scrub",
		Kind: State,
		Collect: func(context.Context) (any, error) {
			v := seq[i]
			i++
			return v, nil
		},
		Persist: func(string, Kind, time.Time, any) { persisted++ },
		Publish: func(string, any) { published++ },
	}
	var prev []byte
	for range seq {
		prev = task.Step(context.Background(), prev)
	}
	if published != 2 {
		t.Errorf("published = %d, want 2 (A and B, not repeated A)", published)
	}
	if persisted != 2 {
		t.Errorf("persisted = %d, want 2", persisted)
	}
}

func TestStepTimeSeriesAlwaysPersists(t *testing.T) {
	var published, persisted int
	task := Task{
		Name:    "telemetry",
		Kind:    TimeSeries,
		Collect: func(context.Context) (any, error) { return map[string]int{"v": 1}, nil },
		Persist: func(string, Kind, time.Time, any) { persisted++ },
		Publish: func(string, any) { published++ },
	}
	var prev []byte
	for i := 0; i < 3; i++ {
		prev = task.Step(context.Background(), prev)
	}
	if persisted != 3 || published != 3 {
		t.Errorf("persisted=%d published=%d, want 3/3 (time-series pushes every tick)", persisted, published)
	}
}

func TestKickPublishesUnchangedState(t *testing.T) {
	testCases := []struct {
		given, then string
		kicks       int
		want        int
	}{
		{"a task that ran once", "one kick publishes again although the value did not change", 1, 2},
		{"a task that ran once", "each kick publishes", 3, 4},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN kicked -> THEN "+tc.then, func(t *testing.T) {
			published := make(chan struct{}, 10)
			k := &Kicker{}
			task := Task{
				Name: "disks", Kind: State, Interval: time.Hour,
				Collect: func(context.Context) (any, error) { return 1, nil },
				Persist: func(string, Kind, time.Time, any) {},
				Publish: func(string, any) { published <- struct{}{} },
				Kick:    k.Channel(),
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			task.Step(ctx, nil) // the warm start publishes once
			go Run(ctx, task)
			for i := 0; i < tc.kicks; i++ {
				kctx, kc := context.WithTimeout(ctx, time.Second)
				if err := k.Now(kctx); err != nil {
					t.Fatal(err)
				}
				kc()
			}
			if got := len(published); got != tc.want {
				t.Fatalf("published %d times, want %d", got, tc.want)
			}
		})
	}
}

func TestKickerNowGivesUpWhenNobodyListens(t *testing.T) {
	k := &Kicker{}
	_ = k.Channel() // registered, but no Run loop reads it
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := k.Now(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
}
