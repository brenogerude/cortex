// lib/samba/conf.go - read and edit the [global] section of smb.conf as text.
// Only the lines for the keys being set are touched: every other line, the
// comments and every share section are written back byte for byte, so a hand
// edited smb.conf survives an edit from the UI.
package samba

import (
	"sort"
	"strings"
)

// aliases maps each key this package edits to every spelling Samba accepts
// for it. The first entry is the one written when the key is new.
var aliases = map[string][]string{
	"workgroup":           {"workgroup"},
	"server string":       {"server string"},
	"netbios name":        {"netbios name"},
	"server min protocol": {"server min protocol", "min protocol"},
	"map to guest":        {"map to guest"},
	"server smb encrypt":  {"server smb encrypt", "smb encrypt"},
	"browseable":          {"browseable", "browsable"},
	"guest ok":            {"guest ok", "public"},
	"writeable":           {"writeable", "writable", "write ok"},
}

// Canonical returns the name Samba knows key k by when k is one of the
// aliases this package edits (browsable -> browseable), else k itself.
func Canonical(k string) string { return canonical(k) }

// canonical returns the key aliases knows k by, or k itself.
func canonical(k string) string {
	for c, all := range aliases {
		for _, a := range all {
			if a == k {
				return c
			}
		}
	}
	return k
}

// normKey lowercases a key and collapses its inner whitespace, since Samba
// matches keys case-insensitively.
func normKey(k string) string {
	return strings.Join(strings.Fields(strings.ToLower(k)), " ")
}

func isComment(t string) bool { return t == "" || t[0] == '#' || t[0] == ';' }

// sectionName returns the name inside [brackets], or "" when line is not a
// section header.
func sectionName(t string) (string, bool) {
	if len(t) > 1 && t[0] == '[' {
		if end := strings.IndexByte(t, ']'); end > 0 {
			return strings.TrimSpace(t[1:end]), true
		}
	}
	return "", false
}

// keyValue splits "key = value".
func keyValue(t string) (string, string, bool) {
	i := strings.IndexByte(t, '=')
	if i <= 0 {
		return "", "", false
	}
	return normKey(t[:i]), strings.TrimSpace(t[i+1:]), true
}

// Global returns the [global] parameters, keyed by canonical name.
func Global(text string) map[string]string {
	out := map[string]string{}
	inGlobal := false
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if name, ok := sectionName(t); ok {
			inGlobal = strings.EqualFold(name, "global")
			continue
		}
		if !inGlobal || isComment(t) {
			continue
		}
		if k, v, ok := keyValue(t); ok {
			out[canonical(k)] = v
		}
	}
	return out
}

// Shares lists the name of every section other than [global], in file order.
func Shares(text string) []string {
	out := []string{}
	for _, line := range strings.Split(text, "\n") {
		if name, ok := sectionName(strings.TrimSpace(line)); ok && !strings.EqualFold(name, "global") {
			out = append(out, name)
		}
	}
	return out
}

// SetGlobal returns text with each key of set applied to [global]: an
// existing line (under any alias) gets the new value, a missing key is added
// after the last [global] parameter, and an empty value removes the line so
// Samba's default applies. Duplicate lines for one key all go but the first.
// A file without [global] gets one at the top.
func SetGlobal(text string, set map[string]string) string {
	return setParams(text, "global", set, true)
}

// SetParams is SetGlobal for any section. A section that does not exist is
// appended at the end of the file with the non-empty keys of set.
func SetParams(text, section string, set map[string]string) string {
	return setParams(text, section, set, false)
}

func setParams(text, section string, set map[string]string, newAtTop bool) string {
	lines := strings.Split(text, "\n")
	done := map[string]bool{}
	out := make([]string, 0, len(lines)+len(set)+1)
	inSection, seen := false, false
	lastParam := -1 // index in out of the section's last parameter line

	for _, line := range lines {
		t := strings.TrimSpace(line)
		if name, ok := sectionName(t); ok {
			inSection = strings.EqualFold(name, section)
			if inSection {
				seen = true
				out = append(out, line)
				lastParam = len(out) - 1
				continue
			}
		}
		if inSection && !isComment(t) {
			if k, _, ok := keyValue(t); ok {
				c := canonical(k)
				if v, edit := set[c]; edit {
					if done[c] || v == "" {
						done[c] = true
						continue // drop: removed, or a duplicate of a line already set
					}
					done[c] = true
					indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
					out = append(out, indent+k+" = "+v)
					lastParam = len(out) - 1
					continue
				}
				lastParam = len(out)
			}
		}
		out = append(out, line)
	}

	var add []string
	for _, c := range orderedKeys(set) {
		if !done[c] && set[c] != "" {
			add = append(add, "   "+c+" = "+set[c])
		}
	}
	if len(add) == 0 {
		return strings.Join(out, "\n")
	}
	if !seen {
		head := append([]string{"[" + section + "]"}, add...)
		if newAtTop {
			return strings.Join(append(head, out...), "\n")
		}
		body := strings.TrimRight(strings.Join(out, "\n"), "\n")
		if body != "" {
			body += "\n"
		}
		return body + strings.Join(head, "\n") + "\n"
	}
	tail := append(add, out[lastParam+1:]...)
	return strings.Join(append(out[:lastParam+1], tail...), "\n")
}

// keyOrder puts known keys first, in the order a person reads a section;
// anything else follows alphabetically.
var keyOrder = []string{
	"workgroup", "netbios name", "server string", "server min protocol", "server smb encrypt", "map to guest",
	"path", "comment", "available", "browseable", "read only", "guest ok", "valid users",
}

// orderedKeys makes added lines come out in a stable order.
func orderedKeys(set map[string]string) []string {
	out := []string{}
	known := map[string]bool{}
	for _, k := range keyOrder {
		known[k] = true
		if _, ok := set[k]; ok {
			out = append(out, k)
		}
	}
	var rest []string
	for k := range set {
		if !known[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}

// Param is one "key = value" line, key normalized (lowercase, single spaces).
type Param struct{ Key, Value string }

// Section is one [name] block and its parameters in file order.
type Section struct {
	Name   string
	Params []Param
}

// Sections lists every section other than [global], in file order.
func Sections(text string) []Section {
	var out []Section
	cur := -1
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if name, ok := sectionName(t); ok {
			cur = -1
			if !strings.EqualFold(name, "global") {
				out = append(out, Section{Name: name})
				cur = len(out) - 1
			}
			continue
		}
		if cur < 0 || isComment(t) {
			continue
		}
		if k, v, ok := keyValue(t); ok {
			out[cur].Params = append(out[cur].Params, Param{Key: k, Value: v})
		}
	}
	return out
}

// RenameSection changes the header of section old to new, keeping its body.
func RenameSection(text, old, new string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if name, ok := sectionName(strings.TrimSpace(line)); ok && strings.EqualFold(name, old) {
			indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
			lines[i] = indent + "[" + new + "]"
		}
	}
	return strings.Join(lines, "\n")
}

// RemoveSection drops the [name] header and every line up to the next
// section header. Other sections are untouched.
func RemoveSection(text, name string) string {
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	skipping := false
	for _, line := range lines {
		if n, ok := sectionName(strings.TrimSpace(line)); ok {
			skipping = strings.EqualFold(n, name)
		}
		if !skipping {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}
