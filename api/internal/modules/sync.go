// internal/modules/sync.go - the datasets a daemon owns and the master keeps
// a versioned copy of (reconciliation, internal/cluster/reconcile.go). A
// daemon exports each with its stamp; a restore imports the master's copy and
// leaves the dataset at a version above the copy's, so the master then reads
// the restore as the newest state.
package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Syncable is one dataset a daemon owns.
type Syncable interface {
	Export() (Stamp, json.RawMessage, error)
	Import(ctx context.Context, from Stamp, data json.RawMessage) error
}

// SyncDataset is one exported dataset (GET /api/sync, daemon to master over
// mutual TLS only: it can hold secrets such as the VPN private key).
type SyncDataset struct {
	Module string `json:"module"`
	Name   string `json:"name"`
	Stamp
	Data json.RawMessage `json:"data"`
}

// SyncData is GET /api/sync.
type SyncData struct {
	Datasets []SyncDataset `json:"datasets"`
}

// SyncRestore is PUT /api/sync/:dataset: the master's copy to restore.
type SyncRestore struct {
	Stamp
	Data json.RawMessage `json:"data"`
}

// ErrUnknownDataset is a restore for a dataset this daemon does not own.
var ErrUnknownDataset = errors.New("no such dataset on this daemon")

type syncItem struct {
	module string
	s      Syncable
}

// SyncSet lists a daemon's syncable datasets by name.
type SyncSet struct {
	mu    sync.RWMutex
	items map[string]syncItem
}

func NewSyncSet() *SyncSet { return &SyncSet{items: map[string]syncItem{}} }

// Add registers dataset under module.
func (r *SyncSet) Add(module, dataset string, s Syncable) {
	r.mu.Lock()
	r.items[dataset] = syncItem{module, s}
	r.mu.Unlock()
}

// Export reads every dataset, sorted by name.
func (r *SyncSet) Export() (SyncData, error) {
	r.mu.RLock()
	names := make([]string, 0, len(r.items))
	for n := range r.items {
		names = append(names, n)
	}
	items := r.items
	r.mu.RUnlock()
	sort.Strings(names)
	out := SyncData{Datasets: []SyncDataset{}}
	for _, n := range names {
		st, data, err := items[n].s.Export()
		if err != nil {
			return SyncData{}, fmt.Errorf("export %s: %w", n, err)
		}
		out.Datasets = append(out.Datasets, SyncDataset{Module: items[n].module, Name: n, Stamp: st, Data: data})
	}
	return out, nil
}

// Versions is each dataset's current version, by name. A daemon reports it
// on every Status heartbeat, so a change made on the node (its own web UI, a
// local edit) reaches the master within one poll instead of the next
// minute's reconciliation.
func (r *SyncSet) Versions() map[string]int64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]int64, len(r.items))
	for n, it := range r.items {
		if st, _, err := it.s.Export(); err == nil {
			out[n] = st.Version
		}
	}
	return out
}

// Import restores one dataset from the master's copy.
func (r *SyncSet) Import(ctx context.Context, dataset string, in SyncRestore) error {
	r.mu.RLock()
	it, ok := r.items[dataset]
	r.mu.RUnlock()
	if !ok {
		return ErrUnknownDataset
	}
	return it.s.Import(ctx, in.Stamp, in.Data)
}
