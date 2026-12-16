// internal/sysdeps/sysdeps.go - the Dependencies page. A fixed catalog of the
// OS packages Cortex relies on, their dpkg state, and installing them with
// apt-get. Only catalog ids come in from the API; package names and every
// argv word are hardcoded here, so a request cannot reach apt with its own
// text. One apt job runs at a time, in the background, with its output kept
// for the page to poll.
package sysdeps

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/sudo"
)

// Item is one catalog entry. Packages lists the packages that satisfy it,
// the first being the one apt installs. Uses maps each part of Cortex that
// relies on it ("core", or a module) to whether that part requires it.
// Reinstall is false where a reinstall would restart something people are
// using (Docker restarts every container, Samba drops SMB clients). Keep
// marks a package the system itself needs, never offered for uninstall.
type Item struct {
	ID, Name, Role, Note, Binary string
	Packages                     []string
	Uses                         map[string]bool
	Reinstall, Keep              bool
}

// Core is the part every instance runs; the others are modules.
const Core = "core"

// Leftover is the block of installed entries no part of this instance uses.
const Leftover = "leftover"

// Parts are the blocks of the page in display order: the core, then each
// module (containers has no daemon yet, so no instance runs it).
var Parts = []string{Core, "network", "storage", "containers"}

// Catalog is the page, in display order within each block.
var Catalog = []Item{
	{ID: "iproute2", Name: "iproute2", Binary: "ip", Packages: []string{"iproute2"}, Uses: map[string]bool{Core: true, "network": true}, Reinstall: true, Keep: true,
		Role: "ip: interfaces, addresses and routes for the port settings, and the per-device VPN rules and routing table of the gateway."},
	{ID: "systemd-networkd", Name: "systemd-networkd", Binary: "networkctl", Packages: []string{"systemd", "systemd-networkd"}, Uses: map[string]bool{Core: true, "network": true}, Keep: true,
		Role: "Applies the port settings, the LAN address, its DHCP server and the VPN: Cortex writes its files into /etc/systemd/network and reloads it.",
		Note: "Part of the systemd package on Debian and Ubuntu, so it is never reinstalled or removed from here. Debian ships it stopped (ifupdown runs the network); Cortex starts and enables it the first time it applies a network setting."},
	{ID: "smartmontools", Name: "smartmontools", Binary: "smartctl", Packages: []string{"smartmontools"}, Uses: map[string]bool{Core: true, "storage": true}, Reinstall: true,
		Role: "smartctl: disk health, temperatures and self-tests on the Disks page."},
	{ID: "hdparm", Name: "hdparm", Binary: "hdparm", Packages: []string{"hdparm"}, Uses: map[string]bool{Core: true, "storage": true}, Reinstall: true,
		Role: "Disk power state and spin-down timers."},
	{ID: "avahi-daemon", Name: "avahi-daemon", Binary: "avahi-daemon", Packages: []string{"avahi-daemon"}, Uses: map[string]bool{Core: false}, Reinstall: true,
		Role: "Announces this machine on the local network by its name (<hostname>.local), so it stays reachable when its address changes.",
		Note: "Cortex sets only its host-name; turn the name on in the Network page. Apple devices resolve .local on their own; Linux needs libnss-mdns."},
	{ID: "iptables", Name: "iptables", Binary: "iptables", Packages: []string{"iptables"}, Uses: map[string]bool{"network": true}, Reinstall: true,
		Role: "Firewall rules: NAT for the LAN, and Cortex's two LAN forwarding rules in Docker's DOCKER-USER chain so LAN devices get past Docker's DROP policy."},
	{ID: "nftables", Name: "nftables", Binary: "nft", Packages: []string{"nftables"}, Uses: map[string]bool{"network": false}, Reinstall: true,
		Role: "nft: the kernel packet filter that iptables writes into on this system (iptables-nft). Cortex keeps its per-device LAN traffic counters in its own nft table; without it the devices show no traffic. Also useful for inspecting the NAT and forward rules."},
	{ID: "usb-modeswitch", Name: "usb-modeswitch", Binary: "usb_modeswitch", Packages: []string{"usb-modeswitch"}, Uses: map[string]bool{"network": false}, Reinstall: true,
		Role: "Switches a USB Ethernet adapter that comes up as a driver CD-ROM into a network card, so it can be the LAN port.",
		Note: "Only needed when such an adapter shows up in CD-ROM mode: the Network page then says so and offers the switch."},
	{ID: "wireguard-tools", Name: "wireguard-tools", Binary: "wg", Packages: []string{"wireguard-tools"}, Uses: map[string]bool{"network": false}, Reinstall: true,
		Role: "wg show: tunnel handshakes and traffic for troubleshooting.",
		Note: "Not needed for the VPN itself: the kernel module carries the tunnel and systemd-networkd sets it up."},
	{ID: "dnsmasq", Name: "dnsmasq", Binary: "dnsmasq", Packages: []string{"dnsmasq-base", "dnsmasq"}, Uses: map[string]bool{"network": false}, Reinstall: true,
		Role: "DHCP and DNS for the LAN gateway: leases, reserved addresses and device names, as the alternative to systemd-networkd's built-in server.",
		Note: "Installs dnsmasq-base, the program only. Cortex runs it as its own cortex-dnsmasq service bound to the LAN address, so it never takes port 53 from the DNS container."},
	{ID: "bridge-utils", Name: "bridge-utils", Binary: "brctl", Packages: []string{"bridge-utils"}, Uses: map[string]bool{"network": false}, Reinstall: true,
		Role: "brctl: the classic tool for Ethernet bridges.",
		Note: "Legacy: ip link manages bridges, and the gateway uses routing with NAT, not a bridge."},
	{ID: "btrfs-progs", Name: "btrfs-progs", Binary: "btrfs", Packages: []string{"btrfs-progs"}, Uses: map[string]bool{"storage": true}, Reinstall: true,
		Role: "Creates and grows pools, takes snapshots and runs scrubs."},
	{ID: "openseachest", Name: "openSeaChest", Binary: "openSeaChest_Configure", Packages: []string{"openseachest"}, Uses: map[string]bool{"storage": false},
		Role: "Seagate drive settings: the SATA link speed cap on the Disks page (a drive whose link corrupts writes at 6 Gb/s behind some USB bridges)."},
	{ID: "samba", Name: "Samba", Binary: "smbd", Packages: []string{"samba"}, Uses: map[string]bool{"storage": true},
		Role: "Serves the shared folders to Windows, macOS and Linux clients.",
		Note: "Reinstalling restarts smbd and drops connected clients, so it is not offered here."},
	{ID: "docker", Name: "Docker", Binary: "docker", Packages: []string{"docker.io", "docker-ce"}, Uses: map[string]bool{"containers": true, "network": false},
		Role: "Runs containers. The gateway can route the VPN through a gluetun container, and hooks its LAN rules into Docker's firewall chains when Docker is there.",
		Note: "Reinstalling restarts every container, so it is not offered here."},
	{ID: "rsync", Name: "rsync", Binary: "rsync", Packages: []string{"rsync"}, Uses: map[string]bool{"containers": false}, Reinstall: true,
		Role: "Copies the folders and volumes of a stack that moves to another machine.",
		Note: "Both machines need it, and only when files are copied."},
}

