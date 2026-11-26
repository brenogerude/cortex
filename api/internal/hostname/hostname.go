// internal/hostname/hostname.go - renaming the machine an instance runs on:
// the kernel's and systemd's hostname (hostnamectl), the 127.0.1.1 line of
// the hosts file (sudo resolves the name there), and avahi's <host>.local
// when avahi's config names no other host. A core feature: every instance
// renames itself, whatever modules it serves.
package hostname

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"regexp"
	"strings"

	"cortex/api/lib/netcfg"
	"cortex/api/lib/privfs"
	"cortex/api/lib/sudo"
)

// NameRe is a valid hostname: lowercase letters, digits and dashes, up to 63.
var NameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

const avahiUnit = "avahi-daemon"

// Renamer renames this machine. Zero fields take the real host primitives.
type Renamer struct {
	Run       func(ctx context.Context, argv []string) (string, error) // as root
	ReadFile  func(string) ([]byte, error)
	WriteFile func(string, []byte, os.FileMode) error
	Hostname  func() (string, error)
	HostsFile string // /etc/hosts
	AvahiConf string // /etc/avahi/avahi-daemon.conf
}

func (r *Renamer) defaults() {
	if r.Run == nil {
		r.Run = runRoot
	}
	if r.ReadFile == nil {
		r.ReadFile = os.ReadFile
	}
	if r.WriteFile == nil {
		r.WriteFile = privfs.WriteFileAtomic
	}
	if r.Hostname == nil {
		r.Hostname = os.Hostname
	}
	if r.HostsFile == "" {
		r.HostsFile = "/etc/hosts"
	}
	if r.AvahiConf == "" {
		r.AvahiConf = "/etc/avahi/avahi-daemon.conf"
	}
}

// Set renames this machine to name (trimmed, lowercased).
func (r *Renamer) Set(ctx context.Context, name string) error {
	r.defaults()
	name = strings.ToLower(strings.TrimSpace(name))
	if !NameRe.MatchString(name) {
		return fmt.Errorf("%q is not a valid hostname: lowercase letters, digits and dashes, up to 63", name)
	}
	old, _ := r.Hostname()
	if strings.EqualFold(old, name) {
		return nil
	}
	if out, err := r.Run(ctx, []string{"hostnamectl", "set-hostname", name}); err != nil {
		return fmt.Errorf("hostnamectl set-hostname: %s", firstLine(out, err))
	}
	if b, err := r.ReadFile(r.HostsFile); err == nil {
		if next := renameHosts(string(b), old, name); next != string(b) {
			if err := r.WriteFile(r.HostsFile, []byte(next), 0o644); err != nil {
				log.Printf("hostname: rename in %s: %v", r.HostsFile, err)
			}
		}
	}
	// avahi announces the system hostname unless its config names another.
	custom := ""
	if b, err := r.ReadFile(r.AvahiConf); err == nil {
		custom = netcfg.IniValue(string(b), "server", "host-name")
	}
	if custom == "" {
		if out, err := r.Run(ctx, []string{"systemctl", "is-active", avahiUnit}); err == nil && strings.TrimSpace(out) == "active" {
			if out, err := r.Run(ctx, []string{"systemctl", "restart", avahiUnit}); err != nil {
				log.Printf("hostname: restart %s after rename: %s", avahiUnit, firstLine(out, err))
			}
		}
	}
	log.Printf("hostname: %s -> %s", old, name)
	return nil
}

// runRoot runs argv as root: directly when this process is root (a joined
// node's core), through sudo -n otherwise (the master's core).
func runRoot(ctx context.Context, argv []string) (string, error) {
	if os.Geteuid() != 0 {
		argv = append([]string{"sudo", "-n"}, argv...)
	}
	out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput()
	text := sudo.Clean(out)
	if err != nil {
		return text, fmt.Errorf("%s: %w", strings.Join(argv, " "), err)
	}
	return text, nil
}

func firstLine(out string, err error) string {
	if l, _, _ := strings.Cut(strings.TrimSpace(out), "\n"); l != "" {
		return l
	}
	return err.Error()
}

// renameHosts swaps the old hostname for the new one on every line of a
// hosts file that names it, and adds the 127.0.1.1 line when none names the
// new one afterwards. Comments and other names are kept as they are.
func renameHosts(text, old, name string) string {
	lines := strings.Split(text, "\n")
	found := false
	for i, line := range lines {
		body, comment, hasComment := strings.Cut(line, "#")
		f := strings.Fields(body)
		changed := false
		for j := 1; j < len(f); j++ {
			if old != "" && strings.EqualFold(f[j], old) {
				f[j], changed = name, true
			}
			if strings.EqualFold(f[j], name) {
				found = true
			}
		}
		if changed {
			lines[i] = strings.Join(f, "\t")
			if hasComment {
				lines[i] += " #" + comment
			}
		}
	}
	out := strings.Join(lines, "\n")
	if !found {
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		out += fmt.Sprintf("127.0.1.1\t%s # added by Cortex (sudo resolves the hostname here)\n", name)
	}
	return out
}
