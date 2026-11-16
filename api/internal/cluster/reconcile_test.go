package cluster

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/agentsrv"
	"cortex/api/internal/capability"
	"cortex/api/internal/modules"
	"cortex/api/internal/types"
	"cortex/api/pkg/shared/node"
)

// memSync is a daemon dataset held in memory.
type memSync struct {
	mu    sync.Mutex
	stamp modules.Stamp
	data  string
}

func (m *memSync) Export() (modules.Stamp, json.RawMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stamp, json.RawMessage(m.data), nil
}

func (m *memSync) Import(_ context.Context, from modules.Stamp, data json.RawMessage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data = string(data)
	if m.stamp.Version < from.Version {
		m.stamp.Version = from.Version
	}
	m.stamp.Version++
	return nil
}

func (m *memSync) set(v int64, data string) {
	m.mu.Lock()
	m.stamp, m.data = modules.Stamp{Version: v}, data
	m.mu.Unlock()
}

// serveSync runs a network daemon in this process whose API is only the
// reconciliation routes, with the bundle the master issued.
func serveSync(t *testing.T, s *Service, name string, port int, set *modules.SyncSet) {
	t.Helper()
	serveNode(t, s, name, port, set, node.Network, nil)
}

// serveNode is serveSync for a node exporting module c (none when "") and
// reporting its dataset versions on Status when datasets is set.
func serveNode(t *testing.T, s *Service, name string, port int, set *modules.SyncSet, c node.Capability, datasets func() map[string]int64) {
	t.Helper()
	serveNodeWith(t, s, name, port, set, c, datasets, nil)
}

// serveNodeWith is serveNode for a node that also reports its machine's
// specs (nil: an older node that reports none).
func serveNodeWith(t *testing.T, s *Service, name string, port int, set *modules.SyncSet, c node.Capability, datasets func() map[string]int64, specs func() types.HostSpecs) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	h := gin.New()
	h.GET("/api/sync", func(c *gin.Context) { d, _ := set.Export(); c.JSON(200, d) })
	h.PUT("/api/sync/:dataset", func(c *gin.Context) {
		var in modules.SyncRestore
		_ = c.ShouldBindJSON(&in)
		if err := set.Import(c.Request.Context(), c.Param("dataset"), in); err != nil {
			c.JSON(409, gin.H{"error": err.Error()})
			return
		}
		c.Status(http.StatusNoContent)
	})
	self := node.Spec{Role: node.Agent}
	if c != "" {
		self.Capabilities = []node.Capability{c}
	}
	serveLocal(t, LocalSocket(s.d.Root, name), &agentsrv.Server{Name: name, Self: self,
		Handler: h, Started: time.Now(), Datasets: datasets, Specs: specs})
}

