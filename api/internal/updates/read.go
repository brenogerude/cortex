package updates

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"cortex/api/internal/types"
)

const (
	historyFile = "/var/log/apt/history.log"
	runsShown   = 12
)

// simulation is a parsed apt-get -s run.
type simulation struct {
	packages       []types.UpdatePackage
	added, removed []string
	phased, kept   []string
}

var (
	// Inst libc6 [2.41-12] (2.41-12+deb13u6 Debian-Security:13/stable-security [arm64])
	instRe = regexp.MustCompile(`^Inst (\S+) (?:\[([^\]]+)\] )?\((\S+) (.*?) ?\[[^\]]*\]\)`)
	nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]*(:[a-z0-9]+)?$`)
)

func parseSim(out string) simulation {
	s := simulation{packages: []types.UpdatePackage{}, added: []string{}, removed: []string{}}
	var list *[]string
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "  ") && list != nil {
			*list = append(*list, strings.Fields(l)...)
			continue
		}
		list = nil
		switch {
		case strings.Contains(l, "deferred due to phasing"):
			list = &s.phased
		case strings.Contains(l, "have been kept back"):
			list = &s.kept
		case strings.HasPrefix(l, "Remv "):
			s.removed = append(s.removed, strings.Fields(l)[1])
		}
		m := instRe.FindStringSubmatch(l)
		if m == nil || !nameRe.MatchString(m[1]) {
			continue
		}
		if m[2] == "" {
			s.added = append(s.added, m[1])
			continue
		}
		p := types.UpdatePackage{Name: m[1], From: m[2], To: m[3], Interrupts: interrupts(m[1])}
		p.Source, p.Security = origin(m[4])
		s.packages = append(s.packages, p)
	}
	return s
}

// origin reads "Ubuntu:24.04/noble-updates, Ubuntu:24.04/noble-security": who
// publishes the package, and whether a security archive carries it.
func origin(text string) (string, bool) {
	name, security := "", false
	for _, o := range strings.Split(text, ", ") {
		who, suite, _ := strings.Cut(o, ":")
		if name == "" {
			name = strings.TrimSuffix(who, "-Security")
		}
		security = security || strings.HasSuffix(suite, "-security")
	}
	return name, security
}

var (
	// The kernel and what the machine loads with it. linux-libc-dev and the
	// like are plain files.
	machineRe   = regexp.MustCompile(`^(linux-(image|headers|modules|generic|virtual|lowlatency|raspi|rockchip|oem|aws|azure|gcp|firmware)|firmware-|(intel|amd64)-microcode|u-boot|raspi-firmware|dbus(-daemon|-broker)?(:|$))`)
	containerRe = regexp.MustCompile(`^(docker-ce|docker\.io|containerd|containerd\.io|runc)(:|$)`)
	sharesRe    = regexp.MustCompile(`^samba(:|$)`)
)

func interrupts(name string) string {
	switch {
	case machineRe.MatchString(name):
		return "machine"
	case containerRe.MatchString(name):
		return "containers"
	case sharesRe.MatchString(name):
		return "shares"
	}
	return ""
}

// staleSh lists the processes running a program or library that has been
// replaced: "<cgroup>" per line. Only the system's own folders count; a
// container's processes are sorted out by their cgroup.
const staleSh = `cd /proc || exit 1
for p in [0-9]*; do
  x=$(readlink "$p/exe" 2>/dev/null) || continue
  case "$x" in /usr/*" (deleted)"|/opt/*" (deleted)") ;; *) grep -qE ' r-xp .* /(usr|lib|lib64|opt)/[^ ]* \(deleted\)$' "$p/maps" 2>/dev/null || continue ;; esac
  sed -n 's/^0:://p' "$p/cgroup" 2>/dev/null
done | sort -u`

var userSliceRe = regexp.MustCompile(`^/user\.slice/user-(\d+)\.slice`)

// staleUnits turns those cgroups into services.
func staleUnits(out string) []types.StaleService {
	list := []types.StaleService{}
	seen := map[string]bool{}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		unit := ""
		switch {
		case userSliceRe.MatchString(l):
			unit = "user.slice"
		case l == "/init.scope":
			unit = "init.scope"
		case strings.HasPrefix(l, "/system.slice/"):
			// The service may keep its processes in groups below its own.
			for _, part := range strings.Split(l, "/") {
				if strings.HasSuffix(part, ".service") {
					unit = part
					break
				}
			}
		}
		if unit == "" || seen[unit] || unit == "cortex-updates.service" {
			continue
		}
		seen[unit] = true
		kind, why := restartKind(unit)
		list = append(list, types.StaleService{Unit: unit, Restart: kind, Why: why})
	}
	order := []string{"safe", "careful", "machine", "session"}
	slices.SortStableFunc(list, func(a, b types.StaleService) int {
		if d := slices.Index(order, a.Restart) - slices.Index(order, b.Restart); d != 0 {
			return d
		}
		return strings.Compare(a.Unit, b.Unit)
	})
	return list
}

func restartKind(unit string) (kind, why string) {
	name := strings.TrimSuffix(unit, ".service")
	name, _, _ = strings.Cut(name, "@")
	switch name {
	case "user.slice":
		return "session", "Programs of someone signed in. They are renewed when that person signs out."
	case "dbus", "dbus-broker", "systemd-logind":
		return "machine", "Too much of the system hangs on it: it is renewed when the machine restarts."
	case "docker", "containerd":
		return "careful", "Every container stops and starts again."
	case "smbd", "samba-ad-dc":
		return "careful", "Whoever has a shared folder open is disconnected for a moment."
	case "nfs-mountd", "nfs-server":
		return "careful", "Whoever uses a folder of this machine waits for a moment."
	case "tailscaled", "cloudflared", "openvpn", "openvpn-client", "openvpn-server", "wg-quick":
		return "careful", "Whoever reaches this machine through it is cut off for a moment."
	case "gdm", "gdm3", "sddm", "lightdm":
		return "careful", "The desktop of this machine closes, with everything open on it."
	case "systemd-networkd", "NetworkManager", "networking", "wpa_supplicant":
		return "careful", "The network of this machine may drop for a moment."
	case "getty", "serial-getty":
		return "careful", "Whoever is signed in at the machine's own screen is signed out."
	case "cortex-core":
		return "careful", "This page goes away for a few seconds."
	case "cortex-networkd", "cortex-storaged", "cortex-containersd":
		return "careful", "Its pages in Cortex pause for a few seconds."
	}
	return "safe", ""
}

// newerKernel is the newest installed kernel of the running one's kind
// (amd64, rockchip), when it is not the running one.
func newerKernel(running, boot string) string {
	kind := running[strings.LastIndexByte(running, '-')+1:]
	best := running
	for _, f := range strings.Fields(boot) {
		v, ok := strings.CutPrefix(f, "vmlinuz-")
		if ok && strings.HasSuffix(v, "-"+kind) && compareVersions(v, best) > 0 {
			best = v
		}
	}
	if best == running {
		return ""
	}
	return best
}

var partRe = regexp.MustCompile(`\d+|\D+`)

// compareVersions compares number by number: 6.1.10 is after 6.1.9.
func compareVersions(a, b string) int {
	x, y := partRe.FindAllString(a, -1), partRe.FindAllString(b, -1)
	for i := 0; i < len(x) && i < len(y); i++ {
		n, e1 := strconv.Atoi(x[i])
		m, e2 := strconv.Atoi(y[i])
		if e1 == nil && e2 == nil && n != m {
			return n - m
		}
		if c := strings.Compare(x[i], y[i]); (e1 != nil || e2 != nil) && c != 0 {
			return c
		}
	}
	return len(x) - len(y)
}

// parseHistory reads apt's own log, newest run first.
func parseHistory(text string, loc *time.Location) []types.UpdateRun {
	runs := []types.UpdateRun{}
	for _, block := range strings.Split(text, "\n\n") {
		r := types.UpdateRun{By: "terminal", Updated: []string{}, Added: []string{}, Removed: []string{}}
		for _, l := range strings.Split(block, "\n") {
			k, v, _ := strings.Cut(l, ": ")
			switch k {
			case "Start-Date":
				if t, err := time.ParseInLocation("2006-01-02  15:04:05", v, loc); err == nil {
					r.When = t.UTC().Format(time.RFC3339)
				}
			case "Commandline":
				switch {
				case strings.Contains(v, "unattended-upgrade") && !strings.Contains(v, "install"):
					r.By = "automatic"
				case strings.Contains(v, "DPkg::Lock::Timeout="):
					r.By = "cortex"
				}
			case "Upgrade":
				r.Updated = historyNames(v)
			case "Install":
				r.Added = historyNames(v)
			case "Remove", "Purge":
				r.Removed = append(r.Removed, historyNames(v)...)
			case "End-Date":
				r.Finished = true
			}
		}
		if r.When != "" && len(r.Updated)+len(r.Added)+len(r.Removed) > 0 {
			runs = append(runs, r)
		}
	}
	slices.Reverse(runs)
	return runs
}

// historyNames reads "libc6:arm64 (2.41-12, 2.41-12+deb13u6), tzdata:all (...)".
func historyNames(v string) []string {
	names := []string{}
	for _, p := range strings.Split(v, "), ") {
		n, _, _ := strings.Cut(p, " ")
		n, _, _ = strings.Cut(n, ":")
		if n != "" {
			names = append(names, n)
		}
	}
	return names
}

func (s *Service) runs() []types.UpdateRun {
	var text string
	// Last month's log first; it may not be there.
	if b, err := s.d.ReadFile(historyFile + ".1.gz"); err == nil {
		if z, err := gzip.NewReader(bytes.NewReader(b)); err == nil {
			old, _ := io.ReadAll(io.LimitReader(z, 8<<20))
			text = string(old) + "\n\n"
		}
	}
	if b, err := s.d.ReadFile(historyFile); err == nil {
		text += string(b)
	}
	return parseHistory(text, s.d.Now().Location())
}

// timesSh prints when the package lists last changed, in seconds.
const timesSh = `stat -c %Y /var/lib/apt/lists /var/lib/apt/lists/partial /var/lib/apt/periodic/update-success-stamp 2>/dev/null | sort -n | tail -1`

func (s *Service) read(ctx context.Context) (types.UpdatesData, error) {
	d := types.UpdatesData{Kept: []types.KeptPackage{}}
	out, err := s.d.Run(ctx, []string{"env", "LC_ALL=C", "apt-get", "-s", "dist-upgrade"})
	if err != nil {
		return d, errors.New("could not read the updates: " + aptError(out, err))
	}
	sim := parseSim(out)
	d.Packages = sim.packages
	slices.SortFunc(d.Packages, func(a, b types.UpdatePackage) int {
		if a.Security != b.Security {
			if a.Security {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})

	held, err := s.d.Run(ctx, []string{"apt-mark", "showhold"})
	if err != nil {
		return d, errors.New("could not read the held packages: " + aptError(held, err))
	}
	holds := strings.Fields(held)
	for _, n := range holds {
		d.Kept = append(d.Kept, types.KeptPackage{Name: n, Reason: "held"})
	}
	for _, n := range sim.phased {
		d.Kept = append(d.Kept, types.KeptPackage{Name: n, Reason: "phased"})
	}
	for _, n := range sim.kept {
		if !slices.Contains(holds, n) && !slices.Contains(sim.phased, n) {
			d.Kept = append(d.Kept, types.KeptPackage{Name: n, Reason: "kept"})
		}
	}

	stale, err := s.d.Run(ctx, []string{"sh", "-c", staleSh})
	if err != nil {
		return d, errors.New("could not read the running programs: " + aptError(stale, err))
	}
	d.Services = staleUnits(stale)

	d.Restart = types.UpdatesRestart{Packages: []string{}}
	if k, err := s.d.Run(ctx, []string{"uname", "-r"}); err == nil {
		d.Restart.Kernel = strings.TrimSpace(k)
		if boot, err := s.d.Run(ctx, []string{"ls", "/boot"}); err == nil {
			d.Restart.NewKernel = newerKernel(d.Restart.Kernel, boot)
		}
	}
	if _, err := s.d.ReadFile("/run/reboot-required"); err == nil {
		d.Restart.Needed = true
		b, _ := s.d.ReadFile("/run/reboot-required.pkgs")
		d.Restart.Packages = slices.Compact(slices.Sorted(slices.Values(strings.Fields(string(b)))))
		if d.Restart.Packages == nil {
			d.Restart.Packages = []string{}
		}
	}
	d.Restart.Needed = d.Restart.Needed || d.Restart.NewKernel != "" ||
		slices.ContainsFunc(d.Services, func(x types.StaleService) bool { return x.Restart == "machine" })

	if o, err := s.d.Run(ctx, []string{"sh", "-c", timesSh}); err == nil {
		if n, err := strconv.ParseInt(strings.TrimSpace(o), 10, 64); err == nil {
			d.Checked = time.Unix(n, 0).UTC().Format(time.RFC3339)
		}
	}
	if j := s.currentJob(); j != nil && j.State == "ok" && j.Action != "restart" && j.Finished > d.Checked {
		d.Checked = j.Finished // nothing new leaves the files as they were
	}
	if b, err := s.d.ReadFile("/etc/os-release"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(l, "PRETTY_NAME="); ok {
				d.System = strings.Trim(v, `"`)
			}
		}
	}
	if d.Auto, err = s.readAuto(ctx); err != nil {
		return d, err
	}
	d.Runs = s.runs()
	if len(d.Runs) > runsShown {
		d.Runs = d.Runs[:runsShown]
	}
	return d, nil
}