// place is the block an entry lands in on an instance running the given
// parts, and whether that block requires it: the first part of Parts that
// uses it and runs here, else Leftover.
func place(it Item, running map[string]bool) (string, bool) {
	for _, p := range Parts {
		if req, uses := it.Uses[p]; uses && running[p] {
			// Required when any running part requires it.
			for q, r := range it.Uses {
				req = req || (r && running[q])
			}
			return p, req
		}
	}
	return Leftover, false
}

// ErrInvalid wraps a refused request; ErrBusy means a job is running.
var (
	ErrInvalid = errors.New("invalid")
	ErrBusy    = errors.New("an install is already running")
)

type invalidError struct{ msg string }

func (e invalidError) Error() string { return e.msg }
func (e invalidError) Unwrap() error { return ErrInvalid }

// Deps reach the host. Run returns combined output; Stream calls line for
// each output line as it arrives. LookPath finds a binary.
type Deps struct {
	Run      func(ctx context.Context, argv []string) (string, error)
	Stream   func(ctx context.Context, argv []string, line func(string)) error
	LookPath func(name string) (string, error)
	ReadFile func(path string) ([]byte, error)
	// Modules are the modules this instance runs (nil: none, the core only).
	Modules func() []string
	Now     func() time.Time
	Timeout time.Duration // whole job; 0 means 20 minutes
}