func TestReconcile(t *testing.T) {
	reg := capability.New(node.Spec{Role: node.Master}, "nas")
	tmp := tmpDir(t)
	s, err := New(Deps{Dir: tmp, Root: tmp, Caps: reg, Provision: &inProcess{t: t}, Poll: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	port := freePort(t)
	if err := s.EnsureDaemon("networkd", "cortex-networkd", node.Network, port); err != nil {
		t.Fatal(err)
	}
	gw := &memSync{}
	set := modules.NewSyncSet()
	set.Add(modules.Network, "gateway", gw)
	serveSync(t, s, "networkd", port, set)
	waitOnline(t, s, "networkd")
	ctx := context.Background()
	state := func() (string, int64, int64) {
		ns := s.Reconcile(ctx, "networkd")
		if ns.Error != "" || len(ns.Datasets) != 1 {
			t.Fatalf("reconcile: %+v", ns)
		}
		d := ns.Datasets[0]
		return d.State, d.DaemonVersion, d.CopyVersion
	}

	cases := []struct {
		given, when, then string
		step              func()
		state             string
		daemon, copyV     int64
	}{
		{"a daemon at v3 and no copy", "reconciled", "the copy takes v3", func() { gw.set(3, `{"lan":"a"}`) }, "in-sync", 3, 3},
		{"the daemon moved on to v5", "reconciled", "the copy follows", func() { gw.set(5, `{"lan":"b"}`) }, "in-sync", 5, 5},
		{"the daemon lost its state (v0)", "reconciled", "behind: the copy is kept, nothing pushed", func() { gw.set(0, `{}`) }, "behind", 0, 5},
		{"the daemon at v5 with other content", "reconciled", "diverged: nothing overwritten", func() { gw.set(5, `{"lan":"x"}`) }, "diverged", 5, 5},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			c.step()
			st, dv, cv := state()
			if st != c.state || dv != c.daemon || cv != c.copyV {
				t.Fatalf("state %s daemon v%d copy v%d", st, dv, cv)
			}
		})
	}

	t.Run("GIVEN a daemon behind its copy: WHEN restored -> THEN it holds the copy above its version, in sync", func(t *testing.T) {
		gw.set(0, `{}`)
		state()
		ns, err := s.Restore(ctx, "networkd", "gateway")
		if err != nil {
			t.Fatal(err)
		}
		_, data, _ := gw.Export()
		if string(data) != `{"lan":"b"}` || ns.Datasets[0].State != "in-sync" || ns.Datasets[0].DaemonVersion != 6 || ns.Datasets[0].CopyVersion != 6 {
			t.Fatalf("after restore: %s %+v", data, ns.Datasets[0])
		}
		if _, err := s.Restore(ctx, "networkd", "nope"); err != ErrNoCopy {
			t.Fatalf("unknown dataset: %v", err)
		}
	})

	t.Run("GIVEN a browser naming the daemon: WHEN it asks /api/sync -> THEN it is not forwarded", func(t *testing.T) {
		if s.Targets("networkd", "/api/sync") || s.Targets("networkd", "/api/sync/gateway") || !s.Targets("networkd", "/api/gateway/lan") {
			t.Fatal("the sync routes must stay between the master and its daemons")
		}
	})
}

// copyVersion is the master's last reconciled copy of a node's dataset.
func copyVersion(s *Service, node, dataset string) int64 {
	for _, n := range s.SyncStatus().Nodes {
		if n.Node != node {
			continue
		}
		for _, d := range n.Datasets {
			if d.Name == dataset {
				return d.CopyVersion
			}
		}
	}
	return -1
}

func TestNodePushesItsChanges(t *testing.T) {
	cases := []struct {
		given, when, then string
		report            bool  // the node reports its dataset versions on Status
		want              int64 // the master's copy after one more poll
	}{
		{"a node reporting its versions", "it changes a dataset (v3 -> v4) and is polled", "the master pulls v4 at once", true, 4},
		{"a node that reports nothing", "it changes a dataset and is polled", "the copy waits for the minute pass (v3)", false, 3},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			reg := capability.New(node.Spec{Role: node.Master}, "nas")
			tmp := tmpDir(t)
			s, err := New(Deps{Dir: tmp, Root: tmp, Caps: reg, Provision: &inProcess{t: t}, Poll: time.Hour})
			if err != nil {
				t.Fatal(err)
			}
			port := freePort(t)
			if err := s.EnsureDaemon("networkd", "cortex-networkd", node.Network, port); err != nil {
				t.Fatal(err)
			}
			gw := &memSync{}
			gw.set(3, `{"lan":"a"}`)
			set := modules.NewSyncSet()
			set.Add(modules.Network, "gateway", gw)
			var versions func() map[string]int64
			if c.report {
				versions = set.Versions
			}
			serveNode(t, s, "networkd", port, set, node.Network, versions)
			waitOnline(t, s, "networkd")
			// Coming online starts a reconcile of its own: let it land
			// before the node changes anything.
			for i := 0; i < 100 && copyVersion(s, "networkd", "gateway") != 3; i++ {
				time.Sleep(10 * time.Millisecond)
			}
			time.Sleep(100 * time.Millisecond)
			if got := copyVersion(s, "networkd", "gateway"); got != 3 {
				t.Fatalf("first copy v%d, want v3", got)
			}
			gw.set(4, `{"lan":"b"}`) // edited on the node
			s.pollOne(context.Background(), "networkd")
			deadline := time.Now().Add(2 * time.Second)
			for copyVersion(s, "networkd", "gateway") != c.want && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
			time.Sleep(100 * time.Millisecond) // a wrong pull would land by now
			if got := copyVersion(s, "networkd", "gateway"); got != c.want {
				t.Fatalf("copy v%d, want v%d", got, c.want)
			}
		})
	}
}

