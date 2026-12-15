// internal/services/fake.go - an in-memory systemctl for the dev loop
// (SYSTEM_MOCK=1) and the tests. It answers the argv lib/systemd builds and
// keeps unit state in memory; unit files are real files in a temp UnitDir, so
// create and delete run the same code as on the server.
package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// FakeUnit is one unit the fake systemctl knows.
type FakeUnit struct {
	Desc     string
	Active   bool
	UnitFile string // enabled, disabled, static, masked
	Failed   bool
}

// FakeSystemctl emulates the systemctl subcommands the service runs.
type FakeSystemctl struct {
	mu      sync.Mutex
	UnitDir string
	Units   map[string]*FakeUnit
	Calls   [][]string
	FailOn  map[string]string // "verb name" -> error output
}

// NewFakeSystemctl seeds a plausible server: Samba, SSH, cron, Cortex, a few
// package units, and a disabled admin unit in unitDir.
func NewFakeSystemctl(unitDir string) *FakeSystemctl {
	f := &FakeSystemctl{UnitDir: unitDir, FailOn: map[string]string{}, Units: map[string]*FakeUnit{
		"cortex-core":        {Desc: "Cortex core", Active: true, UnitFile: "enabled"},
		"cortex-containersd": {Desc: "Cortex containers daemon", Active: true, UnitFile: "enabled"},
		"cortex-networkd":    {Desc: "Cortex network daemon", Active: true, UnitFile: "enabled"},
		"cortex-storaged":    {Desc: "Cortex storage daemon", Active: true, UnitFile: "enabled"},
		"ssh":                {Desc: "OpenBSD Secure Shell server", Active: true, UnitFile: "enabled"},
		"cron":               {Desc: "Regular background program processing daemon", Active: true, UnitFile: "enabled"},
		"smbd":               {Desc: "Samba SMB Daemon", Active: true, UnitFile: "enabled"},
		"nmbd":               {Desc: "Samba NMB Daemon", Active: false, UnitFile: "disabled"},
		"smartmontools":      {Desc: "Self Monitoring and Reporting Technology (SMART) Daemon", Active: true, UnitFile: "enabled"},
		"docker":             {Desc: "Docker Application Container Engine", Active: true, UnitFile: "enabled"},
		"tailscaled":         {Desc: "Tailscale node agent", Active: true, UnitFile: "enabled"},
		"systemd-journald":   {Desc: "Journal Service", Active: true, UnitFile: "static"},
		"apt-daily":          {Desc: "Daily apt download activities", Active: false, UnitFile: "static"},
		"getty@":             {Desc: "Getty on %I", Active: false, UnitFile: "enabled"},
		"bluetooth":          {Desc: "Bluetooth service", Active: false, UnitFile: "disabled", Failed: true},
	}}
	_ = os.MkdirAll(unitDir, 0o755)
	backup := filepath.Join(unitDir, "photo-sync.service")
	if _, err := os.Stat(backup); errors.Is(err, os.ErrNotExist) {
		_ = os.WriteFile(backup, []byte("[Unit]\nDescription=Photo library sync\n\n[Service]\nExecStart=/usr/local/bin/photo-sync\n\n[Install]\nWantedBy=multi-user.target\n"), 0o644)
	}
	f.reload()
	return f
}

var descRe = regexp.MustCompile(`(?m)^Description=(.*)$`)

// reload mirrors daemon-reload: unit files in UnitDir appear, removed ones go.
func (f *FakeSystemctl) reload() {
	seen := map[string]bool{}
	ents, _ := os.ReadDir(f.UnitDir)
	for _, e := range ents {
		name, ok := strings.CutSuffix(e.Name(), ".service")
		if !ok || !e.Type().IsRegular() {
			continue
		}
		seen[name] = true
		if _, known := f.Units[name]; !known {
			b, _ := os.ReadFile(filepath.Join(f.UnitDir, e.Name()))
			desc := name
			if m := descRe.FindSubmatch(b); m != nil {
				desc = string(m[1])
			}
			f.Units[name] = &FakeUnit{Desc: desc, UnitFile: "disabled"}
		}
	}
	for name := range f.Units {
		if _, err := os.Lstat(filepath.Join(f.UnitDir, name+".service")); errors.Is(err, os.ErrNotExist) && f.isCustom(name) && !seen[name] {
			delete(f.Units, name)
		}
	}
}