// Service is the page's backend.
type Service struct {
	d    Deps
	mu   sync.Mutex
	job  *types.DepsJob
	next int
	done chan struct{} // closed when the current job ends (tests wait on it)
}

// New fills the defaults.
func New(d Deps) *Service {
	if d.LookPath == nil {
		d.LookPath = exec.LookPath
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Timeout == 0 {
		d.Timeout = 20 * time.Minute
	}
	return &Service{d: d}
}

// logLimit keeps the job log to apt's last lines.
const logLimit = 400

// aptEnv makes apt-get non-interactive, keeps changed config files, and
// waits for unattended-upgrades instead of failing on its lock.
var aptEnv = []string{"env", "DEBIAN_FRONTEND=noninteractive", "apt-get", "-y", "-o", "DPkg::Lock::Timeout=180"}

// dpkgFormat is one line per known package: name, status letters, version.
const dpkgFormat = "${Package}\t${db:Status-Abbrev}\t${Version}\n"

type pkgState struct{ abbrev, version string }

// ParseDpkg reads dpkg-query -W output. Unknown packages print nothing on
// stdout and a complaint on stderr, which is skipped.
func ParseDpkg(out string) map[string]pkgState {
	m := map[string]pkgState{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Split(l, "\t")
		if len(f) != 3 || f[0] == "" {
			continue
		}
		name := strings.SplitN(f[0], ":", 2)[0] // drop an :arch suffix
		m[name] = pkgState{abbrev: strings.TrimSpace(f[1]), version: f[2]}
	}
	return m
}

// stateOf maps dpkg's status letters: "ii" is installed; any other status
// with the package wanted for install (first letter i) is broken; "rc" is
// removed with its config files left behind.
func stateOf(abbrev string) string {
	switch {
	case strings.HasPrefix(abbrev, "ii"):
		return "installed"
	case strings.HasPrefix(abbrev, "i") || strings.HasPrefix(abbrev, "h"):
		return "broken"
	case strings.HasPrefix(abbrev, "rc"):
		return "config"
	}
	return "missing"
}

// stateRank orders the states a package of an entry can be in: the entry
// takes its best one.
var stateRank = map[string]int{"missing": 0, "config": 1, "broken": 2, "installed": 3}

// running is the set of parts this instance runs: the core and its modules.
func (s *Service) running() (map[string]bool, []string) {
	on := map[string]bool{Core: true}
	var mods []string
	if s.d.Modules != nil {
		for _, m := range s.d.Modules() {
			on[m] = true
		}
	}
	for _, p := range Parts[1:] {
		if on[p] {
			mods = append(mods, p)
		}
	}
	return on, mods
}

// Get reads every catalog entry's state and the current job.
func (s *Service) Get(ctx context.Context) (types.DepsData, error) {
	var names []string
	for _, it := range Catalog {
		names = append(names, it.Packages...)
	}
	out, err := s.d.Run(ctx, append([]string{"dpkg-query", "-W", "-f=" + dpkgFormat}, names...))
	pkgs := ParseDpkg(out)
	if err != nil && len(pkgs) == 0 {
		// dpkg-query exits 1 when any name is unknown; only a run that
		// printed nothing at all is a real failure.
		return types.DepsData{}, fmt.Errorf("read package state: %w", err)
	}
	s.mu.Lock()
	running := s.job != nil && s.job.State == "running"
	var job *types.DepsJob
	if s.job != nil {
		cp := *s.job
		cp.Log = append(make([]string, 0, len(s.job.Log)), s.job.Log...) // [] not null in JSON
		job = &cp
	}
	s.mu.Unlock()

	on, mods := s.running()
	data := types.DepsData{Job: job, System: s.system(), Arch: runtime.GOARCH, Modules: append([]string{}, mods...), Items: []types.Dependency{}}
	for _, it := range Catalog {
		group, required := place(it, on)
		d := types.Dependency{ID: it.ID, Name: it.Name, Group: group, Role: it.Role, Note: it.Note, Required: required,
			Packages: it.Packages, Binary: it.Binary, State: "missing", Uses: uses(it)}
		for _, p := range it.Packages {
			st, ok := pkgs[p]
			if !ok {
				continue
			}
			if v := stateOf(st.abbrev); stateRank[v] > stateRank[d.State] {
				d.State, d.Package, d.Version = v, p, st.version
			}
		}
		if group == Leftover && d.State == "missing" {
			continue // used by nothing here and not on the system
		}
		if p, err := s.d.LookPath(it.Binary); err == nil {
			d.BinaryPath = p
		}
		d.CanInstall = !running && group != Leftover && d.State != "installed"
		d.CanReinstall = !running && it.Reinstall && d.State == "installed"
		d.CanUninstall = !running && !it.Keep && !required && d.State != "missing"
		data.Items = append(data.Items, d)
	}
	return data, nil
}

// uses lists the parts that rely on an entry, in page order.
func uses(it Item) []string {
	out := []string{}
	for _, p := range Parts {
		if _, ok := it.Uses[p]; ok {
			out = append(out, p)
		}
	}
	return out
}

// system is the PRETTY_NAME from os-release, or "".
func (s *Service) system() string {
	if s.d.ReadFile == nil {
		return ""
	}
	b, err := s.d.ReadFile("/etc/os-release")
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "PRETTY_NAME="); ok {
			return strings.Trim(v, `"`)
		}
	}
	return ""
}

