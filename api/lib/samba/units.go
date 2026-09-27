// lib/samba/units.go - the systemd side of Samba: which units exist and what
// state they are in, read from `systemctl show`.
package samba

import "strings"

// Units are the daemons a file-sharing Samba runs. samba-ad-dc (the domain
// controller) is a different product and deliberately not managed here.
var Units = []string{"smbd", "nmbd"}

// ShowArgv reads the state of every unit in one call.
func ShowArgv() []string {
	return append([]string{"systemctl", "show", "-p", "Id,LoadState,ActiveState,SubState,UnitFileState,ActiveEnterTimestamp", "--"}, Units...)
}

// IsUnit reports whether name is one of the managed daemons.
func IsUnit(name string) bool {
	for _, u := range Units {
		if u == name {
			return true
		}
	}
	return false
}

// ActionArgv runs one systemctl verb on one unit. The caller validates both.
func ActionArgv(verb, unit string) []string {
	return []string{"systemctl", verb, "--", unit}
}

// ReloadArgv makes running daemons re-read smb.conf without dropping clients.
func ReloadArgv(unit string) []string {
	return []string{"smbcontrol", unit, "reload-config"}
}

// TestparmArgv validates a candidate smb.conf before it replaces the real one.
func TestparmArgv(path string) []string {
	return []string{"testparm", "-s", "--suppress-prompt", path}
}

// Unit is one `systemctl show` block.
type Unit struct {
	Name, Load, Active, Sub, UnitFile, Since string
}

// ParseShow splits `systemctl show` output (key=value blocks separated by a
// blank line) into units, in output order.
func ParseShow(out string) []Unit {
	var units []Unit
	cur := map[string]string{}
	flush := func() {
		if len(cur) == 0 {
			return
		}
		units = append(units, Unit{
			Name:     strings.TrimSuffix(cur["Id"], ".service"),
			Load:     cur["LoadState"],
			Active:   cur["ActiveState"],
			Sub:      cur["SubState"],
			UnitFile: cur["UnitFileState"],
			Since:    cur["ActiveEnterTimestamp"],
		})
		cur = map[string]string{}
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			flush()
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			cur[k] = v
		}
	}
	flush()
	return units
}

// TestparmProblems picks the lines of testparm output that mean the file is
// wrong. testparm exits 0 even when it ignores an unknown parameter, so the
// exit code alone does not prove a file is good.
func TestparmProblems(out string) []string {
	var bad []string
	for _, line := range strings.Split(out, "\n") {
		l := strings.ToLower(line)
		if strings.Contains(l, "unknown parameter") || strings.Contains(l, "error") || strings.Contains(l, "invalid") {
			bad = append(bad, strings.TrimSpace(line))
		}
	}
	return bad
}