// isCustom marks units that only exist because of a file in UnitDir: in the
// seed they are the ones not listed by NewFakeSystemctl's literal.
func (f *FakeSystemctl) isCustom(name string) bool {
	switch name {
	case "cortex-core", "cortex-containersd", "cortex-networkd", "cortex-storaged", "ssh", "cron", "smbd", "nmbd", "smartmontools", "docker", "tailscaled", "systemd-journald", "apt-daily", "getty@", "bluetooth":
		return false
	}
	return true
}

// Run answers one argv.
func (f *FakeSystemctl) Run(_ context.Context, argv []string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, append([]string(nil), argv...))
	if len(argv) < 2 || argv[0] != "systemctl" {
		return "", fmt.Errorf("fake systemctl: unexpected %v", argv)
	}
	verb := argv[1]
	name := strings.TrimSuffix(argv[len(argv)-1], ".service")
	if out, ok := f.FailOn[verb+" "+name]; ok {
		return out, errors.New("exit status 1")
	}
	switch verb {
	case "list-units":
		type row struct {
			Unit        string `json:"unit"`
			Load        string `json:"load"`
			Active      string `json:"active"`
			Sub         string `json:"sub"`
			Description string `json:"description"`
		}
		rows := []row{{Unit: "acct.service", Load: "not-found", Active: "inactive", Sub: "dead", Description: "acct.service"}}
		for _, n := range f.names() {
			u := f.Units[n]
			if strings.HasSuffix(n, "@") || (!u.Active && !u.Failed && u.UnitFile == "disabled") {
				continue // templates and idle disabled units are not loaded
			}
			r := row{Unit: n + ".service", Load: "loaded", Active: "inactive", Sub: "dead", Description: u.Desc}
			if u.Active {
				r.Active, r.Sub = "active", "running"
			} else if u.Failed {
				r.Active, r.Sub = "failed", "failed"
			}
			rows = append(rows, r)
		}
		b, _ := json.Marshal(rows)
		return string(b), nil
	case "list-unit-files":
		type row struct {
			UnitFile string `json:"unit_file"`
			State    string `json:"state"`
		}
		rows := []row{}
		for _, n := range f.names() {
			rows = append(rows, row{UnitFile: n + ".service", State: f.Units[n].UnitFile})
		}
		b, _ := json.Marshal(rows)
		return string(b), nil
	case "daemon-reload":
		f.reload()
		return "", nil
	case "reset-failed":
		return "", nil
	}
	u, ok := f.Units[name]
	if !ok {
		return fmt.Sprintf("Unit %s.service not found.", name), errors.New("exit status 5")
	}
	switch verb {
	case "start", "restart":
		u.Active, u.Failed = true, false
		return "", nil
	case "stop":
		u.Active = false
		return "", nil
	case "enable", "disable":
		if u.UnitFile == "static" {
			return "The unit files have no installation config (WantedBy=, RequiredBy=, ...).", errors.New("exit status 1")
		}
		u.UnitFile = verb + "d"
		return "", nil
	case "status":
		state := "inactive (dead)"
		if u.Active {
			state = "active (running)"
		}
		out := fmt.Sprintf("* %s.service - %s\n     Loaded: loaded; %s\n     Active: %s\n\nNov 15 16:00:00 nas systemd[1]: Started %s.service - %s.", name, u.Desc, u.UnitFile, state, name, u.Desc)
		if !u.Active {
			return out, errors.New("exit status 3")
		}
		return out, nil
	case "cat":
		path := filepath.Join(f.UnitDir, name+".service")
		if b, err := os.ReadFile(path); err == nil {
			return "# " + path + "\n" + string(b), nil
		}
		return fmt.Sprintf("# /usr/lib/systemd/system/%s.service\n[Unit]\nDescription=%s\n", name, u.Desc), nil
	}
	return "", fmt.Errorf("fake systemctl: unexpected %v", argv)
}

func (f *FakeSystemctl) names() []string {
	out := make([]string, 0, len(f.Units))
	for n := range f.Units {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
