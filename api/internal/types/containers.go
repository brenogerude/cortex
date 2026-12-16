// internal/types/containers.go
package types

// EngineState is whether Docker can be read on a machine.
type EngineState string

const (
	EngineRunning EngineState = "running"
	EngineStopped EngineState = "stopped" // installed, not running
	EngineMissing EngineState = "missing" // not installed
	EngineDenied  EngineState = "denied"  // Cortex may not open its socket
)

// ContainerEngine is the Docker of one machine. Error says why it cannot be
// read, beyond what State already says.
type ContainerEngine struct {
	State   EngineState `json:"state"`
	Version string      `json:"version,omitempty"`
	Error   string      `json:"error,omitempty"`
}

// ContainerPort is one published port. Address is the server address it is
// bound to: "" for every one, "127.0.0.1" for this server only.
type ContainerPort struct {
	Address   string `json:"address,omitempty"`
	Host      int    `json:"host"`
	Container int    `json:"container"`
	Proto     string `json:"proto"`
}

// ContainerMount is one mount. Source is a server path for a bind mount, the
// volume's name for a volume, and empty for memory (tmpfs).
type ContainerMount struct {
	Kind     string `json:"kind"` // bind, volume, tmpfs, ...
	Source   string `json:"source,omitempty"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"readOnly"`
}

// ContainerNetwork is one network a container is on, with its address there.
type ContainerNetwork struct {
	Name    string `json:"name"`
	Address string `json:"address,omitempty"`
}

// Container is one container as the lists show it. State is Docker's word
// (running, exited, paused, restarting, created, dead); Status its sentence
// ("Up 3 days"). Attention, when set, says what is wrong with it.
type Container struct {
	ID        string             `json:"id"`
	Name      string             `json:"name"`
	Image     string             `json:"image"`
	Stack     string             `json:"stack,omitempty"`
	Service   string             `json:"service,omitempty"`
	State     string             `json:"state"`
	Status    string             `json:"status"`
	Health    string             `json:"health,omitempty"` // healthy, unhealthy, starting
	ExitCode  int                `json:"exitCode"`
	Attention string             `json:"attention,omitempty"`
	Ports     []ContainerPort    `json:"ports"`
	Mounts    []ContainerMount   `json:"mounts"`
	Networks  []ContainerNetwork `json:"networks"`
	// HostNetwork: it uses the server's own network, with no port mapping.
	HostNetwork bool `json:"hostNetwork"`
	// NetworkOf names the container whose network it uses.
	NetworkOf string `json:"networkOf,omitempty"`
	// MovedTo is the machine it went to: it is kept, stopped, until the move
	// is confirmed.
	MovedTo string `json:"movedTo,omitempty"`
	// Protected: stopping, restarting or removing it needs its name typed.
	Protected bool `json:"protected"`
	// Update: its registry has a newer image under the same name.
	Update bool `json:"update,omitempty"`
}

// ContainerAction is the body of a lifecycle request. Confirm is the typed
// name, needed for what is protected.
type ContainerAction struct {
	Confirm string `json:"confirm,omitempty"`
}

// ContainerProtection turns a container's protection on or off.
type ContainerProtection struct {
	On bool `json:"on"`
}

// ContainerUse is what one running container uses now. CPU is in percent of
// one core (200 is two cores), as `docker stats` counts it; the rates are
// bytes per second.
type ContainerUse struct {
	CPU         float64 `json:"cpu"`
	Memory      int64   `json:"memory"`
	MemoryLimit int64   `json:"memoryLimit"` // the server's memory when it has none of its own
	Rx          int64   `json:"rx"`
	Tx          int64   `json:"tx"`
	Read        int64   `json:"read"`
	Write       int64   `json:"write"`
	PIDs        int     `json:"pids"`
}

// ContainerUsage is one reading of every running container, by id.
type ContainerUsage struct {
	Use map[string]ContainerUse `json:"use"`
}

