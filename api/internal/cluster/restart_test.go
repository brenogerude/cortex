package cluster

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"cortex/api/internal/agentsrv"
	"cortex/api/internal/capability"
	"cortex/api/pkg/shared/node"
)

// TestQuickRestartAsksHelloAgain: an update restarts a daemon faster than a
// poll, so it never shows offline. The master must still learn its new build,
// or "Update available" stays forever.
func TestQuickRestartAsksHelloAgain(t *testing.T) {
	cases := []struct {
		given, when, then string
		restart           bool
		want              string
	}{
		{given: "a daemon on build old", when: "it restarts quicker than a poll on build new", then: "the master learns build new",
			restart: true, want: "new"},
		{given: "a daemon on build old", when: "it keeps running", then: "no Hello is asked again", want: "old"},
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
			var build atomic.Value
			build.Store("old")
			as := &agentsrv.Server{Name: "networkd", Self: node.Spec{Role: node.Agent, Capabilities: []node.Capability{node.Network}},
				Started: time.Now().Add(-time.Hour), Build: func() string { return build.Load().(string) }}
			serveLocal(t, LocalSocket(dir, "networkd"), as)
			if a := waitOnline(t, s, "networkd"); a.Build != "old" {
				t.Fatalf("first build %q", a.Build)
			}
			s.pollOne(context.Background(), "networkd") // a second poll, uptime known
			build.Store("new")
			if c.restart {
				as.Started = time.Now() // its uptime goes back: restarted
			}
			s.pollOne(context.Background(), "networkd")
			deadline := time.Now().Add(2 * time.Second)
			got := ""
			for time.Now().Before(deadline) {
				for _, a := range s.List().Agents {
					if a.Name == "networkd" {
						got = a.Build
					}
				}
				if got == c.want && c.want == "new" {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if got != c.want {
				t.Fatalf("build %q, want %q", got, c.want)
			}
		})
	}
}
