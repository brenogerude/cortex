// internal/cluster/power.go - restarting or shutting down the machine of any
// instance, a core feature (no module needed): the master switches its own
// host through Deps.Power, and asks a joined node's core over the
// mutual-TLS channel it already has (the node core's POST /api/power).
package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"

	"cortex/api/internal/power"
	"cortex/api/internal/types"
	"cortex/api/pkg/shared/rpc"
)

// PowerPath is the route of a core that restarts or shuts down its machine
// (POST types.PowerRequest -> 202).
const PowerPath = "/api/power"

// PowerNode restarts ("reboot") or shuts down ("poweroff") the machine of
// instance nodeName ("local": the master's own host). It returns once the
// instance has accepted; the machine goes down a moment later.
func (s *Service) PowerNode(ctx context.Context, nodeName, action string) error {
	a, err := power.Parse(action)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrInvalid, err)
	}
	if isLocal(nodeName) {
		if s.d.Power == nil {
			return fmt.Errorf("%w: this master cannot %s its host", ErrInvalid, a)
		}
		run, err := s.d.Power(ctx, string(a))
		if errors.Is(err, power.ErrInvalid) {
			return fmt.Errorf("%w: %s", ErrInvalid, err)
		}
		if err != nil {
			return err
		}
		log.Printf("cluster: this host: %s", a)
		go run()
		return nil
	}
	s.mu.Lock()
	found := false
	for _, a := range s.st.Agents {
		found = found || (a.Name == nodeName && a.Joined)
	}
	s.mu.Unlock()
	if !found {
		return ErrNotFound
	}
	cl, err := s.coreClient(nodeName)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(types.PowerRequest{Action: string(a)})
	rep, err := cl.Call(ctx, &rpc.CallRequest{Method: http.MethodPost, Path: PowerPath, ContentType: "application/json", Body: body})
	if err != nil {
		return callErr(string(a)+" "+nodeName, err)
	}
	if err := replyErr(rep, http.StatusAccepted); err != nil {
		return fmt.Errorf("%w: %s %s: %s", ErrInvalid, a, nodeName, err)
	}
	log.Printf("cluster: node %s: %s", nodeName, a)
	return nil
}