// Install starts apt-get for the given catalog ids and returns at once with
// the job running. A missing or broken entry is installed; reinstall=true
// reinstalls installed entries that allow it.
func (s *Service) Install(ctx context.Context, r types.DepsInstallRequest) (types.DepsData, error) {
	cur, err := s.Get(ctx)
	if err != nil {
		return cur, err
	}
	if len(r.IDs) == 0 {
		return cur, invalidError{"pick at least one dependency"}
	}
	byID := map[string]types.Dependency{}
	for _, d := range cur.Items {
		byID[d.ID] = d
	}
	var pkgs []string
	seen := map[string]bool{}
	for _, id := range r.IDs {
		d, ok := byID[id]
		switch {
		case !ok:
			return cur, invalidError{fmt.Sprintf("unknown dependency %q", id)}
		case seen[id]:
			continue
		case r.Reinstall && !d.CanReinstall && d.State == "installed":
			return cur, invalidError{fmt.Sprintf("%s cannot be reinstalled from here", d.Name)}
		case r.Reinstall && d.State != "installed":
			return cur, invalidError{fmt.Sprintf("%s is not installed; install it instead", d.Name)}
		case !r.Reinstall && d.State == "installed":
			return cur, invalidError{fmt.Sprintf("%s is already installed", d.Name)}
		case !r.Reinstall && d.Group == Leftover:
			return cur, invalidError{fmt.Sprintf("nothing on this instance uses %s", d.Name)}
		}
		seen[id] = true
		pkg := d.Package // keep the package already there (docker-ce, dnsmasq)
		if pkg == "" {
			pkg = d.Packages[0]
		}
		pkgs = append(pkgs, pkg)
	}

	action := "install"
	if r.Reinstall {
		action = "reinstall"
	}
	return s.start(ctx, cur, action, pkgs)
}

// start runs a job in the background and answers with the page at once.
func (s *Service) start(ctx context.Context, cur types.DepsData, action string, pkgs []string) (types.DepsData, error) {
	s.mu.Lock()
	if s.job != nil && s.job.State == "running" {
		s.mu.Unlock()
		return cur, ErrBusy
	}
	s.next++
	s.job = &types.DepsJob{ID: s.next, Action: action, Packages: pkgs, State: "running", Log: []string{},
		Started: s.d.Now().UTC().Format(time.RFC3339)}
	s.done = make(chan struct{})
	job, done := s.job, s.done
	s.mu.Unlock()

	go s.run(job, done)
	return s.Get(ctx)
}

