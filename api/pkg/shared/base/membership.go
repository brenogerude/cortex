package base

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"cortex/api/internal/agentsrv"
	"cortex/api/internal/capability"
	"cortex/api/internal/cluster"
	"cortex/api/internal/types"
	"cortex/api/pkg/shared/rpc"
)

// probeTimeout bounds one module's Status call: the page polls, a stopped
// module must not hold it.
const probeTimeout = 1500 * time.Millisecond

// membership is what a node's own web UI shows on its Nodes page: this
// instance (it serves the page, so it is online), the modules installed
// beside it, and its master, read only.
func membership(as *agentsrv.Server, name string, caps *capability.Registry, now time.Time, modules []types.NodeSummary) types.Membership {
	hostname, _ := os.Hostname()
	sp := hostSpecs()
	self := types.NodeSummary{Name: name, Hostname: hostname, Role: "agent", Self: true, Host: "local", State: "online",
		Capabilities: []string{}, Baseline: caps.Baseline(), Net: []types.NetIface{}, Specs: &sp,
		UptimeSec: int64(now.Sub(as.Started) / time.Second), HostUptimeSec: agentsrv.HostUptime()}
	for _, c := range as.Self.Capabilities {
		self.Capabilities = append(self.Capabilities, string(c))
	}
	if self.Baseline == nil {
		self.Baseline = []string{}
	}
	if modules == nil {
		modules = []types.NodeSummary{}
	}
	return types.Membership{Self: self, Modules: modules, Master: as.MasterSummary(now)}
}

// statusFn asks one module of this node for its status, through its core.
type statusFn func(ctx context.Context, part string) (*rpc.StatusReply, error)

// localModules lists the modules of core daemon d: none for any other daemon.
func localModules(d daemonFlags, rl *relay) []types.NodeSummary {
	if rl == nil {
		return nil
	}
	hostname, _ := os.Hostname()
	return installedModules(filepath.Dir(d.root), d.name, hostname, rl.status, time.Now())
}

// moduleNames are the modules installed beside core name, by name only.
func moduleNames(dir, name string) []string {
	var out []string
	for _, mod := range cluster.Modules {
		if _, err := os.Stat(filepath.Join(dir, name+"-"+mod, "setup.toml")); err == nil {
			out = append(out, mod)
		}
	}
	return out
}

// installedModules are the modules installed beside core name: a
// <name>-<module> directory with its setup.toml next to the core's, as the
// join wrote them. Each is online when it answers its core, offline (with
// the reason) when it does not. Its address is "local": the core reaches it
// on its unix socket.
func installedModules(dir, name, hostname string, status statusFn, now time.Time) []types.NodeSummary {
	out := []types.NodeSummary{}
	for _, mod := range moduleNames(dir, name) {
		part := name + "-" + mod
		m := types.NodeSummary{Name: part, Node: name, Hostname: hostname, Role: "agent", Host: "local", State: "offline",
			Address: "local", Capabilities: []string{mod}, Baseline: []string{}, Net: []types.NetIface{}}
		ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
		t0 := time.Now()
		st, err := status(ctx, part)
		rtt := time.Since(t0)
		cancel()
		if err != nil {
			m.Error = err.Error()
		} else {
			m.State, m.UptimeSec, m.HostUptimeSec = "online", st.UptimeSec, st.HostUptimeSec
			m.LatencyMs = int(rtt / time.Millisecond)
			m.LastSeen = now.UTC().Format(time.RFC3339)
		}
		out = append(out, m)
	}
	return out
}

// status asks one module of this node for its status on its unix socket.
func (r *relay) status(ctx context.Context, part string) (*rpc.StatusReply, error) {
	cl, err := r.client(part)
	if err != nil {
		return nil, err
	}
	st, err := cl.Status(ctx)
	if err != nil {
		cl.Retry()
	}
	return st, err
}
