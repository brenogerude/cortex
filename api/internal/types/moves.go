// internal/types/moves.go - moving a stack from one machine to another.
package types

// MoveWhat names what moves: a stack, or (Stack empty) a container in no
// stack, by id.
type MoveWhat struct {
	Stack string `json:"stack,omitempty"`
	// Services are those that move; none: all of them. An older Cortex has
	// one name under this key, so it refuses a list instead of taking the
	// whole stack.
	Services  []string `json:"service,omitempty"`
	Container string   `json:"container,omitempty"`
}

// MoveService is a service of the stack. Moves: it goes to the other machine.
type MoveService struct {
	Name       string   `json:"name"`
	Containers []string `json:"containers"`
	Moves      bool     `json:"moves"`
}

// MoveSource is what a move starts from, as the machine that has it says.
type MoveSource struct {
	Name    string `json:"name"`
	Compose string `json:"compose"`
	Env     string `json:"env"`
	// From says where the files are from: cortex, files or containers.
	From string `json:"from"`
	// Containers are stopped for the move.
	Containers []string `json:"containers"`
	// Services is every service of the stack; empty for a lone container.
	// The rest is only about those that move.
	Services []MoveService `json:"services"`
	Mounts   []MoveMount   `json:"mounts"`
	// Ports are those the stack opens, set to stay as they are.
	Ports []MovePort `json:"ports"`
	// HostNetwork: part of it opens ports of the server that Docker does
	// not list.
	HostNetwork bool            `json:"hostNetwork,omitempty"`
	Addresses   []ServerAddress `json:"addresses"`
	Hostname    string          `json:"hostname"`
	// Images are what runs, so the target gets the same versions.
	Images []MoveImage `json:"images"`
	// Names are the containers' names, as others may call them.
	Names []string `json:"names"`
	// Confirm: it holds a protected container, so its name is typed.
	Confirm bool `json:"confirm,omitempty"`
	// Sick lists the services that are not healthy now.
	Sick []string `json:"sick,omitempty"`
	// CanCopy: rsync is on this machine.
	CanCopy bool        `json:"canCopy"`
	Notes   []StackNote `json:"notes"`
}

// MoveImage is an image by name, and its content (sha256:...) when a
// registry has it.
type MoveImage struct {
	Ref    string `json:"ref"`
	Digest string `json:"digest,omitempty"`
}

// MoveMount is one folder, file or volume of the source. Source is its path
// there, and what names it in a MoveChoice.
type MoveMount struct {
	Source   string   `json:"source"`
	Volume   string   `json:"volume,omitempty"` // its name in the Compose file
	Services []string `json:"services"`
	Targets  []string `json:"targets"` // in the containers
	File     bool     `json:"file,omitempty"`
	Missing  bool     `json:"missing,omitempty"`
	ReadOnly bool     `json:"readOnly,omitempty"`
	// System is a part of the server itself (a socket, the clock): it is
	// the same path on every machine and asks nothing.
	System bool `json:"system,omitempty"`
	// Shared names other containers that use it too.
	Shared []string `json:"shared,omitempty"`
	// NoCopy says why its files cannot be copied.
	NoCopy string `json:"noCopy,omitempty"`
}

// MovePort is a port of the server that leads to one of a container.
// Service, Published, Address, Target and Proto name it as the Compose file
// has it; the rest is what it becomes on the target.
type MovePort struct {
	Service   string `json:"service"`
	Published string `json:"published"`         // "8096", or a range "8000-8010"
	Address   string `json:"address,omitempty"` // "": every address
	Target    int    `json:"target"`            // in the container
	Proto     string `json:"proto"`

	Off       bool   `json:"off,omitempty"` // not opened there
	To        string `json:"to"`
	ToAddress string `json:"toAddress,omitempty"`
	// Wait: another program has the port there, and the user ends that
	// before the switch.
	Wait bool `json:"wait,omitempty"`
	// Problem is why it cannot be opened there as it is. Taken: because
	// something has it now.
	Problem string `json:"problem,omitempty"`
	Taken   bool   `json:"taken,omitempty"`
}

// MoveSizes is bytes by path; one that could not be measured is left out.
type MoveSizes struct {
	Sizes map[string]int64 `json:"sizes"`
}

// MovePaths asks about paths.
type MovePaths struct {
	Paths []string `json:"paths"`
}

// MoveChoice is what happens to one mount. How is copy, path (only its path
// changes; the files are there already, or it starts empty) or empty (a
// volume that starts empty). "" was not chosen yet.
type MoveChoice struct {
	Source string `json:"source"`
	Volume string `json:"volume,omitempty"`
	How    string `json:"how"`
	// Path is the folder on the target; unused for a volume.
	Path string `json:"path,omitempty"`
	File bool   `json:"file,omitempty"`
	// Replace lets a copy change and delete what the target has there.
	Replace bool  `json:"replace,omitempty"`
	Bytes   int64 `json:"bytes,omitempty"` // 0: not measured
}

// MovePlan is a move as the user set it up.
type MovePlan struct {
	From string   `json:"from"` // the machines, by daemon name
	To   string   `json:"to"`
	What MoveWhat `json:"what"`
	// Name is the stack's name on the target.
	Name    string `json:"name"`
	Compose string `json:"compose"`
	Env     string `json:"env"`
	// Choices has one entry per mount that asks for one.
	Choices []MoveChoice `json:"choices"`
	// Old is how the source is named in settings: its addresses and host
	// name.
	Old []string `json:"old,omitempty"`
	// Ports says what becomes of each port. One that is not in it stays as
	// it is.
	Ports []MovePort `json:"ports,omitempty"`
	// Clean deletes the copied folders and volumes from the source at the
	// end.
	Clean bool `json:"clean,omitempty"`
	// Sick lists the services that are not healthy on the source, so it is
	// not waited for. The source says which.
	Sick []string `json:"sick,omitempty"`
	// Auto switches over as soon as the files are there; otherwise the move
	// waits for the user.
	Auto bool `json:"auto,omitempty"`
	// Wait is how many seconds it may take to get healthy.
	Wait int `json:"wait,omitempty"`
	// Confirm is the source's name, typed when it is protected.
	Confirm string `json:"confirm,omitempty"`
}