// ContainerSize is the disk a container takes: what it wrote over its image
// (lost when it is replaced), and that with the image.
type ContainerSize struct {
	Written int64 `json:"written"`
	Total   int64 `json:"total"`
}

// ContainerLogLine is one line a container wrote. Err: on standard error.
type ContainerLogLine struct {
	ID   string `json:"id"`
	At   string `json:"at"`
	Err  bool   `json:"err,omitempty"`
	Text string `json:"text"`
}

// ContainerLogs is one frame of a live log. Dropped counts lines left out
// because they came faster than they could be sent.
type ContainerLogs struct {
	Lines   []ContainerLogLine `json:"lines"`
	Dropped int                `json:"dropped,omitempty"`
}

// ContainerEvent is one entry of the audit log: what was done through
// Cortex, to what, from which address. Error is set when it failed.
type ContainerEvent struct {
	At     string `json:"at"`
	Action string `json:"action"`
	Name   string `json:"name,omitempty"`  // the container, "" for a whole stack
	Stack  string `json:"stack,omitempty"` // its stack
	From   string `json:"from"`
	Error  string `json:"error,omitempty"`
}

// ContainerActivity is the newest entries about one container or stack.
type ContainerActivity struct {
	Events []ContainerEvent `json:"events"`
}

// ContainerStack is one Compose project. Portainer: Portainer deployed it.
// Managed: its files are here, and Cortex deploys it. Outside: they are, but
// what runs was deployed by another tool since. Job is its last deploy.
type ContainerStack struct {
	Name      string `json:"name"`
	Portainer bool   `json:"portainer"`
	Managed   bool   `json:"managed"`
	Outside   bool   `json:"outside,omitempty"`
	// Back lists the services whose image from before an update is kept.
	Back []string  `json:"back,omitempty"`
	Job  *StackJob `json:"job,omitempty"`
}

// ContainersData is the Containers page of one machine, sorted by name.
type ContainersData struct {
	Engine     ContainerEngine  `json:"engine"`
	Stacks     []ContainerStack `json:"stacks"`
	Containers []Container      `json:"containers"`
	// UpdatesAt is when the registries were asked last, UpdatesFailed what
	// they did not answer about.
	UpdatesAt     string   `json:"updatesAt,omitempty"`
	UpdatesFailed []string `json:"updatesFailed,omitempty"`
}

// ContainerEnv is one environment variable. A secret's value is left out:
// the page asks for it by name.
type ContainerEnv struct {
	Name   string `json:"name"`
	Value  string `json:"value,omitempty"`
	Secret bool   `json:"secret"`
}

// ContainerDetail is what one container's sheet adds to its list entry.
// Inspect is Docker's own record, with secret values taken out.
type ContainerDetail struct {
	ID         string         `json:"id"`
	Command    string         `json:"command"`
	User       string         `json:"user,omitempty"`
	Restart    string         `json:"restart"`
	Privileged bool           `json:"privileged"`
	StartedAt  string         `json:"startedAt,omitempty"`
	FinishedAt string         `json:"finishedAt,omitempty"`
	Env        []ContainerEnv `json:"env"`
	Inspect    string         `json:"inspect"`
}

// ContainerSecret is one secret value, read on request.
type ContainerSecret struct {
	Value string `json:"value"`
}

// TerminalMessage is a terminal's text message: its size from the page, or
// why it ended from the server. What is typed and printed goes as bytes.
type TerminalMessage struct {
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
	End  string `json:"end,omitempty"`
}

// StackFiles is what a stack is deployed from.
type StackFiles struct {
	Compose string `json:"compose"`
	Env     string `json:"env"`
}

