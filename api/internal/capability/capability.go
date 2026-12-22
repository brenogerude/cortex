// internal/capability/capability.go - where each part of the API runs.
//
// Every node is a standalone Cortex: it serves the core pages (health,
// services, scheduler, packages) and the baseline of its own host (its disks:
// SMART, spindown, kernel storage events). The advanced capabilities are
// domain-specific: network (home router: NAT, firewall, DHCP/DNS, VPN),
// storage (btrfs pools, bays, snapshots, shares, backups) and containers
// (what runs in Docker). Each runs in its own daemon binary
// (cortex-networkd, cortex-storaged, cortex-containersd): the master serves none
// itself and reaches every daemon, on its own host or another, over gRPC with
// mutual TLS. Several daemons may serve one capability. A request can name
// its node (X-Cortex-Node); otherwise it goes to the default daemon.
package capability

import (
	"sort"
	"strings"
	"sync"

	"cortex/api/internal/types"
	"cortex/api/pkg/shared/node"
)

const (
	Local  = "local"
	Remote = "remote"
)

// Baseline names: a node's own disks, and its own host network (ports, DHCP
// leases, the .local announcement, the USB NIC).
const (
	BaselineDisks = "disks"
	BaselineNet   = "net"
)

// Kind is what part of a node serves an API path.
type Kind int

const (
	// MasterOnly paths describe or steer the cluster (agents, nodes, the
	// event stream, security): only the master answers them.
	MasterOnly Kind = iota
	// Core paths every node serves for its own host.
	Core
	// Baseline paths every node with real hardware serves for its own disks.
	Baseline
	// Advanced paths belong to one capability (Owner names it).
	Advanced
	// Internal paths are a daemon's, for the master only (reconciliation:
	// /api/sync carries secrets; a joined core's orders: /api/node updates,
	// renames, adds and removes modules). A daemon serves them over mutual
	// TLS; a browser request naming a node is never forwarded to them.
	Internal
)

// prefixes maps API path prefixes to the capability that serves them. A
// request under a remote capability's prefix is forwarded to its agent.
var prefixes = []struct {
	prefix string
	cap    node.Capability
}{
	{"/api/containers", node.Containers},
	{"/api/gateway", node.Network},
	{"/api/pools", node.Storage},
	{"/api/scrub", node.Storage},
	{"/api/snapshots", node.Storage},
	{"/api/mounts", node.Storage},
	{"/api/shares", node.Storage},
	{"/api/smb", node.Storage},
	{"/api/backups", node.Storage},
}

var baselinePrefixes = []struct {
	prefix, baseline string
	exact            bool
}{
	{"/api/disks", BaselineDisks, false},
	{"/api/bays", BaselineDisks, false},
	{"/api/kernel-events", BaselineDisks, false},
	{"/api/usb-bridges", BaselineDisks, false},
	// The gateway's host part: the rest of /api/gateway is the router.
	{"/api/gateway", BaselineNet, true},
	{"/api/gateway/iface", BaselineNet, false},
	{"/api/gateway/dhcp", BaselineNet, false},
	{"/api/gateway/mdns", BaselineNet, false},
	{"/api/gateway/usb-switch", BaselineNet, false},
	{"/api/gateway/confirm", BaselineNet, false},
	{"/api/gateway/revert", BaselineNet, false},
}

// baselineOf names the baseline serving path ("" if none).
func baselineOf(path string) string {
	for _, p := range baselinePrefixes {
		if path == p.prefix || !p.exact && under(path, p.prefix) {
			return p.baseline
		}
	}
	return ""
}

var corePrefixes = []string{"/api/state", "/api/refresh",
	"/api/services", "/api/scheduler", "/api/accounts", "/api/deps", "/api/updates", "/api/kernel", "/api/processes", "/api/health"}

func under(path, prefix string) bool { return path == prefix || strings.HasPrefix(path, prefix+"/") }

// Owner is the capability serving an API path ("" for core, baseline and
// master paths).
func Owner(path string) node.Capability {
	if baselineOf(path) != "" {
		return ""
	}
	for _, p := range prefixes {
		if under(path, p.prefix) {
			return p.cap
		}
	}
	return ""
}