// Uninstall purges the given catalog ids: every package of each that is on
// the system, its config files, and the packages apt pulled in only for it.
// apt simulates it first; a package someone installed on purpose that would
// go with it (Docker with iptables) refuses the whole request, naming it.
func (s *Service) Uninstall(ctx context.Context, r types.DepsUninstallRequest) (types.DepsData, error) {
	cur, err := s.Get(ctx)
	if err != nil {
		return cur, err
	}
	if len(r.IDs) == 0 {
		return cur, invalidError{"pick at least one dependency"}
	}
	byID := map[string]types.Dependency{}
	for _, d := range cur.Items {
		byID[d.ID] = d
	}
	var pkgs []string
	picked := map[string]bool{}
	for _, id := range r.IDs {
		d, ok := byID[id]
		switch {
		case !ok:
			return cur, invalidError{fmt.Sprintf("unknown dependency %q", id)}
		case picked[id]:
			continue
		case d.State == "missing":
			return cur, invalidError{fmt.Sprintf("%s is not installed", d.Name)}
		case !d.CanUninstall:
			return cur, invalidError{fmt.Sprintf("%s cannot be uninstalled here: %s", d.Name, keepReason(d))}
		}
		picked[id] = true
		pkgs = append(pkgs, s.present(ctx, d.Packages)...)
	}
	if err := s.checkPurge(ctx, pkgs); err != nil {
		return cur, err
	}
	return s.start(ctx, cur, "uninstall", pkgs)
}

// keepReason says why an entry stays.
func keepReason(d types.Dependency) string {
	if d.Required {
		return "this instance requires it (" + d.Group + ")"
	}
	return "the system needs it"
}

// present is the packages of an entry dpkg knows as installed or with
// config files left (both dnsmasq-base and dnsmasq, say).
func (s *Service) present(ctx context.Context, names []string) []string {
	out, _ := s.d.Run(ctx, append([]string{"dpkg-query", "-W", "-f=" + dpkgFormat}, names...))
	var got []string
	for _, n := range names {
		if st, ok := ParseDpkg(out)[n]; ok && stateOf(st.abbrev) != "missing" {
			got = append(got, n)
		}
	}
	return got
}

// purgeArgs is the apt-get purge of pkgs with what only they needed.
func purgeArgs(pkgs []string) []string {
	return append(append(append([]string{}, aptEnv...), "purge", "--auto-remove"), pkgs...)
}

// checkPurge simulates the purge and refuses it when it would take a
// package installed on purpose (apt-mark showmanual) beyond the ones asked.
func (s *Service) checkPurge(ctx context.Context, pkgs []string) error {
	sim := append(append(append([]string{}, aptEnv...), "-s", "purge", "--auto-remove"), pkgs...)
	out, err := s.d.Run(ctx, sim)
	if err != nil {
		return fmt.Errorf("simulate the uninstall: %s", lastLine(out, err))
	}
	manualOut, err := s.d.Run(ctx, []string{"apt-mark", "showmanual"})
	if err != nil {
		return fmt.Errorf("read the packages installed on purpose: %s", lastLine(manualOut, err))
	}
	manual := map[string]bool{}
	for _, l := range strings.Fields(manualOut) {
		manual[strings.SplitN(l, ":", 2)[0]] = true
	}
	asked := map[string]bool{}
	for _, p := range pkgs {
		asked[p] = true
	}
	var also []string
	for _, p := range simRemoved(out) {
		if !asked[p] && manual[p] {
			also = append(also, p)
		}
	}
	if len(also) > 0 {
		which := "which was installed on purpose and still needs it"
		if len(also) > 1 {
			which = "which were installed on purpose and still need it"
		}
		return invalidError{fmt.Sprintf("kept %s: apt would also remove %s, %s",
			strings.Join(pkgs, ", "), strings.Join(also, ", "), which)}
	}
	return nil
}

