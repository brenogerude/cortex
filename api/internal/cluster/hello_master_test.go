package cluster

import (
	"testing"
	"time"

	"cortex/api/internal/agentsrv"
	"cortex/api/internal/capability"
	"cortex/api/pkg/shared/node"
)

func TestHelloTellsWhoTheMasterIs(t *testing.T) {
	cases := []struct {
		given, when, then string
		wantHostname      string
	}{
		{given: "a master on machine nas", when: "it links a daemon", then: "the daemon knows its master is nas, online",
			wantHostname: "nas"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			reg := capability.New(node.Spec{Role: node.Master}, "nas")
			dir := tmpDir(t)
			s, err := New(Deps{Dir: dir, Root: dir, Caps: reg, Provision: &inProcess{t: t}, Poll: time.Hour})
			if err != nil {
				t.Fatal(err)
			}
			port := freePort(t)
			if err := s.EnsureDaemon("networkd", "cortex-networkd", node.Network, port); err != nil {
				t.Fatal(err)
			}
			as := &agentsrv.Server{Name: "networkd", Self: node.Spec{Role: node.Agent, Capabilities: []node.Capability{node.Network}},
				Started: time.Now()}
			serveLocal(t, LocalSocket(dir, "networkd"), as)
			waitOnline(t, s, "networkd")
			m := as.MasterSummary(time.Now())
			if m == nil || m.Hostname != c.wantHostname || m.Role != "master" || m.State != "online" || m.Address != "" {
				t.Fatalf("master as the daemon knows it: %+v", m)
			}
		})
	}
}
