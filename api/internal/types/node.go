// internal/types/node.go
package types

// CapabilityBinding says where a capability runs. Location is "local" (this
// process is the daemon serving it) or "remote" (on the master: a daemon on
// its host or a node elsewhere). Node names the default one (the first online
// one); Nodes lists every daemon serving it.
type CapabilityBinding struct {
	Name     string   `json:"name"`
	Location string   `json:"location"`
	Node     string   `json:"node,omitempty"`
	Nodes    []string `json:"nodes,omitempty"`
	// Available is false for a remote capability with no daemon answering:
	// its pages fall back to the host baseline, or say the daemon is stopped.
	Available bool `json:"available"`
}

// NodeInfo is GET /api/node: this node's role and its capabilities.
type NodeInfo struct {
	Role         string              `json:"role"`
	Hostname     string              `json:"hostname"`
	Capabilities []CapabilityBinding `json:"capabilities"`
	// Baseline lists the host basics this node manages for itself ("disks").
	Baseline []string `json:"baseline"`
}

// NodeSummary is one node of the cluster: the master's own ("local") or an
// agent. Every node is a standalone Cortex for its own host.
type NodeSummary struct {
	Name     string `json:"name"`
	Hostname string `json:"hostname,omitempty"`
	Role     string `json:"role"` // master or agent
	Self     bool   `json:"self"` // the master's own process
	// Host groups the processes of one machine: "local" for the master and
	// the daemons installed beside it, else the agent's address host (a
	// simulated agent is a host of its own, "sim:<name>").
	Host string `json:"host"`
	// Daemon is the systemd unit of a daemon on the master's host.
	Daemon string `json:"daemon,omitempty"`
	// Node is the instance this process belongs to, the name the whole
	// machine is unlinked by (DELETE /api/nodes/:name): a joined machine's
	// node name, shared by its core and module daemons, or a linked agent's
	// own name. Empty for the master and the daemons installed beside it,
	// which are managed in Services > Cortex.
	Node string `json:"node,omitempty"`
	// Uninstall removes the whole joined instance (every daemon of Node and
	// its programs) from its machine.
	Uninstall    string   `json:"uninstall,omitempty"`
	Address      string   `json:"address,omitempty"`
	Capabilities []string `json:"capabilities"`
	Baseline     []string `json:"baseline"`
	Simulated    bool     `json:"simulated"`
	// State: online, offline or starting; LatencyMs is the last gRPC status
	// round trip (the pulse).
	State         string `json:"state"`
	LatencyMs     int    `json:"latencyMs"`
	LastSeen      string `json:"lastSeen,omitempty"`
	Error         string `json:"error,omitempty"`
	CPUPct        int    `json:"cpuPct"`
	MemUsedBytes  int64  `json:"memUsedBytes"`
	MemTotalBytes int64  `json:"memTotalBytes"`
	UptimeSec     int64  `json:"uptimeSec"`
	// HostUptimeSec is how long the machine has been up (/proc/uptime), as
	// opposed to UptimeSec, this process's. 0: not reported (older Cortex).
	HostUptimeSec int64 `json:"hostUptimeSec,omitempty"`
	// CPUTempC is the CPU (or SoC) temperature in degrees C at the last
	// sample. 0: not reported (no sensor, or an older Cortex).
	CPUTempC int `json:"cpuTempC,omitempty"`
	// Net is each interface's traffic rate at the last poll.
	Net []NetIface `json:"net"`
	// Specs is what the machine is (see HostSpecs); nil until reported.
	Specs *HostSpecs `json:"specs,omitempty"`
	// Build is the sha256 of the program this process runs ("": a Cortex
	// too old to report it, which cannot update itself: join it again once).
	Build string `json:"build,omitempty"`
	// UpdateAvailable: this master holds a different build of this process's
	// program for its CPU (POST /api/nodes/:name/update installs it).
	UpdateAvailable bool `json:"updateAvailable,omitempty"`
	// Removable: this service can be removed alone (DELETE
	// /api/nodes/:node/services/:name): a daemon of the master's host, or a
	// module of a joined instance whose core runs a build that knows how.
	Removable bool `json:"removable,omitempty"`
	// Addable, on an instance's core (or the master itself), lists the
	// modules POST /api/nodes/:node/services can add to it.
	Addable []string `json:"addable,omitempty"`
}

// Membership is GET /api/membership on a node's own web UI: this instance
// and the master it belongs to (nil before any master called), as the node
// knows them. The master's card there is read only.
type Membership struct {
	Self NodeSummary `json:"self"`
	// Modules are the modules installed beside this core, as it reaches them.
	Modules []NodeSummary `json:"modules"`
	Master  *NodeSummary  `json:"master,omitempty"`
}

// NodesData is GET /api/nodes, the master's node first.
type NodesData struct {
	Nodes []NodeSummary `json:"nodes"`
}
