// internal/types/agents.go
package types

// AgentInfo is one linked agent node as the master sees it.
type AgentInfo struct {
	Name         string   `json:"name"`
	Host         string   `json:"host"`    // "local" (this machine) or the address of a joined machine
	Address      string   `json:"address"` // host:port the master dials
	Capabilities []string `json:"capabilities"`
	// Simulated runs the agent on a fake host (SYSTEM_MOCK): it never touches
	// the real network or disks. For trying the cluster safely.
	Simulated bool `json:"simulated"`
	// Daemon is the systemd unit of a daemon installed on the master's own
	// host (cortex-networkd, cortex-storaged, cortex-containersd): started, stopped and enabled
	// in Services > Cortex, never linked or unlinked here.
	Daemon   string `json:"daemon,omitempty"`
	LinkedAt string `json:"linkedAt"`
	// Uninstall, for a node that joined by itself, is the command that
	// removes its daemon from that machine (the master cannot log in there).
	Uninstall string `json:"uninstall,omitempty"`
	// State: online (answered the last poll), offline, or starting (linked,
	// not answered yet).
	State         string   `json:"state"`
	LatencyMs     int      `json:"latencyMs"`
	Baseline      []string `json:"baseline,omitempty"`
	LastSeen      string   `json:"lastSeen,omitempty"`
	Error         string   `json:"error,omitempty"`
	Version       string   `json:"version,omitempty"`
	Hostname      string   `json:"hostname,omitempty"`
	CPUPct        int      `json:"cpuPct"`
	MemUsedBytes  int64    `json:"memUsedBytes"`
	MemTotalBytes int64    `json:"memTotalBytes"`
	UptimeSec     int64    `json:"uptimeSec"`
	// HostUptimeSec is how long the machine has been up (/proc/uptime), as
	// opposed to UptimeSec, this process's. 0: not reported (older Cortex).
	HostUptimeSec int64 `json:"hostUptimeSec,omitempty"`
	// CPUTempC is the CPU (or SoC) temperature in degrees C at the last
	// sample. 0: not reported (no sensor, or an older Cortex).
	CPUTempC int `json:"cpuTempC,omitempty"`
	// Net is each interface's traffic rate at the last poll.
	Net []NetIface `json:"net,omitempty"`
	// Specs is what the agent's machine is, as it reported it (nil until it
	// answered Hello, or when it runs a Cortex too old to report them).
	Specs *HostSpecs `json:"specs,omitempty"`
	// Build is the sha256 of the program the agent runs, as it reported it
	// ("" from a Cortex too old to report it, which cannot update itself).
	Build string `json:"build,omitempty"`
}

// HostSpecs is what a machine is, read by that machine itself (lib/host):
// empty strings for what it does not have or could not tell.
type HostSpecs struct {
	OS     string `json:"os"`     // PRETTY_NAME of /etc/os-release
	Kernel string `json:"kernel"` // kernel release
	Arch   string `json:"arch"`   // uname -m
	Board  string `json:"board"`  // device-tree model, else the DMI product
	// Form is the machine's shape: "board" (a device-tree single-board
	// computer), else from the DMI chassis type "desktop", "laptop" or
	// "server"; "" when the host says nothing.
	Form     string `json:"form"`
	CPU      string `json:"cpu"` // model name, or the SoC and its core clusters
	Cores    int    `json:"cores"`
	MemBytes int64  `json:"memBytes"`
	// GPU, NPU and VPU name each accelerator with its kernel driver.
	GPU string `json:"gpu"`
	NPU string `json:"npu"`
	VPU string `json:"vpu"`
}

// NodeUpdate is what POST /api/nodes/:name/update started: the programs the
// node is told to install, and the units it restarts with them.
type NodeUpdate struct {
	Node     string        `json:"node"`
	Programs []NodeProgram `json:"programs"`
	Units    []string      `json:"units"`
}

// NodeUpdateRequest is what the master sends a joined node's core (over its
// mutual-TLS channel) to update the instance: download each program from
// Master with the one-time Token, check its sha256, install it, then restart
// Units. Pin, when set, is the base64 sha256 of the public key Master serves
// over https with its own certificate: the node trusts that key only, as a
// join does (the request itself arrives over the mutual-TLS channel).
type NodeUpdateRequest struct {
	Master   string        `json:"master"`
	Pin      string        `json:"pin,omitempty"`
	Token    string        `json:"token"`
	Arch     string        `json:"arch"`
	Programs []NodeProgram `json:"programs"`
	Units    []string      `json:"units"`
}

