// internal/cluster/hostname.go - renaming the machine of any instance, a core
// feature (no module needed): the master renames its own host through
// Deps.Rename, and asks a joined node's core over the mutual-TLS channel it
// already has.
package cluster

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"

	"cortex/api/internal/hostname"
	"cortex/api/internal/types"
	"cortex/api/pkg/shared/rpc"
)

// HostnamePath is the route of a joined node's core that renames its
// machine (PUT types.HostnameRequest -> 204). Served only on its mutual-TLS
// engine.
const HostnamePath = "/api/node/hostname"

// RenameNode renames the machine of instance nodeName ("local": the master's
// own host) to name.
func (s *Service) RenameNode(ctx context.Context, nodeName, name string) (types.AgentsData, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if !hostname.NameRe.MatchString(name) {
		return types.AgentsData{}, fmt.Errorf("%w: %q is not a valid hostname: lowercase letters, digits and dashes, up to 63", ErrInvalid, name)
	}
	if isLocal(nodeName) {
		if s.d.Rename == nil {
			return types.AgentsData{}, fmt.Errorf("%w: this master cannot rename its host", ErrInvalid)
		}
		if err := s.d.Rename(ctx, name); err != nil {
			return types.AgentsData{}, fmt.Errorf("rename this host: %w", err)
		}
		log.Printf("cluster: this host is now %s", name)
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
	body, _ := json.Marshal(types.HostnameRequest{Hostname: name})
	rep, err := cl.Call(ctx, &rpc.CallRequest{Method: http.MethodPut, Path: HostnamePath, ContentType: "application/json", Body: body})
	if err != nil {
		return types.AgentsData{}, callErr("rename "+nodeName, err)
	}
	if err := replyErr(rep, http.StatusNoContent); err != nil {
		return types.AgentsData{}, fmt.Errorf("%w: rename %s: %s", ErrInvalid, nodeName, err)
	}
	log.Printf("cluster: node %s's machine is now %s", nodeName, name)
	s.rehello(ctx, nodeName)
	s.changed()
	return s.List(), nil
}

// rehello asks every daemon of instance nodeName ("": the master's own host)
// for its Hello again, so the new hostname shows at once.
func (s *Service) rehello(ctx context.Context, nodeName string) {
	s.mu.Lock()
	var names []string
	if nodeName == "" && s.live[rpc.LocalNode] != nil {
		s.live[rpc.LocalNode].info.Version = ""
		names = append(names, rpc.LocalNode)
	}
	for _, a := range s.st.Agents {
		if nodeOf(a) != nodeName {
			continue
		}
		if l := s.live[a.Name]; l != nil {
			l.info.Version = ""
			names = append(names, a.Name)
		}
	}
	s.mu.Unlock()
	for _, n := range names {
		s.pollOne(ctx, n)
	}
}