// MoveFolder is what the target has at the path of a choice.
type MoveFolder struct {
	Source string `json:"source"`
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
	// Entries is how many things are in it, up to 1000.
	Entries int `json:"entries"`
	// Free is the room there in bytes.
	Free int64 `json:"free"`
}

// MoveCheck is what the target makes of a plan.
type MoveCheck struct {
	StackCheck `tstype:",extends"`
	// Compose is the file with the new paths and ports in it.
	Compose string       `json:"compose"`
	Folders []MoveFolder `json:"folders"`
	// Ports is every port of the plan's file, as chosen, with what is in
	// the way.
	Ports []MovePort `json:"ports"`
	// Addresses is where the target can be reached.
	Addresses []ServerAddress `json:"addresses"`
}

// MovePointer is a container whose settings name the old address.
type MovePointer struct {
	Node      string `json:"node"`
	Container string `json:"container"`
	// Where says in what: a variable's name, or "command".
	Where string `json:"where"`
}

type MovePointers struct {
	Pointers []MovePointer `json:"pointers"`
}

// MoveLookup asks who names one of these hosts with one of these ports.
type MoveLookup struct {
	Hosts []string `json:"hosts"`
	Ports []int    `json:"ports"`
}

// MoveBegin has the target get ready for move ID.
type MoveBegin struct {
	ID     string      `json:"id"`
	Plan   MovePlan    `json:"plan"`
	Images []MoveImage `json:"images"`
}

// MoveStep names a move, and the part of a step of it.
type MoveStep struct {
	ID   string `json:"id"`
	Part string `json:"part,omitempty"`
}

// MoveHealth is how far a started stack is. Waits says what is not ready
// yet, Broken what ended with an error.
type MoveHealth struct {
	Waits  string `json:"waits,omitempty"`
	Broken string `json:"broken,omitempty"`
}

// MoveStop has the source stop what moves. To is where it goes, for people.
type MoveStop struct {
	ID      string   `json:"id"`
	What    MoveWhat `json:"what"`
	To      string   `json:"to"`
	Confirm bool     `json:"confirm,omitempty"` // a protected container may stop
	// Clean lists the folders and volumes to delete at the end, by path.
	Clean []string `json:"clean,omitempty"`
}

// MoveLeft lists what could not be deleted on the source, and why.
type MoveLeft struct {
	Left []string `json:"left"`
}

// MoveCopy is the progress of one copy.
type MoveCopy struct {
	Source string `json:"source"`
	// Path is the folder on the target, "" for a volume.
	Path   string `json:"path,omitempty"`
	Volume string `json:"volume,omitempty"`
	File   bool   `json:"file,omitempty"`
	Bytes  int64  `json:"bytes"` // copied in the current pass
	Pct    int    `json:"pct"`
	Rate   string `json:"rate,omitempty"`
	Left   string `json:"left,omitempty"` // time to go
	// Once: the first pass is complete.
	Once bool `json:"once,omitempty"`
}

// Move is one move. State is copying, ready (waits for the user to switch),
// switching, finishing (it runs on the target and goes from the source),
// finished, returning, failed or canceled.
type Move struct {
	ID       string     `json:"id"`
	From     string     `json:"from"`
	To       string     `json:"to"`
	FromHost string     `json:"fromHost"`
	ToHost   string     `json:"toHost"`
	What     MoveWhat   `json:"what"`
	Source   string     `json:"source"` // its name there
	Name     string     `json:"name"`
	State    string     `json:"state"`
	Step     string     `json:"step"`
	Copies   []MoveCopy `json:"copies"`
	Clean    bool       `json:"clean,omitempty"`
	Auto     bool       `json:"auto"`
	Wait     int        `json:"wait"`
	At       string     `json:"at"`
	Ended    string     `json:"ended,omitempty"`
	// Pass is how many seconds the last copy took while the source ran:
	// about what the one with the source stopped takes.
	Pass int `json:"pass"`
	// DownAt is when the source was stopped, Down for how many seconds
	// nothing answered.
	DownAt string `json:"downAt,omitempty"`
	Down   int    `json:"down,omitempty"`
	Error  string `json:"error,omitempty"`
	Waits  string `json:"waits,omitempty"` // for what, while it tries again
	// Blocked is why it did not switch over, until the user tries again.
	Blocked string   `json:"blocked,omitempty"`
	Lines   []string `json:"lines"`
	// Sick were not healthy on the source either, by service.
	Sick []string `json:"sick,omitempty"`
}

// Moves is every move, and the machines a stack can be on.
type Moves struct {
	Moves    []Move        `json:"moves"`
	Machines []MoveMachine `json:"machines"`
}

// MoveMachine is a machine with the containers module. Name is its daemon's.
type MoveMachine struct {
	Name   string `json:"name"`
	Host   string `json:"host"`
	Online bool   `json:"online"`
}

// ContainerFolders is the folders in Path of a machine. Starts are good
// places to begin.
type ContainerFolders struct {
	Path    string   `json:"path"`
	Parent  string   `json:"parent,omitempty"`
	Folders []string `json:"folders"`
	Starts  []string `json:"starts"`
}

// StackJobNow is a stack's last job and the end of what it printed.
type StackJobNow struct {
	Job   StackJob `json:"job"`
	Lines []string `json:"lines"`
}
