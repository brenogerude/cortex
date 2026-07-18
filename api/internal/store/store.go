// internal/store/store.go
package store

import (
	"sync"

	"cortex/api/internal/types"
)

// Store holds the latest State (card slots) and telemetry snapshot behind an
// RWMutex, and fans out named change notifications to SSE subscribers.
type Store struct {
	mu        sync.RWMutex
	cards     map[types.CardId]types.CardSlot
	telemetry types.ResourceSnapshot
	// procs is the full process table from the latest telemetry sample. Kept
	// in memory only: the persisted snapshot carries just the top few.
	procs []types.ProcInfo

	subMu sync.Mutex
	subs  map[int]*Subscription
	next  int
}

func New() *Store {
	s := &Store{
		cards: make(map[types.CardId]types.CardSlot),
		subs:  make(map[int]*Subscription),
	}
	return s
}

func (s *Store) SetCard(id types.CardId, slot types.CardSlot) {
	s.mu.Lock()
	s.cards[id] = slot
	s.mu.Unlock()
	s.notify(string(id))
}

// Card returns a single card slot by id.
func (s *Store) Card(id types.CardId) (types.CardSlot, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	slot, ok := s.cards[id]
	return slot, ok
}

func (s *Store) State() types.State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := make(map[types.CardId]types.CardSlot, len(s.cards))
	for k, v := range s.cards {
		cp[k] = v
	}
	return types.State{Cards: cp}
}

func (s *Store) SetTelemetry(t types.ResourceSnapshot) {
	s.mu.Lock()
	s.telemetry = t
	s.mu.Unlock()
	s.notify("telemetry")
}

// SetProcesses replaces the full process table. It does not notify: the
// telemetry publish that follows it does.
func (s *Store) SetProcesses(p []types.ProcInfo) {
	s.mu.Lock()
	s.procs = p
	s.mu.Unlock()
}

// Processes returns a copy of the full process table.
func (s *Store) Processes() []types.ProcInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]types.ProcInfo(nil), s.procs...)
}

// Notify marks a dataset changed without changing it, so subscribers re-read
// it (e.g. telemetry after the health thresholds that judge it change).
func (s *Store) Notify(name string) { s.notify(name) }

// Subscribers is the number of open subscriptions (SSE clients).
func (s *Store) Subscribers() int {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	return len(s.subs)
}

func (s *Store) Telemetry() types.ResourceSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.telemetry
}

// Subscription is one SSE client's view of the change stream. notify marks a
// dataset dirty and pulses wake (buffered-1); the consumer waits on Wake then
// Drain to collect every dataset changed since the last drain. Nothing is
// dropped: repeat changes to a dataset coalesce into one set entry and repeat
// pulses coalesce into one wake.
type Subscription struct {
	wake  chan struct{}
	mu    sync.Mutex
	dirty map[string]bool
}

// Wake pulses whenever at least one dataset became dirty since the last drain.
func (sub *Subscription) Wake() <-chan struct{} { return sub.wake }

// Drain returns and clears the set of dataset names changed since the last call.
func (sub *Subscription) Drain() []string {
	sub.mu.Lock()
	defer sub.mu.Unlock()
	names := make([]string, 0, len(sub.dirty))
	for n := range sub.dirty {
		names = append(names, n)
	}
	sub.dirty = make(map[string]bool)
	return names
}

// Subscribe registers a client and returns its Subscription plus a cancel func.
func (s *Store) Subscribe() (*Subscription, func()) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	id := s.next
	s.next++
	sub := &Subscription{wake: make(chan struct{}, 1), dirty: make(map[string]bool)}
	s.subs[id] = sub
	return sub, func() {
		s.subMu.Lock()
		defer s.subMu.Unlock()
		if _, ok := s.subs[id]; ok {
			delete(s.subs, id)
			close(sub.wake)
		}
	}
}

// notify records name in every subscriber's dirty set (under subMu) then pulses
// its wake non-blockingly. The name is safe in the set before the pulse, so a
// coalesced (dropped) pulse never loses a change - the next drain still sees it.
func (s *Store) notify(name string) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	for _, sub := range s.subs {
		sub.mu.Lock()
		sub.dirty[name] = true
		sub.mu.Unlock()
		select {
		case sub.wake <- struct{}{}:
		default:
		}
	}
}
