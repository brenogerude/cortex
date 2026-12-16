package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"cortex/api/internal/types"
)

// Automatic updates are the system's own: unattended-upgrades, started by
// apt-daily-upgrade.timer. Cortex writes one file of settings, read after
// every other, and the hour. It goes on working without Cortex, but for the
// services, which Cortex restarts once a run ends.
const (
	autoPackage = "unattended-upgrades"
	autoConf    = "/etc/apt/apt.conf.d/99cortex-updates"
	autoMark    = "// cortex: "
	timerDir    = "/etc/systemd/system/apt-daily-upgrade.timer.d"
	timerConf   = timerDir + "/cortex.conf"
	timerStamp  = "/var/lib/systemd/timers/stamp-apt-daily-upgrade.timer"
	nrDir       = "/etc/needrestart/conf.d"
	nrConf      = nrDir + "/cortex.conf"
	autoEvery   = 10 * time.Minute
)

func autoDefaults() types.AutoSettings {
	return types.AutoSettings{Scope: "security", At: "04:00", Kernel: true, Services: true, RestartAt: "04:30"}
}

// origins are the repositories of each scope. A name that does not exist on
// this system matches nothing, so one list serves Debian and Ubuntu.
var origins = map[string][]string{
	"security": {
		"origin=Debian,codename=${distro_codename},label=Debian-Security",
		"origin=Debian,codename=${distro_codename}-security,label=Debian-Security",
		"origin=Ubuntu,archive=${distro_codename}-security",
		"origin=UbuntuESM", "origin=UbuntuESMApps",
	},
	"system": {"origin=Debian", "origin=Ubuntu", "origin=UbuntuESM", "origin=UbuntuESMApps"},
	"all":    {"origin=*"},
}

func renderAuto(a types.AutoSettings) (string, error) {
	mark, err := json.Marshal(a)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "// Written by Cortex (Updates page); edits here are overwritten.\n%s%s\n", autoMark, mark)
	if !a.On {
		b.WriteString("APT::Periodic::Unattended-Upgrade \"0\";\n")
		return b.String(), nil
	}
	b.WriteString(`APT::Periodic::Enable "1";
APT::Periodic::Update-Package-Lists "1";
APT::Periodic::Unattended-Upgrade "1";
#clear Unattended-Upgrade::Allowed-Origins;
#clear Unattended-Upgrade::Origins-Pattern;
#clear Unattended-Upgrade::Package-Blacklist;
Unattended-Upgrade::Origins-Pattern {
`)
	for _, o := range origins[a.Scope] {
		fmt.Fprintf(&b, "  %q;\n", o)
	}
	b.WriteString("};\n")
	if !a.Kernel {
		b.WriteString("Unattended-Upgrade::Package-Blacklist { \"linux-(?!libc-dev|base|tools)\"; };\n")
	}
	fmt.Fprintf(&b, "Unattended-Upgrade::Automatic-Reboot \"%t\";\n", a.Restart)
	fmt.Fprintf(&b, "Unattended-Upgrade::Automatic-Reboot-WithUsers \"true\";\n")
	fmt.Fprintf(&b, "Unattended-Upgrade::Automatic-Reboot-Time %q;\n", a.RestartAt)
	return b.String(), nil
}

// nextSh prints when the timer runs next, in seconds: systemctl only says it
// as words.
const nextSh = `export LC_ALL=C; t=$(systemctl show apt-daily-upgrade.timer -p NextElapseUSecRealtime --value); case "$t" in *[0-9]*) date -d "$t" +%s ;; esac`

// savedAuto is what Cortex last wrote; false when it never did.
func (s *Service) savedAuto() (types.AutoSettings, bool) {
	a := autoDefaults()
	b, err := s.d.ReadFile(autoConf)
	if err != nil {
		return a, false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, autoMark); ok && json.Unmarshal([]byte(v), &a) == nil {
			return a, true
		}
	}
	return autoDefaults(), false
}

func (s *Service) readAuto(ctx context.Context) (types.AutoUpdates, error) {
	a := types.AutoUpdates{}
	a.Set, a.Managed = s.savedAuto()
	st, _ := s.d.Run(ctx, []string{"dpkg-query", "-W", "-f=${db:Status-Abbrev}", autoPackage})
	a.Installed = strings.HasPrefix(st, "ii")
	conf, err := s.d.Run(ctx, []string{"apt-config", "dump", "--format", "%f=%v%n"})
	if err != nil {
		return a, errors.New("could not read apt's settings: " + aptError(conf, err))
	}
	// What is in force, whoever set it.
	set := map[string]string{}
	for _, l := range strings.Split(conf, "\n") {
		k, v, _ := strings.Cut(l, "=")
		set[k] = v
	}
	on := func(k string) bool { v := set[k]; return v != "" && v != "0" }
	a.Set.On = a.Installed && on("APT::Periodic::Unattended-Upgrade") && set["APT::Periodic::Enable"] != "0"
	if a.Set.On && !a.Managed {
		a.Set.Restart = set["Unattended-Upgrade::Automatic-Reboot"] == "true"
		a.Set.Services = false
	}
	if a.Set.On {
		o, _ := s.d.Run(ctx, []string{"sh", "-c", nextSh})
		if n, err := strconv.ParseInt(strings.TrimSpace(o), 10, 64); err == nil && n > 0 {
			a.Next = time.Unix(n, 0).UTC().Format(time.RFC3339)
		}
	}
	return a, nil
}

