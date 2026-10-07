// api/lib/systemd/systemd.go - the ONLY place systemctl is named for the
// Services page: argv builders and parsers of its JSON output. No I/O; the
// caller runs the argv.
package systemd

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// UnitDir is where administrator-owned unit files live. Package units live in
// /usr/lib/systemd/system and are never written or deleted.
const UnitDir = "/etc/systemd/system"

// nameRe is a service name without its .service suffix: what systemd accepts
// for a unit name, minus anything a shell or a path could misread. '@' allows
// template instances (getty@tty1).
var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9@._:-]{0,127}$`)

// ValidName reports whether name (no suffix) is a safe service name.
func ValidName(name string) bool {
	return nameRe.MatchString(name) && !strings.Contains(name, "..")
}

// Unit is the full unit name of a service.
func Unit(name string) string { return name + ".service" }

// ListUnitsArgv lists every loaded or known service unit with its state.
func ListUnitsArgv() []string {
	return []string{"systemctl", "list-units", "--type=service", "--all", "--no-pager", "--output=json"}
}

// ListUnitFilesArgv lists every installed service unit file with its boot
// state, including disabled units that are not loaded.
func ListUnitFilesArgv() []string {
	return []string{"systemctl", "list-unit-files", "--type=service", "--no-pager", "--output=json"}
}

// ActionArgv runs one verb on one unit. The caller validates both.
func ActionArgv(verb, name string) []string {
	return []string{"systemctl", verb, "--", Unit(name)}
}

// DaemonReloadArgv makes systemd re-read unit files after one is written or
// removed.
func DaemonReloadArgv() []string { return []string{"systemctl", "daemon-reload"} }

// ResetFailedArgv forgets a removed unit's failed state.
func ResetFailedArgv(name string) []string {
	return []string{"systemctl", "reset-failed", "--", Unit(name)}
}

// StatusArgv prints a unit's state and its latest log lines. systemctl exits
// 3 for an inactive unit, so the caller keeps the output on that error.
func StatusArgv(name string) []string {
	return []string{"systemctl", "status", "--no-pager", "--full", "--lines=30", "--", Unit(name)}
}

// CatArgv prints the unit file and its drop-ins.
func CatArgv(name string) []string {
	return []string{"systemctl", "cat", "--no-pager", "--", Unit(name)}
}

// ListedUnit is one row of `list-units --output=json`.
type ListedUnit struct {
	Unit        string `json:"unit"`
	Load        string `json:"load"`
	Active      string `json:"active"`
	Sub         string `json:"sub"`
	Description string `json:"description"`
}

// UnitFile is one row of `list-unit-files --output=json`.
type UnitFile struct {
	UnitFile string `json:"unit_file"`
	State    string `json:"state"`
}

// jsonArray cuts the JSON array out of the output: the runner merges stderr
// into stdout, so a warning line may sit around it.
func jsonArray(out string) []byte {
	i, j := strings.Index(out, "["), strings.LastIndex(out, "]")
	if i < 0 || j < i {
		return []byte(out)
	}
	return []byte(out[i : j+1])
}

// ParseListUnits decodes list-units JSON.
func ParseListUnits(out string) ([]ListedUnit, error) {
	var v []ListedUnit
	if err := json.Unmarshal(jsonArray(out), &v); err != nil {
		return nil, fmt.Errorf("parse list-units: %w", err)
	}
	return v, nil
}

// ParseUnitFiles decodes list-unit-files JSON.
func ParseUnitFiles(out string) ([]UnitFile, error) {
	var v []UnitFile
	if err := json.Unmarshal(jsonArray(out), &v); err != nil {
		return nil, fmt.Errorf("parse list-unit-files: %w", err)
	}
	return v, nil
}

// Timer is one row of `list-timers --all --output=json`. Times are
// microseconds since the epoch; 0 means never / not scheduled.
type Timer struct {
	Unit      string `json:"unit"`
	Activates string `json:"activates"`
	Next      int64  `json:"next"`
	Last      int64  `json:"last"`
}

// ListTimersArgv lists every timer unit with its next and last run.
func ListTimersArgv() []string {
	return []string{"systemctl", "list-timers", "--all", "--no-pager", "--output=json"}
}

// ParseTimers decodes list-timers JSON.
func ParseTimers(out string) ([]Timer, error) {
	var v []Timer
	if err := json.Unmarshal(jsonArray(out), &v); err != nil {
		return nil, fmt.Errorf("parse list-timers: %w", err)
	}
	return v, nil
}

// Description reads the Description= line of a unit file, or "".
func Description(unitText string) string {
	for _, line := range strings.Split(unitText, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "Description="); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// ManagedMarker is the first line of every unit file Cortex writes.
const ManagedMarker = "# Managed by Cortex. Delete it from the Services page."

// UnitSpec is what RenderUnit needs; the caller has validated every field.
type UnitSpec struct {
	Description, ExecStart, WorkingDirectory, User, Restart string
}

// RenderUnit writes a simple long-running service unit: started after the
// network is up, restarted per Restart, wanted by the normal boot target.
func RenderUnit(s UnitSpec) string {
	var b strings.Builder
	b.WriteString(ManagedMarker + "\n")
	b.WriteString("[Unit]\n")
	fmt.Fprintf(&b, "Description=%s\n", s.Description)
	b.WriteString("After=network-online.target\nWants=network-online.target\n\n")
	b.WriteString("[Service]\nType=simple\n")
	fmt.Fprintf(&b, "ExecStart=%s\n", s.ExecStart)
	if s.WorkingDirectory != "" {
		fmt.Fprintf(&b, "WorkingDirectory=%s\n", s.WorkingDirectory)
	}
	if s.User != "" {
		fmt.Fprintf(&b, "User=%s\n", s.User)
	}
	fmt.Fprintf(&b, "Restart=%s\n", s.Restart)
	if s.Restart != "no" {
		b.WriteString("RestartSec=5\n")
	}
	b.WriteString("\n[Install]\nWantedBy=multi-user.target\n")
	return b.String()
}