// StackDraft is a stack about to be checked or deployed.
type StackDraft struct {
	Name    string `json:"name"`
	Compose string `json:"compose"`
	Env     string `json:"env"`
	// Pull asks the registry for a newer image of every tag first.
	Pull bool `json:"pull,omitempty"`
	// Confirm is the stack's name, typed when a protected container would be
	// replaced.
	Confirm string `json:"confirm,omitempty"`
	// Replaces is the id of a container in no stack that this one takes over
	// from. It is kept until the new one runs, and put back if it does not.
	Replaces string `json:"replaces,omitempty"`
	// Snapshots lists the subvolumes to snapshot first.
	Snapshots []string `json:"snapshots,omitempty"`
}

// StackSubvolume is a btrfs subvolume a stack writes to, through Folders.
type StackSubvolume struct {
	Path    string   `json:"path"`
	Pool    string   `json:"pool"`
	Folders []string `json:"folders"`
}

// StackUpdate asks for newer images of some services. Confirm is the
// stack's name, typed when one of them is protected.
type StackUpdate struct {
	Services  []string `json:"services"`
	Snapshots []string `json:"snapshots,omitempty"`
	Confirm   string   `json:"confirm,omitempty"`
}

// StackTuning is a Compose file with the ports and limits read from it. Sent
// with services, they are written into it first.
type StackTuning struct {
	Compose  string          `json:"compose"`
	Services []ServiceTuning `json:"services"`
	// Addresses is where this server can be reached.
	Addresses []ServerAddress `json:"addresses"`
}

// ServiceTuning is one service's limits ("512m", "1.5"; empty: none) and
// published ports.
type ServiceTuning struct {
	Name   string       `json:"name"`
	Memory string       `json:"memory"`
	CPUs   string       `json:"cpus"`
	Ports  []PortTuning `json:"ports"`
}

// PortTuning is one published port. Address is the server's address it
// listens on, empty for every one. Index is its place in the file.
type PortTuning struct {
	Index     int    `json:"index"`
	Address   string `json:"address"`
	Published string `json:"published"`
	Container string `json:"container"`
	Proto     string `json:"proto"`
}

// ServerAddress is one address of this server. VPN: on a tunnel.
type ServerAddress struct {
	Address   string `json:"address"`
	Interface string `json:"interface"`
	VPN       bool   `json:"vpn"`
}

// StackProposal is the files a stack deployed by another tool could have.
// From says where they are from: portainer, files (Path, on this server) or
// containers (rebuilt). Here: something of it is on this machine. Owned:
// Cortex has this stack's files already.
type StackProposal struct {
	Name    string      `json:"name"`
	From    string      `json:"from"`
	Path    string      `json:"path,omitempty"`
	Compose string      `json:"compose"`
	Env     string      `json:"env"`
	Here    bool        `json:"here"`
	Owned   bool        `json:"owned"`
	Notes   []StackNote `json:"notes"`
}

// StackProposals is what a Portainer server holds.
type StackProposals struct {
	Stacks []StackProposal `json:"stacks"`
}

// PortainerLogin opens a Portainer server once; nothing of it is kept.
type PortainerLogin struct {
	URL      string `json:"url"`
	Token    string `json:"token"`
	Insecure bool   `json:"insecure,omitempty"` // take its self-made certificate
}

// StackNote is one thing to know before a deploy. Stop: it cannot be
// deployed until that is solved.
type StackNote struct {
	Stop    bool   `json:"stop,omitempty"`
	Service string `json:"service,omitempty"`
	Text    string `json:"text"`
}

// StackService is one service of a draft and what a deploy does to it:
// create, recreate, start, same or remove.
type StackService struct {
	Name   string `json:"name"`
	Image  string `json:"image,omitempty"`
	Change string `json:"change"`
}

// StackCheck is what a deploy of a draft would do. Error, with the line it
// is at when known, says why Compose refuses the file.
type StackCheck struct {
	Error    string         `json:"error,omitempty"`
	Line     int            `json:"line,omitempty"`
	Notes    []StackNote    `json:"notes"`
	Services []StackService `json:"services"`
	// Confirm: a protected container would be replaced.
	Confirm bool `json:"confirm,omitempty"`
	// Subvolumes can be snapshotted before it.
	Subvolumes []StackSubvolume `json:"subvolumes,omitempty"`
}