func (s *Service) writeAuto(ctx context.Context, a types.AutoSettings) error {
	text, err := renderAuto(a)
	if err != nil {
		return err
	}
	run := func(argv ...string) error {
		if o, err := s.d.Run(ctx, argv); err != nil {
			return errors.New(argv[0] + ": " + aptError(o, err))
		}
		return nil
	}
	if err := s.markHandled(s.d.Now()); err != nil {
		return err
	}
	if err := s.d.WriteFile(autoConf, []byte(text), 0o644); err != nil {
		return err
	}
	// needrestart, where installed, restarts services after every apt run on
	// its own terms; while this is on, the choice made here rules.
	_, nrErr := s.d.Run(ctx, []string{"test", "-d", nrDir})
	if !a.On {
		for _, f := range []string{timerConf, nrConf} {
			if err := s.d.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		if err := run("systemctl", "daemon-reload"); err != nil {
			return err
		}
		return run("systemctl", "try-restart", "apt-daily-upgrade.timer")
	}
	if nrErr == nil {
		if err := s.d.WriteFile(nrConf, []byte("# Written by Cortex (Updates page).\n$nrconf{restart} = 'l';\n"), 0o644); err != nil {
			return err
		}
	}
	if err := run("mkdir", "-p", timerDir); err != nil {
		return err
	}
	timer := "# Written by Cortex (Updates page).\n[Timer]\nOnCalendar=\nOnCalendar=*-*-* " + a.At + "\nRandomizedDelaySec=0\n"
	if err := s.d.WriteFile(timerConf, []byte(timer), 0o644); err != nil {
		return err
	}
	if err := run("systemctl", "daemon-reload"); err != nil {
		return err
	}
	// The timer makes up for a missed hour: without this, an hour already past
	// today would start an update right now.
	if err := run("touch", timerStamp); err != nil {
		return err
	}
	if err := run("systemctl", "enable", "apt-daily.timer", "apt-daily-upgrade.timer"); err != nil {
		return err
	}
	return run("systemctl", "restart", "apt-daily.timer", "apt-daily-upgrade.timer")
}

// markHandled keeps until when automatic runs have had their services seen to.
func (s *Service) markHandled(t time.Time) error {
	if err := os.MkdirAll(s.d.Dir, 0o750); err != nil {
		return err
	}
	return os.WriteFile(s.path("handled"), []byte(t.UTC().Format(time.RFC3339)), 0o640)
}

// Watch restarts services after the automatic runs, until ctx ends.
func (s *Service) Watch(ctx context.Context) {
	t := time.NewTicker(autoEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.AfterAuto(ctx); err != nil {
				log.Printf("updates: restart services after an automatic update: %v", err)
			}
		}
	}
}

// AfterAuto restarts what an automatic run left on old files, when chosen
// and only what interrupts nobody. Each run is seen to once.
func (s *Service) AfterAuto(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.savedAuto()
	if !ok || !a.On || !a.Services {
		return nil
	}
	runs := s.runs()
	i := 0
	for i < len(runs) && runs[i].By != "automatic" {
		i++
	}
	if i == len(runs) {
		return nil
	}
	b, err := os.ReadFile(s.path("handled"))
	if errors.Is(err, os.ErrNotExist) {
		return s.markHandled(s.d.Now())
	}
	if err != nil || runs[i].When <= string(b) || !runs[i].Finished {
		return err
	}
	// A run updates in several steps; wait for the last.
	if o, _ := s.d.Run(ctx, []string{"systemctl", "show", "-p", "ActiveState", "--value", "apt-daily-upgrade.service"}); strings.TrimSpace(o) == "activating" {
		return nil
	}
	if j := s.currentJob(); j != nil && j.State == "running" {
		return nil
	}
	out, err := s.d.Run(ctx, []string{"sh", "-c", staleSh})
	if err != nil {
		return errors.New(aptError(out, err))
	}
	var units []string
	for _, u := range staleUnits(out) {
		if u.Restart == "safe" {
			units = append(units, u.Unit)
		}
	}
	if err := s.markHandled(s.d.Now()); err != nil || len(units) == 0 {
		return err
	}
	return s.startRestart(ctx, units)
}
