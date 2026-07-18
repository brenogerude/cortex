// internal/store/store_test.go
package store

import (
	"sync"
	"testing"
	"time"

	"cortex/api/internal/types"
)

func TestSetAndGetCard(t *testing.T) {
	s := New()
	s.SetCard(types.CardDrives, types.CardSlot{LastRun: "t"})
	got := s.State()
	if _, ok := got.Cards[types.CardDrives]; !ok {
		t.Fatal("drives card missing")
	}
}

func TestStateReturnsCopy(t *testing.T) {
	s := New()
	s.SetCard(types.CardDrives, types.CardSlot{LastRun: "t"})
	got := s.State()
	got.Cards[types.CardMounts] = types.CardSlot{} // mutate the copy
	if _, ok := s.State().Cards[types.CardMounts]; ok {
		t.Fatal("State() must return a copy; internal map was mutated")
	}
}

func TestConcurrentAccess(t *testing.T) {
	s := New()
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); s.SetCard(types.CardDrives, types.CardSlot{}) }()
		go func() { defer wg.Done(); _ = s.State() }()
	}
	wg.Wait()
}

// drainAfterWake blocks for the wake pulse then returns the drained dirty set.
func drainAfterWake(t *testing.T, sub *Subscription) []string {
	t.Helper()
	select {
	case <-sub.Wake():
		return sub.Drain()
	case <-time.After(time.Second):
		t.Fatal("no notification")
		return nil
	}
}

func contains(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

func TestSubscribeReceivesChangedDatasetName(t *testing.T) {
	s := New()
	sub, cancel := s.Subscribe()
	defer cancel()

	s.SetTelemetry(types.ResourceSnapshot{Status: types.StatusHealthy})
	if names := drainAfterWake(t, sub); !contains(names, "telemetry") {
		t.Fatalf("drained %v, want telemetry", names)
	}
}

func TestSetCardNotifiesWithCardName(t *testing.T) {
	s := New()
	sub, cancel := s.Subscribe()
	defer cancel()

	s.SetCard(types.CardDrives, types.CardSlot{LastRun: "t"})
	if names := drainAfterWake(t, sub); !contains(names, string(types.CardDrives)) {
		t.Fatalf("drained %v, want %s", names, string(types.CardDrives))
	}
}
