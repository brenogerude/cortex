// internal/cluster/specs.go - what each machine is (OS, kernel, CPU, RAM,
// board, accelerators). A node probes it once and keeps it in its own
// specs.json; it reports it in Hello and the master keeps a copy per agent
// in agents.json, so the Nodes page never asks a machine again. Refresh
// specs probes one instance on demand (a kernel upgrade).
package cluster

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"

	"cortex/api/internal/types"
	"cortex/api/pkg/shared/rpc"
)

// SpecsPath is the route of a joined node's core that probes its specs
// again (POST -> 200 types.HostSpecs). Served only on its mutual-TLS engine.
const SpecsPath = "/api/node/specs"

// keepSpecsLocked stores the specs agent name reported, saving agents.json
// only when they changed. s.mu is held.
func (s *Service) keepSpecsLocked(name string, sp types.HostSpecs) {
	for i, a := range s.st.Agents {
		if a.Name != name {
			continue
		}
		if a.Specs != nil && *a.Specs == sp {
			return
		}
		s.st.Agents[i].Specs = &sp
		if err := s.saveLocked(); err != nil {
			log.Printf("cluster: save specs of %s: %v", name, err)
		}
		return
	}
}

// RefreshSpecs probes the specs of instance nodeName ("local": the master's
// own host) again; every daemon of it then reports them.
func (s *Service) RefreshSpecs(ctx context.Context, nodeName string) (types.AgentsData, error) {
	if isLocal(nodeName) {
		if s.d.RefreshSpecs == nil {
			return types.AgentsData{}, fmt.Errorf("%w: this master cannot read its specs", ErrInvalid)
		}
		if _, err := s.d.RefreshSpecs(ctx); err != nil {
			return types.AgentsData{}, fmt.Errorf("read this host's specs: %w", err)
		}
		s.rehello(ctx, "")
		s.changed()
		return s.List(), nil
	}
	s.mu.Lock()
	found := false
	for _, a := range s.st.Agents {
		found = found || (a.Name == nodeName && a.Joined)
	}
	s.mu.Unlock()
	if !found {
		return types.AgentsData{}, ErrNotFound
	}
	cl, err := s.coreClient(nodeName)
	if err != nil {
		return types.AgentsData{}, err
	}
	rep, err := cl.Call(ctx, &rpc.CallRequest{Method: http.MethodPost, Path: SpecsPath})
	if err != nil {
		return types.AgentsData{}, callErr("refresh specs of "+nodeName, err)
	}
	if err := replyErr(rep, http.StatusOK); err != nil {
		return types.AgentsData{}, fmt.Errorf("%w: refresh specs of %s: %s", ErrInvalid, nodeName, err)
	}
	var sp types.HostSpecs
	if err := json.Unmarshal(rep.Body, &sp); err != nil {
		return types.AgentsData{}, fmt.Errorf("refresh specs of %s: %w", nodeName, err)
	}
	s.mu.Lock()
	if l := s.live[nodeName]; l != nil {
		l.info.Specs = &sp
	}
	s.keepSpecsLocked(nodeName, sp)
	s.mu.Unlock()
	s.rehello(ctx, nodeName) // its module daemons read the new file
	s.changed()
	return s.List(), nil
}
