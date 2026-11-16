package cluster

import "testing"

func TestRelayVia(t *testing.T) {
	cases := []struct {
		given, then string
		a           Agent
		addr, core  string
		ok          bool
	}{
		{given: "a joined node's storage module", then: "it is reached through the node's core port",
			a: Agent{Name: "opi5-storage", Node: "opi5", Joined: true, Host: "10.42.0.2", Port: 9445}, addr: "10.42.0.2:9443", core: "opi5", ok: true},
		{given: "a joined node's network module", then: "it is reached through the node's core port",
			a: Agent{Name: "box-network", Node: "box", Joined: true, Host: "10.0.0.9", Port: 9544}, addr: "10.0.0.9:9543", core: "box", ok: true},
		{given: "a joined node's core", then: "it is dialed directly",
			a: Agent{Name: "opi5", Node: "opi5", Joined: true, Host: "10.42.0.2", Port: 9443}},
		{given: "this master's own module", then: "it is dialed on its socket, not relayed",
			a: Agent{Name: "networkd", Host: "local", Port: 9444}},
		{given: "an agent that did not join", then: "it is dialed directly",
			a: Agent{Name: "opi5-storage", Node: "opi5", Host: "10.42.0.2", Port: 9445}},
		{given: "a joined part of an unknown module", then: "it is dialed directly",
			a: Agent{Name: "opi5-gpu", Node: "opi5", Joined: true, Host: "10.42.0.2", Port: 9446}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN the master dials it -> THEN "+c.then, func(t *testing.T) {
			addr, core, ok := relayVia(c.a)
			if addr != c.addr || core != c.core || ok != c.ok {
				t.Fatalf("got %q %q %v, want %q %q %v", addr, core, ok, c.addr, c.core, c.ok)
			}
		})
	}
}
