package capability

import (
	"reflect"
	"testing"

	"cortex/api/internal/types"
	"cortex/api/pkg/shared/node"
)

func TestInfo(t *testing.T) {
	cases := []struct {
		given, when, then string
		role, caps        string
		link              string
		want              []types.CapabilityBinding
	}{
		{"a master with every capability", "listed", "all local", "", "", "",
			[]types.CapabilityBinding{{Name: "containers", Location: Local, Available: true}, {Name: "network", Location: Local, Available: true}, {Name: "storage", Location: Local, Available: true}}},
		{"a master with storage only", "no agent linked", "network is remote and unavailable", "master", "storage", "",
			[]types.CapabilityBinding{{Name: "containers", Location: Remote, Nodes: []string{}}, {Name: "network", Location: Remote, Nodes: []string{}}, {Name: "storage", Location: Local, Available: true}}},
		{"a master with storage only", "an agent is linked", "network names it", "master", "storage", "gw",
			[]types.CapabilityBinding{{Name: "containers", Location: Remote, Nodes: []string{}}, {Name: "network", Location: Remote, Node: "gw", Nodes: []string{"gw"}, Available: true}, {Name: "storage", Location: Local, Available: true}}},
		{"an agent with network", "listed", "only its own capability", "agent", "network", "",
			[]types.CapabilityBinding{{Name: "network", Location: Local, Available: true}}},
		{"a node core with no capability", "its storage module is linked", "storage is remote and names the module", "agent", "", "",
			[]types.CapabilityBinding{{Name: "storage", Location: Remote, Node: "opi5-storage", Nodes: []string{"opi5-storage"}, Available: true}}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			spec := node.Spec{Role: node.Agent} // a joined node's core: no capability of its own
			if c.role != "agent" || c.caps != "" {
				var err error
				if spec, err = node.Parse(c.role, c.caps); err != nil {
					t.Fatal(err)
				}
			}
			r := New(spec, "nas")
			if c.link != "" {
				r.Link(node.Network, c.link, true)
				r.Link(node.Storage, c.link, true) // local: ignored
			}
			if c.role == "agent" && c.caps == "" {
				r.Link(node.Storage, "opi5-storage", true)
			}
			got := r.Info()
			if got.Role != string(spec.Role) || got.Hostname != "nas" || !reflect.DeepEqual(got.Capabilities, c.want) {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestOwner(t *testing.T) {
	cases := []struct {
		path string
		want node.Capability
	}{
		{"/api/gateway", ""},
		{"/api/gateway/lan", node.Network},
		{"/api/gateway/mdns", ""},
		{"/api/disks/abc", ""},
		{"/api/pools/x", node.Storage},
		{"/api/mounts", node.Storage},
		{"/api/backups/runs/1", node.Storage},
		{"/api/backupsx", ""},
		{"/api/telemetry", ""},
		{"/api/node", ""},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.path+": WHEN owned -> THEN "+string(c.want), func(t *testing.T) {
			if got := Owner(c.path); got != c.want {
				t.Fatalf("Owner(%q) = %q", c.path, got)
			}
		})
	}
}

func TestLinkAndUnlink(t *testing.T) {
	spec, _ := node.Parse("master", "storage")
	r := New(spec, "nas")
	r.Link(node.Network, "gw", false)
	if a, on := r.Remote(node.Network); a != "gw" || on {
		t.Fatalf("offline link = %q %v", a, on)
	}
	r.Link(node.Network, "gw", true)
	if a, on := r.Remote(node.Network); a != "gw" || !on {
		t.Fatalf("online link = %q %v", a, on)
	}
	r.Unlink("gw")
	if a, _ := r.Remote(node.Network); a != "" {
		t.Fatalf("after unlink = %q", a)
	}
}

func TestKindAndServes(t *testing.T) {
	cases := []struct {
		given, when, then string
		caps, baseline    []string
		path              string
		kind              Kind
		serves            bool
	}{
		{"a network agent with disks", "its disks are asked", "it serves them", []string{"network"}, []string{"disks"}, "/api/disks/x", Baseline, true},
		{"a simulated network agent", "disks are asked", "it does not", []string{"network"}, nil, "/api/disks", Baseline, false},
		{"a network agent", "pools are asked", "it does not", []string{"network"}, []string{"disks"}, "/api/pools", Advanced, false},
		{"a network agent", "the VPN is asked", "it serves it", []string{"network"}, nil, "/api/gateway/vpn", Advanced, true},
		{"a storage-only node", "the VPN is asked", "the router is not its", []string{"storage"}, []string{"disks", "net"}, "/api/gateway/vpn", Advanced, false},
		{"a storage-only node", "its network page is asked", "its own host network", []string{"storage"}, []string{"net"}, "/api/gateway", Baseline, true},
		{"a storage-only node", "its .local name is set", "its own host network", []string{"storage"}, []string{"net"}, "/api/gateway/mdns", Baseline, true},
		{"a storage-only node", "a port is configured", "its own host network", []string{"storage"}, []string{"net"}, "/api/gateway/iface", Baseline, true},
		{"a node without net baseline", "its network page is asked", "not served", nil, []string{"disks"}, "/api/gateway", Baseline, false},
		{"a storage-only node", "the LAN is set", "the router is not its", []string{"storage"}, []string{"net"}, "/api/gateway/lan", Advanced, false},
		{"any node", "its services are asked", "core: it serves them", nil, nil, "/api/services/x", Core, true},
		{"any node", "its accounts are asked", "core: it serves them", nil, nil, "/api/accounts/users/ana", Core, true},
		{"any node", "its updates are asked", "core: it serves them", nil, nil, "/api/updates/run", Core, true},
		{"any node", "its kernel flags are asked", "core: it serves them", nil, nil, "/api/kernel/flag", Core, true},
		{"any node", "its state is asked", "core: it serves it", nil, nil, "/api/state", Core, true},
		{"a joined storage-only core", "the master orders an update", "internal: it serves it", []string{"storage"}, []string{"disks"}, "/api/node/update", Internal, true},
		{"a joined core with no module", "the master renames it", "internal: it serves it", nil, nil, "/api/node/hostname", Internal, true},
		{"a joined core", "the master adds a module", "internal: it serves it", nil, nil, "/api/node/modules/opi5-network", Internal, true},
		{"any node", "a path merely starting with node", "not internal", nil, nil, "/api/nodes", MasterOnly, false},
		{"a joined core with no module", "the master restarts it", "internal: it serves it", nil, nil, "/api/power", Internal, true},
		{"a node with disks", "all bays are powered", "its disks baseline serves it", nil, []string{"disks"}, "/api/bays/power", Baseline, true},
		{"a containers agent", "a container is asked", "it serves it", []string{"containers"}, nil, "/api/containers/x/env/TZ", Advanced, true},
		{"a storage-only node", "containers are asked", "they are not its", []string{"storage"}, []string{"disks"}, "/api/containers", Advanced, false},
		{"an agent", "the agents list is asked", "master only", []string{"network", "storage"}, []string{"disks"}, "/api/agents", MasterOnly, false},
		{"an agent", "the event stream is asked", "master only", []string{"network"}, nil, "/api/events", MasterOnly, false},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			if k := KindOf(c.path); k != c.kind {
				t.Fatalf("KindOf(%q) = %d, want %d", c.path, k, c.kind)
			}
			if got := Serves(c.caps, c.baseline, c.path); got != c.serves {
				t.Fatalf("Serves = %v", got)
			}
		})
	}
}

func TestMultipleAgentsPerCapability(t *testing.T) {
	spec, _ := node.Parse("master", "storage")
	r := New(spec, "nas")
	r.Link(node.Network, "b", false)
	r.Link(node.Network, "a", false)
	if a, on := r.Remote(node.Network); a != "a" || on {
		t.Fatalf("all offline: default = %q %v, want the first by name", a, on)
	}
	r.Link(node.Network, "b", true)
	if a, on := r.Remote(node.Network); a != "b" || !on {
		t.Fatalf("b online: default = %q %v", a, on)
	}
	if got := r.Info().Capabilities[1].Nodes; !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("nodes = %v", got)
	}
	r.Unlink("b")
	if a, on := r.Remote(node.Network); a != "a" || on {
		t.Fatalf("after unlink b: %q %v", a, on)
	}
}