// KindOf classifies an API path.
func KindOf(path string) Kind {
	if under(path, "/api/sync") || under(path, "/api/node") || under(path, "/api/power") {
		return Internal
	}
	if baselineOf(path) != "" {
		return Baseline
	}
	if Owner(path) != "" {
		return Advanced
	}
	for _, p := range corePrefixes {
		if under(path, p) {
			return Core
		}
	}
	return MasterOnly
}

// Serves reports whether a node with these capabilities and baseline answers
// path itself.
func Serves(caps []string, baseline []string, path string) bool {
	switch KindOf(path) {
	case Core, Internal:
		return true
	case Baseline:
		return contains(baseline, baselineOf(path))
	case Advanced:
		return contains(caps, string(Owner(path)))
	}
	return false
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// Registry binds every capability to a location.
type Registry struct {
	self     node.Spec // what runs in this process
	baseline []string
	hostname string
	// liveHostname, when set, is read by Info instead of hostname.
	liveHostname func() (string, error)
	mu           sync.RWMutex
	remote       map[node.Capability]map[string]bool // capability -> agent -> online
}

// New binds the node's own capabilities locally. A master marks the others
// remote; an agent only knows its own.
func New(self node.Spec, hostname string) *Registry {
	return &Registry{self: self, hostname: hostname, remote: map[node.Capability]map[string]bool{}}
}

// WithLiveHostname makes Info read the hostname at each call (f, usually
// os.Hostname), so a rename shows without a restart; the startup name stays
// the fallback.
func (r *Registry) WithLiveHostname(f func() (string, error)) *Registry {
	r.liveHostname = f
	return r
}

// WithBaseline records the host basics this node manages ("disks").
func (r *Registry) WithBaseline(b ...string) *Registry {
	r.baseline = append([]string(nil), b...)
	return r
}

// Self is what runs in this process.
func (r *Registry) Self() node.Spec { return r.self }

// Baseline lists the host basics this node manages.
func (r *Registry) Baseline() []string { return append([]string(nil), r.baseline...) }

// Local reports whether c runs in this process.
func (r *Registry) Local(c node.Capability) bool { return r.self.Has(c) }

// Link records an agent serving c and whether it answers. A capability this
// node runs locally is never handed to an agent.
func (r *Registry) Link(c node.Capability, agent string, online bool) {
	if r.self.Has(c) {
		return
	}
	r.mu.Lock()
	if r.remote[c] == nil {
		r.remote[c] = map[string]bool{}
	}
	r.remote[c][agent] = online
	r.mu.Unlock()
}

// Unlink forgets every capability bound to agent.
func (r *Registry) Unlink(agent string) {
	r.mu.Lock()
	for c, m := range r.remote {
		delete(m, agent)
		if len(m) == 0 {
			delete(r.remote, c)
		}
	}
	r.mu.Unlock()
}

// Remote is the default agent for a capability this node does not run: the
// first online one by name, else the first linked one (offline). "" when
// none is linked or c is local.
func (r *Registry) Remote(c node.Capability) (agent string, online bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := sortedKeys(r.remote[c])
	for _, n := range names {
		if r.remote[c][n] {
			return n, true
		}
	}
	if len(names) > 0 {
		return names[0], false
	}
	return "", false
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Info lists this node and its capability bindings, in node.All order.
func (r *Registry) Info() types.NodeInfo {
	r.mu.RLock()
	hostname := r.hostname
	if r.liveHostname != nil {
		if h, err := r.liveHostname(); err == nil && h != "" {
			hostname = h
		}
	}
	out := types.NodeInfo{Role: string(r.self.Role), Hostname: hostname, Capabilities: []types.CapabilityBinding{},
		Baseline: append([]string{}, r.baseline...)}
	for _, c := range node.All {
		b := types.CapabilityBinding{Name: string(c)}
		switch {
		case r.self.Has(c):
			b.Location, b.Available = Local, true
		case r.self.Role == node.Master || len(r.remote[c]) > 0:
			// The master lists every capability (served elsewhere or not at
			// all); a node's core only the modules installed beside it,
			// which it relays to.
			b.Location = Remote
			b.Nodes = sortedKeys(r.remote[c])
		default:
			continue
		}
		out.Capabilities = append(out.Capabilities, b)
	}
	r.mu.RUnlock()
	for i, b := range out.Capabilities {
		if b.Location == Remote {
			out.Capabilities[i].Node, out.Capabilities[i].Available = r.Remote(node.Capability(b.Name))
		}
	}
	return out
}