// StackJob is one deploy or removal of a stack. State is running, done or
// failed.
type StackJob struct {
	ID     string `json:"id"`
	Stack  string `json:"stack"`
	Action string `json:"action"` // deploy, update, back, remove, pull (Stack is the image)
	State  string `json:"state"`
	From   string `json:"from"`
	At     string `json:"at"`
	Ended  string `json:"ended,omitempty"`
	Error  string `json:"error,omitempty"`
}

// StackJobFrame is a job as it is now and what it wrote since the last
// frame.
type StackJobFrame struct {
	Job   StackJob `json:"job"`
	Lines []string `json:"lines"`
}

// StackRemoval is what goes with a stack's containers and networks.
type StackRemoval struct {
	Confirm string `json:"confirm,omitempty"`
	Volumes bool   `json:"volumes,omitempty"` // its named volumes, with their data
	Files   bool   `json:"files,omitempty"`   // the Compose file, variables and versions kept here
}

// StackHistory is every version of a stack that was deployed, newest first.
type StackHistory struct {
	Versions []StackJob `json:"versions"`
}

// StackVersion is one of them in full.
type StackVersion struct {
	Compose string   `json:"compose"`
	Env     string   `json:"env"`
	Log     []string `json:"log"`
}

// ContainerImage is one image. Tags is empty for one a newer took the name
// of. UsedBy names the containers made from it, running or not.
type ContainerImage struct {
	ID      string   `json:"id"`
	Tags    []string `json:"tags"`
	Size    int64    `json:"size"`
	Created string   `json:"created"`
	UsedBy  []string `json:"usedBy"`
}

type ContainerImages struct {
	Images []ContainerImage `json:"images"`
}

// ImagePull asks for an image by name.
type ImagePull struct {
	Image string `json:"image"`
}

// ContainerVolume is one volume. Anonymous: Docker named it, for an image
// that asked for storage nobody configured.
type ContainerVolume struct {
	Name      string   `json:"name"`
	Anonymous bool     `json:"anonymous"`
	Driver    string   `json:"driver"`
	Path      string   `json:"path"`
	Created   string   `json:"created,omitempty"`
	Stack     string   `json:"stack,omitempty"`
	UsedBy    []string `json:"usedBy"`
}

type ContainerVolumes struct {
	Volumes []ContainerVolume `json:"volumes"`
}

// ContainerVolumeSizes is bytes by volume name; one that cannot be measured
// is left out.
type ContainerVolumeSizes struct {
	Sizes map[string]int64 `json:"sizes"`
}

type ContainerVolumeDraft struct {
	Name string `json:"name"`
}

// ContainerNetworkInfo is one network. Builtin: Docker's own, always there.
// Internal: no way out of it.
type ContainerNetworkInfo struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Driver   string   `json:"driver"`
	Subnets  []string `json:"subnets,omitempty"`
	Internal bool     `json:"internal"`
	Builtin  bool     `json:"builtin"`
	Stack    string   `json:"stack,omitempty"`
	UsedBy   []string `json:"usedBy"`
}

type ContainerNetworks struct {
	Networks []ContainerNetworkInfo `json:"networks"`
}

type ContainerNetworkDraft struct {
	Name     string `json:"name"`
	Subnet   string `json:"subnet,omitempty"`
	Internal bool   `json:"internal,omitempty"`
}

// ContainerRegistry is a registry Cortex can log in to.
type ContainerRegistry struct {
	Host string `json:"host"`
	User string `json:"user"`
}

type ContainerRegistries struct {
	Registries []ContainerRegistry `json:"registries"`
}

// RegistryLogin is tried, then kept 0600 on the machine.
type RegistryLogin struct {
	Host     string `json:"host"`
	User     string `json:"user"`
	Password string `json:"password"`
}
