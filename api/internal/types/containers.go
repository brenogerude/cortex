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
}

// ContainerStack is one Compose project. Portainer: Portainer deployed it.
type ContainerStack struct {
	Name      string `json:"name"`
	Portainer bool   `json:"portainer"`
}

// ContainersData is the Containers page of one machine, sorted by name.
type ContainersData struct {
	Engine     ContainerEngine  `json:"engine"`
	Stacks     []ContainerStack `json:"stacks"`
	Containers []Container      `json:"containers"`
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
