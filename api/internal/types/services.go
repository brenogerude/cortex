// internal/types/services.go
package types

// SystemService is one systemd service as the Services page lists it.
// Load/Active/Sub are systemctl's own words; UnitFile is the boot state
// (enabled, disabled, static, masked, ...). Custom marks a unit file that lives
// in /etc/systemd/system as a regular file, the only kind Cortex may delete;
// Managed marks one Cortex wrote. Protected, when set, says why the page
// refuses to stop, restart, disable or delete it.
type SystemService struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Load        string `json:"load"`
	Active      string `json:"active"`
	Sub         string `json:"sub"`
	UnitFile    string `json:"unitFile"`
	Template    bool   `json:"template"`
	Custom      bool   `json:"custom"`
	Managed     bool   `json:"managed"`
	Protected   string `json:"protected"`
}

// ServicesData is the Services page: every service unit, sorted by name.
type ServicesData struct {
	Services []SystemService `json:"services"`
	UnitDir  string          `json:"unitDir"`
}

// ServiceAction is a systemctl verb the page may run on one unit.
type ServiceAction string

const (
	ServiceStart   ServiceAction = "start"
	ServiceStop    ServiceAction = "stop"
	ServiceRestart ServiceAction = "restart"
	ServiceEnable  ServiceAction = "enable"
	ServiceDisable ServiceAction = "disable"
)

// ServiceActionRequest is the body of POST /api/services/:name/action.
type ServiceActionRequest struct {
	Action ServiceAction `json:"action"`
}

// ServiceSpec registers a new service: Cortex writes
// /etc/systemd/system/<name>.service from these fields, reloads systemd and,
// when asked, enables it at boot and starts it. Restart is no, on-failure or
// always; User empty means root.
type ServiceSpec struct {
	Name             string `json:"name"`
	Description      string `json:"description"`
	ExecStart        string `json:"execStart"`
	WorkingDirectory string `json:"workingDirectory"`
	User             string `json:"user"`
	Restart          string `json:"restart"`
	Enable           bool   `json:"enable"`
	Start            bool   `json:"start"`
}

// ServiceDetail is one unit's `systemctl status` (with its latest log lines)
// and its unit file as `systemctl cat` prints it.
type ServiceDetail struct {
	Name     string `json:"name"`
	Status   string `json:"status"`
	UnitText string `json:"unitText"`
}
