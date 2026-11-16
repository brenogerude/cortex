package agentsrv

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc/peer"

	"cortex/api/internal/types"
	"cortex/api/pkg/shared/rpc"
)

func TestMasterSummary(t *testing.T) {
	specs, _ := json.Marshal(types.HostSpecs{Board: "Lenovo ThinkCentre M720s", Arch: "x86_64"})
	from := peer.NewContext(context.Background(), &peer.Peer{Addr: &net.TCPAddr{IP: net.ParseIP("10.42.0.1"), Port: 51000}})
	t0 := time.Date(2026, 12, 5, 22, 0, 0, 0, time.UTC)
	cases := []struct {
		given, when, then string
		hello             *rpc.HelloRequest
		reopen            bool          // a new Server on the same file (the node restarted)
		silent            time.Duration // since the master's last call
		wantHostname      string
		wantState         string
		wantUptime        int64
	}{
		{given: "a master that said who it is", when: "read 10s later while it polls", then: "online, its uptime counted on",
			hello:  &rpc.HelloRequest{Master: rpc.MasterName, Hostname: "thinkcentre", Specs: specs, HostUptimeSec: 100},
			silent: 0, wantHostname: "thinkcentre", wantState: "online", wantUptime: 110},
		{given: "a master that said who it is", when: "it stays silent past the limit", then: "offline, no uptime",
			hello:  &rpc.HelloRequest{Master: rpc.MasterName, Hostname: "thinkcentre", HostUptimeSec: 100},
			silent: MasterSilentAfter + time.Second, wantHostname: "thinkcentre", wantState: "offline"},
		{given: "a master that said who it is", when: "the node restarts and no master called yet", then: "still named, offline",
			hello:  &rpc.HelloRequest{Master: rpc.MasterName, Hostname: "thinkcentre", HostUptimeSec: 100},
			reopen: true, wantHostname: "thinkcentre", wantState: "offline"},
		{given: "an older master that says nothing of itself", when: "read", then: "no master card",
			hello: &rpc.HelloRequest{Master: rpc.MasterName}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "master.json")
			s := &Server{MasterFile: file, Started: t0}
			s.noteMaster(from, c.hello, t0)
			if fi, err := os.Stat(file); c.hello.Hostname != "" && (err != nil || fi.Mode().Perm() != 0o600) {
				t.Fatalf("master file mode = %v (%v), want 0600", fi, err)
			}
			s.lastMaster.Store(t0.Add(10*time.Second - c.silent).UnixNano())
			now := t0.Add(10 * time.Second)
			if c.reopen {
				s = &Server{MasterFile: file, Started: now}
			}
			m := s.MasterSummary(now)
			if c.wantHostname == "" {
				if m != nil {
					t.Fatalf("got %+v, want none", m)
				}
				return
			}
			if m == nil || m.Hostname != c.wantHostname || m.State != c.wantState || m.HostUptimeSec != c.wantUptime || m.Address != "10.42.0.1" || m.Role != "master" {
				t.Fatalf("got %+v", m)
			}
		})
	}
}
