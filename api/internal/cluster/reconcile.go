// internal/cluster/reconcile.go - versioned state reconciliation between the
// master and its daemons. The master keeps a copy of each daemon's domain
// state (the router config, the backup jobs, the scrub schedules) in
// <storage>/replicas/<node>/<module>.json (0600). On every daemon's
// (re)connection and once a minute it compares versions, dataset by dataset:
//   - the daemon is newer (or there is no copy): the copy takes its state;
//   - same version and content: in sync;
//   - the daemon is older: it lost or rolled back its state. Nothing is
//     pushed on its own (that would change a live host): the page offers
//     Restore, which sends the copy back (a router restore then waits for
//     Keep, like any network change);
//   - same version, other content: diverged, nothing is overwritten.
package cluster

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"time"

	"cortex/api/internal/modules"
	"cortex/api/internal/types"
	"cortex/api/pkg/shared/rpc"
)

// ErrNoCopy is a restore with nothing to restore from.
var ErrNoCopy = errors.New("the master has no copy of that dataset")

type replicaDataset struct {
	modules.Stamp
	SyncedAt string          `json:"syncedAt"`
	Data     json.RawMessage `json:"data"`
}

type replicaFile struct {
	Node     string                    `json:"node"`
	Module   string                    `json:"module"`
	Datasets map[string]replicaDataset `json:"datasets"`
}

func (s *Service) replicaPath(node, module string) string {
	return filepath.Join(s.d.Dir, "replicas", node, module+".json")
}

func (s *Service) readReplica(node, module string) replicaFile {
	f := replicaFile{Node: node, Module: module, Datasets: map[string]replicaDataset{}}
	if b, err := os.ReadFile(s.replicaPath(node, module)); err == nil {
		_ = json.Unmarshal(b, &f)
		if f.Datasets == nil {
			f.Datasets = map[string]replicaDataset{}
		}
	}
	return f
}

func (s *Service) writeReplica(f replicaFile) error {
	p := s.replicaPath(f.Node, f.Module)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(p+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(p+".tmp", p)
}

// syncCall runs one reconciliation request on a daemon.
func (s *Service) syncCall(ctx context.Context, name, method, path string, body []byte) (*rpc.CallReply, error) {
	cl, info, ok := s.clientFor(name)
	if !ok || cl == nil || info.State != "online" {
		return nil, fmt.Errorf("node %s is not online", name)
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ct := ""
	if body != nil {
		ct = "application/json"
	}
	return cl.Call(cctx, &rpc.CallRequest{Method: method, Path: path, ContentType: ct, Body: body})
}

// Reconcile compares one daemon's datasets with the master's copies and
// takes the newer daemon state into them.
func (s *Service) Reconcile(ctx context.Context, name string) types.NodeSync {
	// One reconciliation at a time (the replica files); the status map has
	// its own lock, so a slow daemon never blocks reading it.
	s.recMu.Lock()
	defer s.recMu.Unlock()
	now := s.d.Now().UTC().Format(time.RFC3339)
	out := types.NodeSync{Node: name, CheckedAt: now, Datasets: []types.DatasetSync{}}
	defer func() {
		s.syncMu.Lock()
		s.sync[name] = out
		s.syncMu.Unlock()
	}()
	rep, err := s.syncCall(ctx, name, http.MethodGet, "/api/sync", nil)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	if rep.Status == http.StatusNotFound {
		return out // a daemon without syncable state (or an older one)
	}
	var d modules.SyncData
	if rep.Status != http.StatusOK || json.Unmarshal(rep.Body, &d) != nil {
		out.Error = fmt.Sprintf("GET /api/sync: %d", rep.Status)
		return out
	}
	files := map[string]replicaFile{}
	dirty := map[string]bool{}
	for _, ds := range d.Datasets {
		f, ok := files[ds.Module]
		if !ok {
			f = s.readReplica(name, ds.Module)
			files[ds.Module] = f
		}
		cp, have := f.Datasets[ds.Name]
		st := types.DatasetSync{Module: ds.Module, Name: ds.Name, DaemonVersion: ds.Version}
		switch {
		case !have || ds.Version > cp.Version:
			cp = replicaDataset{Stamp: ds.Stamp, SyncedAt: now, Data: ds.Data}
			f.Datasets[ds.Name] = cp
			dirty[ds.Module] = true
			st.State = "in-sync"
		case ds.Version < cp.Version:
			st.State = "behind"
		case bytes.Equal(compact(ds.Data), compact(cp.Data)):
			st.State = "in-sync"
		default:
			st.State = "diverged"
		}
		st.CopyVersion, st.CopyModified, st.SyncedAt = cp.Version, cp.LastModified, cp.SyncedAt
		out.Datasets = append(out.Datasets, st)
	}
	for m := range dirty {
		if err := s.writeReplica(files[m]); err != nil {
			out.Error = "save the copy: " + err.Error()
		}
	}
	sort.Slice(out.Datasets, func(i, j int) bool { return out.Datasets[i].Name < out.Datasets[j].Name })
	return out
}

func compact(b []byte) []byte {
	var buf bytes.Buffer
	if json.Compact(&buf, b) != nil {
		return b
	}
	return buf.Bytes()
}

// Restore sends the master's copy of dataset back to the daemon, then
// reconciles it again.
func (s *Service) Restore(ctx context.Context, name, dataset string) (types.NodeSync, error) {
	s.syncMu.Lock()
	var module string
	for _, ds := range s.sync[name].Datasets {
		if ds.Name == dataset {
			module = ds.Module
		}
	}
	s.syncMu.Unlock()
	if module == "" {
		return types.NodeSync{}, ErrNoCopy
	}
	cp, ok := s.readReplica(name, module).Datasets[dataset]
	if !ok {
		return types.NodeSync{}, ErrNoCopy
	}
	body, _ := json.Marshal(modules.SyncRestore{Stamp: cp.Stamp, Data: cp.Data})
	rep, err := s.syncCall(ctx, name, http.MethodPut, "/api/sync/"+dataset, body)
	if err != nil {
		return types.NodeSync{}, err
	}
	if rep.Status != http.StatusNoContent {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(rep.Body, &e)
		return types.NodeSync{}, fmt.Errorf("%w: %s", ErrInvalid, e.Error)
	}
	return s.Reconcile(ctx, name), nil
}

// SyncStatus lists the last reconciliation of every daemon, by name.
func (s *Service) SyncStatus() types.SyncStatus {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	out := types.SyncStatus{Nodes: []types.NodeSync{}}
	for _, n := range s.sync {
		out.Nodes = append(out.Nodes, n)
	}
	sort.Slice(out.Nodes, func(i, j int) bool { return out.Nodes[i].Node < out.Nodes[j].Node })
	return out
}

// reconcileAll checks every online daemon (not the master's own process).
func (s *Service) reconcileAll(ctx context.Context) {
	for _, a := range s.List().Agents {
		if a.State == "online" {
			s.Reconcile(ctx, a.Name)
		}
	}
}
