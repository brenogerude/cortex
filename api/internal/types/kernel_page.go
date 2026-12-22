// internal/types/kernel_page.go - the Kernel page: the driver options and boot
// flags of one machine, kept across restarts.
package types

// KernelOption is one option of a driver, as chosen here. Live is what the
// running driver uses ("" when it does not say). State is active, restart
// (another value until the machine restarts), unloaded (its driver is not in
// use) or hidden (the driver does not show the value it uses).
type KernelOption struct {
	Driver string `json:"driver"`
	Name   string `json:"name"`
	Value  string `json:"value"`
	Live   string `json:"live,omitempty"`
	State  string `json:"state"`
}

// KernelFlag is one flag of the kernel command line. State is active, restart
// (kept, not in force yet), trial (waiting for its one trial start), trying
// (in force for this start only), failed (the machine started without it) or
// leaving (goes away with the restart).
type KernelFlag struct {
	Flag  string `json:"flag"`
	State string `json:"state"`
}

// KernelTrial is a change of flags that gets a single start: waiting for it,
// running now, failed (the machine came back without it) or expired (it ran,
// nobody kept it, and the machine restarted).
type KernelTrial struct {
	State string `json:"state"`
}

// KernelElsewhere is a setting made outside this page.
type KernelElsewhere struct {
	Text  string `json:"text"`
	Where string `json:"where"`
}

// KernelData is the page. Boot is the boot loader Cortex can write (grub,
// extlinux, or "" for none); Trials says whether new flags get a trial start.
// While Applying, the rest is as it was before; Error is why the last change
// was undone.
type KernelData struct {
	Kernel    string            `json:"kernel"`
	Boot      string            `json:"boot"`
	Trials    bool              `json:"trials"`
	Options   []KernelOption    `json:"options"`
	Flags     []KernelFlag      `json:"flags"`
	Trial     *KernelTrial      `json:"trial,omitempty"`
	Elsewhere []KernelElsewhere `json:"elsewhere"`
	Restart   bool              `json:"restart"`
	Router    bool              `json:"router"` // the network goes through this machine
	Applying  bool              `json:"applying"`
	Error     string            `json:"error,omitempty"`
}

// KernelDriverUse is a driver of this machine that takes options, with the
// hardware it runs (none for one that runs no device).
type KernelDriverUse struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Devices     []string `json:"devices"`
}

// KernelCatalog is what the machine says can be set: the drivers in use, the
// names of all its kernel has, and the options of its built-in parts, as flags.
type KernelCatalog struct {
	InUse   []KernelDriverUse `json:"inUse"`
	Drivers []string          `json:"drivers"`
	Flags   []KernelParam     `json:"flags"`
}

// KernelParam is an option a driver takes.
type KernelParam struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Live        string `json:"live,omitempty"`
}

// KernelDriver is a driver of this machine's kernel. Builtin ones take their
// options as boot flags; Storage ones may be what the system starts from.
type KernelDriver struct {
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Builtin     bool          `json:"builtin"`
	Loaded      bool          `json:"loaded"`
	Storage     bool          `json:"storage"`
	Params      []KernelParam `json:"params"`
}

type KernelOptionRequest struct {
	Driver string `json:"driver"`
	Name   string `json:"name"`
	Value  string `json:"value"`
	Remove bool   `json:"remove"`
}

type KernelFlagRequest struct {
	Flag   string `json:"flag"`
	Remove bool   `json:"remove"`
}

// KernelTrialRequest keeps the flags being tried, or drops the change.
type KernelTrialRequest struct {
	Keep bool `json:"keep"`
}