// simRemoved reads the packages an apt-get -s run removes or purges
// ("Purg docker.io [27.5.1-0ubuntu3]").
func simRemoved(out string) []string {
	var got []string
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) >= 2 && (f[0] == "Purg" || f[0] == "Remv") {
			got = append(got, strings.SplitN(f[1], ":", 2)[0])
		}
	}
	return got
}

func lastLine(out string, err error) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if l := strings.TrimSpace(lines[len(lines)-1]); l != "" {
		return l
	}
	return err.Error()
}

// run carries out a job. Install and reinstall refresh the package lists
// first; a failed update is logged and the install still runs from the
// lists already on disk: one broken third-party repository should not block
// everything. Uninstall purges.
func (s *Service) run(job *types.DepsJob, done chan struct{}) {
	defer close(done)
	ctx, cancel := context.WithTimeout(context.Background(), s.d.Timeout)
	defer cancel()
	add := func(l string) {
		s.mu.Lock()
		job.Log = append(job.Log, l)
		if len(job.Log) > logLimit {
			job.Log = job.Log[len(job.Log)-logLimit:]
		}
		s.mu.Unlock()
	}
	step := func(argv []string) error {
		add("$ " + strings.Join(argv[2:], " "))
		return s.d.Stream(ctx, argv, add)
	}

	var err error
	if job.Action == "uninstall" {
		err = step(purgeArgs(job.Packages))
	} else {
		if err := step(append(append([]string{}, aptEnv...), "update")); err != nil {
			add(fmt.Sprintf("apt-get update failed (%v); installing from the package lists already on the server", err))
		}
		install := append(append([]string{}, aptEnv...), "install", "--no-install-recommends",
			"-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold")
		if job.Action == "reinstall" {
			install = append(install, "--reinstall")
		}
		err = step(append(install, job.Packages...))
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	job.Finished = s.d.Now().UTC().Format(time.RFC3339)
	if err != nil {
		job.State, job.Error = "failed", err.Error()
		return
	}
	job.State = "ok"
}

// Dismiss clears a finished job from the page. A running job, or an id that
// is no longer the current job, is left alone (a second tab may have
// dismissed it already).
func (s *Service) Dismiss(ctx context.Context, id int) (types.DepsData, error) {
	s.mu.Lock()
	if s.job != nil && s.job.ID == id {
		if s.job.State == "running" {
			s.mu.Unlock()
			d, _ := s.Get(ctx)
			return d, invalidError{"the job is still running"}
		}
		s.job = nil
	}
	s.mu.Unlock()
	return s.Get(ctx)
}

// Wait blocks until the current job ends (tests).
func (s *Service) Wait() {
	s.mu.Lock()
	done := s.done
	s.mu.Unlock()
	if done != nil {
		<-done
	}
}

// waitDelay bounds how long ExecStream waits for output after the command
// exits; tests shorten it.
var waitDelay = 5 * time.Second

// streamPrefix runs every command under sudo -n, like btrfs.Run; tests
// clear it.
var streamPrefix = []string{"sudo", "-n"}

// ExecStream runs argv and hands each line of combined stdout and stderr to
// line as it arrives.
func ExecStream(ctx context.Context, argv []string, line func(string)) error {
	full := append(append([]string{}, streamPrefix...), argv...)
	cmd := exec.CommandContext(ctx, full[0], full[1:]...)
	// A package's maintainer script can leave a daemon holding apt's output
	// pipe open after apt-get itself exited; without a bound, Wait would keep
	// the job "running" until that daemon dies.
	cmd.WaitDelay = waitDelay
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		return err
	}
	scanned := make(chan struct{})
	go func() {
		defer close(scanned)
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			if l := strings.TrimRight(sc.Text(), "\r"); !sudo.Noise(l) {
				line(l)
			}
		}
		_, _ = io.Copy(io.Discard, pr)
	}()
	err := cmd.Wait()
	_ = pw.Close()
	<-scanned
	return err
}
