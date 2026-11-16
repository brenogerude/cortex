package agentsrv

import (
	"context"
	"net/http"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"cortex/api/internal/types"
	"cortex/api/pkg/shared/node"
	"cortex/api/pkg/shared/rpc"
)

// TestCallGate checks which paths a daemon lets the master run: a joined
// core takes the master's orders (/api/node) whatever modules it serves.
func TestCallGate(t *testing.T) {
	cases := []struct {
		given, when, then string
		caps              []node.Capability
		method, path      string
		want              codes.Code
	}{
		{given: "a joined storage-only core", when: "the master orders an update", then: "the handler runs",
			caps: []node.Capability{node.Storage}, method: http.MethodPost, path: "/api/node/update", want: codes.OK},
		{given: "a joined core with no module", when: "the master renames it", then: "the handler runs",
			method: http.MethodPut, path: "/api/node/hostname", want: codes.OK},
		{given: "a storage-only core", when: "the router is asked", then: "refused",
			caps: []node.Capability{node.Storage}, method: http.MethodGet, path: "/api/gateway/vpn", want: codes.PermissionDenied},
		{given: "any daemon", when: "a master-only path is asked", then: "refused",
			method: http.MethodGet, path: "/api/agents", want: codes.PermissionDenied},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			ran := false
			s := &Server{Name: "opi5", Self: node.Spec{Capabilities: c.caps},
				Telemetry: func() types.ResourceSnapshot { return types.ResourceSnapshot{} },
				Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					ran = true
					w.WriteHeader(http.StatusNoContent)
				})}
			rep, err := s.Call(context.Background(), &rpc.CallRequest{Method: c.method, Path: c.path})
			if status.Code(err) != c.want || ran != (c.want == codes.OK) {
				t.Fatalf("code %v ran %v, want %v (%v)", status.Code(err), ran, c.want, err)
			}
			if c.want == codes.OK && rep.Status != http.StatusNoContent {
				t.Fatalf("status %d", rep.Status)
			}
		})
	}
}
