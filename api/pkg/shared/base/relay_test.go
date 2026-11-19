package base

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/agentsrv"
	"cortex/api/internal/cluster"
	"cortex/api/pkg/shared/node"
	"cortex/api/pkg/shared/rpc"
)

// TestRelayDialsModuleSocket: a joined node's core reaches each module on
// the unix socket under the module's own directory, a sibling of the
// core's (no TCP port, no certificate).
func TestRelayDialsModuleSocket(t *testing.T) {
	cases := []struct {
		given, when, then string
		serve             string // the module serving its socket, "" none
		part              string
		want              string // the node its Status names, "" when refused
		wantErr           string
	}{
		{given: "the storage module serving its socket", when: "the core relays to it", then: "it answers",
			serve: "opi5-storage", part: "opi5-storage", want: "opi5-storage"},
		{given: "the network module serving its socket", when: "the core relays to it", then: "it answers",
			serve: "opi5-network", part: "opi5-network", want: "opi5-network"},
		{given: "no module serving", when: "the core relays to storage", then: "the call fails",
			part: "opi5-storage", wantErr: "connect"},
		{given: "another node's module", when: "the core relays to it", then: "it is refused",
			part: "box-storage", wantErr: "not a module of node opi5"},
		{given: "an unknown module", when: "the core relays to it", then: "it is refused",
			part: "opi5-gpu", wantErr: "not a module of node opi5"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			// macOS caps a socket path near 104 bytes: t.TempDir() is too long.
			dir, err := os.MkdirTemp("/tmp", "relay")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
			if c.serve != "" {
				ln, err := rpc.ListenLocal(cluster.LocalSocket(filepath.Join(dir, c.serve), c.serve))
				if err != nil {
					t.Fatal(err)
				}
				srv := rpc.NewLocalServer(&agentsrv.Server{Name: c.serve, Self: node.Spec{Role: node.Agent}, Started: time.Now()})
				go func() { _ = srv.Serve(ln) }()
				t.Cleanup(srv.Stop)
			}
			r := newRelay("opi5", filepath.Join(dir, "opi5"))
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			st, err := r.status(ctx, c.part)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("err %v, want %q", err, c.wantErr)
				}
				return
			}
			if err != nil || st.Node != c.want {
				t.Fatalf("status %+v, err %v; want node %s", st, err, c.want)
			}
		})
	}
}
