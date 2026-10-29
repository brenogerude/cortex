// internal/types/deps.go - the Dependencies page: the OS packages Cortex's
// storage and gateway features rely on, their install state, and the one
// apt job that may run at a time.
package types

// Dependency is one catalog entry with its state on this host. State is
// installed, missing or broken (dpkg knows it but it is not fully
// configured). Package and Version name the package that satisfies it.
// CanInstall and CanReinstall say which action the server accepts.
type Dependency struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Group is the block it shows in on this instance: core, a module it
	// runs (network, storage, containers), or leftover (installed, used by
	// nothing here).
	Group string `json:"group"`
	// Uses names every part of Cortex that relies on it.
	Uses         []string `json:"uses"`
	Role         string   `json:"role"`
	Note         string   `json:"note"`
	Required     bool     `json:"required"`
	Packages     []string `json:"packages"`
	Binary       string   `json:"binary"`
	BinaryPath   string   `json:"binaryPath"`
	State        string   `json:"state"`
	Package      string   `json:"package"`
	Version      string   `json:"version"`
	CanInstall   bool     `json:"canInstall"`
	CanReinstall bool     `json:"canReinstall"`
	// CanUninstall: installed (or its config files left), required by
	// nothing running here, and not a package the system needs.
	CanUninstall bool `json:"canUninstall"`
}

// DepsJob is an apt run started from the page. State is running, ok or
// failed. Log holds the tail of apt's output.
type DepsJob struct {
	ID       int      `json:"id"`
	Action   string   `json:"action"` // install, reinstall, uninstall
	Packages []string `json:"packages"`
	State    string   `json:"state"`
	Log      []string `json:"log"`
	Started  string   `json:"started"`
	Finished string   `json:"finished"`
	Error    string   `json:"error"`
}

// DepsData is the whole page. Job is the running or most recent job.
type DepsData struct {
	Items []Dependency `json:"items"`
	// Modules are the modules this instance runs, in page order.
	Modules []string `json:"modules"`
	Job     *DepsJob `json:"job,omitempty"`
	System  string   `json:"system"`
	Arch    string   `json:"arch"`
}

// DepsInstallRequest names catalog ids, never package names.
type DepsInstallRequest struct {
	IDs       []string `json:"ids"`
	Reinstall bool     `json:"reinstall"`
}

// DepsUninstallRequest purges catalog ids, with what apt pulled in only
// for them.
type DepsUninstallRequest struct {
	IDs []string `json:"ids"`
}

// DepsDismissRequest clears a finished job from the page.
type DepsDismissRequest struct {
	ID int `json:"id"`
}