func TestDiscoverModulesFromHello(t *testing.T) {
	cases := []struct {
		given, when, then string
		reports           node.Capability
		want              string
	}{
		{"a node recorded as network", "its Hello says storage", "the record follows the node", node.Storage, "storage"},
		{"a node recorded as network", "its Hello says network", "unchanged", node.Network, "network"},
		{"a node recorded as network", "its Hello exports no module (core only)", "no module left", "", ""},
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
			serveNode(t, s, "networkd", port, modules.NewSyncSet(), c.reports, nil)
			waitOnline(t, s, "networkd")
			got := ""
			for _, a := range s.List().Agents {
				if a.Name == "networkd" {
					got = strings.Join(a.Capabilities, ",")
				}
			}
			if got != c.want {
				t.Fatalf("live modules = %q, want %q", got, c.want)
			}
			again, err := New(Deps{Dir: dir, Root: dir, Caps: capability.New(node.Spec{Role: node.Master}, "nas"), Provision: &inProcess{t: t}, Poll: time.Hour})
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range again.List().Agents {
				if a.Name == "networkd" && strings.Join(a.Capabilities, ",") != c.want {
					t.Fatalf("saved modules = %v, want %q", a.Capabilities, c.want)
				}
			}
		})
	}
}

func TestNodeSpecsFromHello(t *testing.T) {
	rk := types.HostSpecs{OS: "Ubuntu 24.04 LTS", Kernel: "6.1.0", Arch: "aarch64", Board: "Orange Pi 5",
		CPU: "Rockchip RK3588S (4x Cortex-A76 + 4x Cortex-A55)", Cores: 8, MemBytes: 8 << 30, GPU: "Arm Mali (mali)", NPU: "Rockchip NPU (rknpu)"}
	cases := []struct {
		given, when, then string
		specs             func() types.HostSpecs
		want              *types.HostSpecs
	}{
		{"a node that reports its specs", "it answers Hello", "the master's summary carries them", func() types.HostSpecs { return rk }, &rk},
		{"an older node that reports none", "it answers Hello", "no specs, nothing invented", nil, nil},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			tmp := tmpDir(t)
			s, err := New(Deps{Dir: tmp, Root: tmp, Caps: capability.New(node.Spec{Role: node.Master}, "nas"), Provision: &inProcess{t: t}, Poll: time.Hour})
			if err != nil {
				t.Fatal(err)
			}
			port := freePort(t)
			if err := s.EnsureDaemon("storaged", "cortex-storaged", node.Storage, port); err != nil {
				t.Fatal(err)
			}
			serveNodeWith(t, s, "storaged", port, modules.NewSyncSet(), node.Storage, nil, c.specs)
			waitOnline(t, s, "storaged")
			for _, n := range s.Nodes().Nodes {
				if n.Name != "storaged" {
					continue
				}
				if (n.Specs == nil) != (c.want == nil) || (n.Specs != nil && *n.Specs != *c.want) {
					t.Fatalf("specs = %+v, want %+v", n.Specs, c.want)
				}
				return
			}
			t.Fatal("storaged missing from Nodes()")
		})
	}
}