// ServiceAdd is POST /api/nodes/:name/services: the module to add to an
// instance (network, storage or containers).
type ServiceAdd struct {
	Module string `json:"module"`
}

// NodeCSRRequest asks a joined node's core for a key and certificate
// request for a new daemon of it (the key stays on the node).
type NodeCSRRequest struct {
	Name string `json:"name"`
}

// NodeCSRReply is the certificate request of NodeCSRRequest.
type NodeCSRReply struct {
	CSR string `json:"csr"`
}

// NodeModuleRequest installs a module daemon on a joined node: its program
// (downloaded from Master with the one-time Token, checked against SHA256)
// and its signed certificate for the key made by NodeCSRRequest. Pin is as in
// NodeUpdateRequest.
type NodeModuleRequest struct {
	Master string     `json:"master"`
	Pin    string     `json:"pin,omitempty"`
	Token  string     `json:"token"`
	Arch   string     `json:"arch"`
	SHA256 string     `json:"sha256"`
	CA     string     `json:"ca"`
	Daemon JoinDaemon `json:"daemon"`
}

// NodeProgram is one program of an update: cortex-core or a module's
// daemon, and the sha256 the download must have.
type NodeProgram struct {
	Unit   string `json:"unit"`
	SHA256 string `json:"sha256"`
}

// HostnameRequest is PUT /api/nodes/:name/hostname (and the master's call
// to a joined node's core): the instance's machine's new name.
type HostnameRequest struct {
	Hostname string `json:"hostname"`
}

// PowerRequest is POST /api/power (this instance's machine) and POST
// /api/nodes/:name/power (an instance's, from the master): "reboot" or
// "poweroff". Answered 202 before the machine goes down.
type PowerRequest struct {
	Action string `json:"action"`
}

// AgentsData is GET /api/agents.
type AgentsData struct {
	Agents []AgentInfo `json:"agents"`
}

// AgentLinkRequest is POST /api/agents.
type AgentLinkRequest struct {
	Name         string   `json:"name"`
	Host         string   `json:"host"` // "local": a simulated node here; other machines join (JoinRequest)
	Port         int      `json:"port"`
	Capabilities []string `json:"capabilities"`
	Simulated    bool     `json:"simulated"`
}

// JoinRequest is POST /api/agents/join: a machine to add as node Name. Its
// modules are not picked here: the node detects them when it joins. Its
// core listens on Port, the network daemon on Port+1, the storage
// daemon on Port+2.
type JoinRequest struct {
	Name string `json:"name"`
	Port int    `json:"port"`
}

// JoinTicket is the one-time command that joins a machine: run as root on
// it before ExpiresAt (the installer only; the daemons run as the cortex
// user). The token inside it works once.
type JoinTicket struct {
	Node      string   `json:"node"`
	Agents    []string `json:"agents"` // the node's core agent; its module daemons appear once it joins
	Command   string   `json:"command"`
	ExpiresAt string   `json:"expiresAt"`
	// Insecure: the master was reached over plain HTTP, so the command and
	// the programs it downloads can be tampered with on the network.
	Insecure bool `json:"insecure,omitempty"`
}

// JoinClaim is what a joining node sends: one certificate request per part
// it runs ("core" always, plus each module it detected), each for a key it
// made and keeps.
type JoinClaim struct {
	CSRs map[string]string `json:"csrs"` // capability -> PEM certificate request
}

// JoinBundle answers a claim: the CA the node trusts and each daemon to
// install with its signed certificate.
type JoinBundle struct {
	Node    string       `json:"node"`
	CA      string       `json:"ca"`
	Daemons []JoinDaemon `json:"daemons"`
}

// JoinDaemon is one daemon a joining node installs as cortex-agent-<Name>.
// Baseline: it also manages the host's baseline (disks, host network,
// telemetry history); exactly one daemon of a node does.
type JoinDaemon struct {
	Name       string `json:"name"`
	Capability string `json:"capability"`
	Unit       string `json:"unit"` // the program: cortex-core or a module's daemon
	Port       int    `json:"port"`
	Baseline   bool   `json:"baseline"`
	Cert       string `json:"cert"`
}
