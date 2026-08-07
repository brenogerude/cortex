// internal/modules/modules.go - every module's stored state carries a version
// and a last-modified time, and the registry lists them. The UI refreshes one
// page when its module changes; a later master/agent reconciliation compares
// these versions.
package modules

import (
	"sort"
	"sync"
	"time"

	"cortex/api/internal/types"
)

// Module names.
const (
	Network = "network"
	Storage = "storage"
	Backups = "backups"
	Health  = "health"
	Cluster = "cluster"
)

// Stamp is the version header a state file carries next to its data. A file
// written before stamps existed reads as version 0.
type Stamp struct {
	Version      int64  `json:"version,omitempty"`
	LastModified string `json:"lastModified,omitempty"`
}

// Bump records one more change at now.
func (s *Stamp) Bump(now time.Time) {
	s.Version++
	s.LastModified = now.UTC().Format(time.RFC3339)
}

// Source reports a dataset's current stamp.
type Source func() Stamp

type entry struct {
	dataset string
	src     Source
}

// Registry maps modules to the datasets they own.
type Registry struct {
	mu   sync.RWMutex
	mods map[string][]entry
}

func New() *Registry { return &Registry{mods: map[string][]entry{}} }

// Add registers a dataset under a module.
func (r *Registry) Add(module, dataset string, src Source) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.mods[module] = append(r.mods[module], entry{dataset, src})
}

// List returns every module, sorted by name.
func (r *Registry) List() types.ModulesData {
	r.mu.RLock()
	names := make([]string, 0, len(r.mods))
	for n := range r.mods {
		names = append(names, n)
	}
	r.mu.RUnlock()
	sort.Strings(names)
	out := types.ModulesData{Modules: make([]types.ModuleMeta, 0, len(names))}
	for _, n := range names {
		m, _ := r.Get(n)
		out.Modules = append(out.Modules, m)
	}
	return out
}

// Get returns one module.
func (r *Registry) Get(name string) (types.ModuleMeta, bool) {
	r.mu.RLock()
	es, ok := r.mods[name]
	es = append([]entry(nil), es...)
	r.mu.RUnlock()
	if !ok {
		return types.ModuleMeta{}, false
	}
	m := types.ModuleMeta{Name: name, Datasets: make([]types.DatasetMeta, 0, len(es))}
	var latest time.Time
	for _, e := range es {
		st := e.src()
		m.Version += st.Version
		m.Datasets = append(m.Datasets, types.DatasetMeta{Name: e.dataset, Version: st.Version, LastModified: st.LastModified})
		if t, err := time.Parse(time.RFC3339, st.LastModified); err == nil && t.After(latest) {
			latest = t
			m.LastModified = st.LastModified
		}
	}
	return m, true
}
