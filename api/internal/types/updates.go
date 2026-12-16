// internal/types/updates.go - the Updates page: the packages of one machine
// that have a newer version, the programs still running an old one, and the
// system's own automatic updates.
package types

// UpdatePackage is one package with a newer version. Interrupts says what
// taking it means: "machine" (works only after a restart), "containers" or
// "shares" (its service restarts and drops them), or "".
type UpdatePackage struct {
	Name       string `json:"name"`
	From       string `json:"from"`
	To         string `json:"to"`
	Source     string `json:"source"`
	Security   bool   `json:"security"`
	Interrupts string `json:"interrupts"`
}

// KeptPackage has a newer version apt leaves alone: held (by someone),
// phased (Ubuntu hands it out gradually) or kept (it would break another).
type KeptPackage struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// StaleService runs files an update has replaced. Restart is safe, careful
// (Why says what it interrupts), machine (only a restart of the machine
// renews it) or session (it ends when the person signs out).
type StaleService struct {
	Unit    string `json:"unit"`
	Restart string `json:"restart"`
	Why     string `json:"why"`
}

// UpdatesRestart says whether the machine waits for a restart, and for what.
type UpdatesRestart struct {
	Needed    bool     `json:"needed"`
	Kernel    string   `json:"kernel"`    // running
	NewKernel string   `json:"newKernel"` // installed and waiting; "" for none
	Packages  []string `json:"packages"`
}

// AutoSettings are the automatic updates as chosen here. Scope is security,
// system (everything from Debian or Ubuntu) or all (other repositories too).
// At and RestartAt are HH:MM, the machine's time.
type AutoSettings struct {
	On        bool   `json:"on"`
	Scope     string `json:"scope"`
	At        string `json:"at"`
	Kernel    bool   `json:"kernel"`
	Services  bool   `json:"services"`
	Restart   bool   `json:"restart"`
	RestartAt string `json:"restartAt"`
}

// AutoUpdates is their state: what is in force (Set), whether unattended-upgrades is installed,
// whether Cortex or someone else set it, and when it runs next.
type AutoUpdates struct {
	Set       AutoSettings `json:"set"`
	Installed bool         `json:"installed"`
	Managed   bool         `json:"managed"`
	Next      string       `json:"next"`
}

// UpdateRun is one past apt run. By is automatic, cortex or terminal.
type UpdateRun struct {
	When     string   `json:"when"`
	By       string   `json:"by"`
	Updated  []string `json:"updated"`
	Added    []string `json:"added"`
	Removed  []string `json:"removed"`
	Finished bool     `json:"finished"`
}

// UpdatesJob is the running or last job: check, update, restart or setup.
type UpdatesJob struct {
	ID       string   `json:"id"`
	Action   string   `json:"action"`
	Names    []string `json:"names"`
	State    string   `json:"state"` // running, ok, failed
	Log      []string `json:"log"`
	Started  string   `json:"started"`
	Finished string   `json:"finished"`
	Error    string   `json:"error"`
}

type UpdatesData struct {
	System   string          `json:"system"`
	Checked  string          `json:"checked"` // when the lists were last refreshed
	Packages []UpdatePackage `json:"packages"`
	Kept     []KeptPackage   `json:"kept"`
	Services []StaleService  `json:"services"`
	Restart  UpdatesRestart  `json:"restart"`
	Auto     AutoUpdates     `json:"auto"`
	Runs     []UpdateRun     `json:"runs"`
	Job      *UpdatesJob     `json:"job,omitempty"`
}

// UpdatesRequest names packages or services. Remove accepts the packages
// the update would take away, as the preview listed them.
type UpdatesRequest struct {
	Names  []string `json:"names"`
	Remove []string `json:"remove"`
}

// UpdatesHold keeps a package at its version, or lets it go.
type UpdatesHold struct {
	Name string `json:"name"`
	Held bool   `json:"held"`
}

// UpdatesPreview is what apt would do for a set of packages.
type UpdatesPreview struct {
	Updated []string `json:"updated"`
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
}
