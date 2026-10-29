// internal/sysdeps/fake.go - an in-memory dpkg and apt-get for the dev loop
// (SYSTEM_MOCK=1) and the tests, seeded with the server's real package state.
package sysdeps

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// FakeApt answers dpkg-query, apt-mark and apt-get. Installed maps package
// to version; Config holds the packages removed with their config files
// left. Manual are the packages installed on purpose; DependsOn maps a
// package to the installed ones a purge of it takes along. Delay paces the
// streamed lines so the page shows progress. FailUpdate and FailInstall make
// those steps exit non-zero.
type FakeApt struct {
	mu          sync.Mutex
	Installed   map[string]string
	Broken      map[string]bool
	Config      map[string]bool
	Manual      map[string]bool
	DependsOn   map[string][]string
	Delay       time.Duration
	FailUpdate  bool
	FailInstall bool
	Calls       [][]string
}

// fakeVersions are the versions apt would install on Ubuntu 24.04 arm64.
var fakeVersions = map[string]string{
	"dnsmasq-base": "2.90-2ubuntu0.1", "bridge-utils": "1.7.1-1ubuntu2", "wireguard-tools": "1.0.20210914-1ubuntu4",
	"docker.io": "27.5.1-0ubuntu3~24.04.2", "avahi-daemon": "0.8-13ubuntu6",
}

// NewFakeApt seeds what `dpkg-query -W` showed on the server on 2026-11-15.
func NewFakeApt() *FakeApt {
	return &FakeApt{
		Installed: map[string]string{
			"iproute2": "6.1.0-1ubuntu6.4", "iptables": "1.8.10-3ubuntu2", "nftables": "1.0.9-1ubuntu0.1",
			"usb-modeswitch": "2.6.1-3ubuntu3", "docker-ce": "5:29.9.3-1~ubuntu.24.04~noble", "btrfs-progs": "6.6.3-1.1build2",
			"smartmontools": "7.4-2build1", "hdparm": "9.65+ds-1build1", "samba": "2:4.19.5+dfsg-4ubuntu9.8",
		},
		Broken: map[string]bool{}, Config: map[string]bool{},
		Manual:    map[string]bool{"docker-ce": true, "samba": true},
		DependsOn: map[string][]string{"iptables": {"docker-ce"}},
	}
}

// binaries maps a binary to the package that ships it.
var binaries = map[string]string{
	"ip": "iproute2", "iptables": "iptables", "nft": "nftables", "usb_modeswitch": "usb-modeswitch", "wg": "wireguard-tools",
	"dnsmasq": "dnsmasq-base", "brctl": "bridge-utils", "docker": "docker-ce", "btrfs": "btrfs-progs",
	"smartctl": "smartmontools", "hdparm": "hdparm", "openSeaChest_Configure": "openseachest", "smbd": "samba", "avahi-daemon": "avahi-daemon",
}

// LookPath finds a binary when its package is installed.
func (f *FakeApt) LookPath(name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pkg := binaries[name]
	if _, ok := f.Installed[pkg]; ok || (name == "docker" && f.Installed["docker.io"] != "") {
		return "/usr/sbin/" + name, nil
	}
	return "", errors.New("not found")
}

// Run answers dpkg-query -W -f=... <packages>, apt-mark showmanual and a
// simulated apt-get purge.
func (f *FakeApt) Run(_ context.Context, argv []string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(argv) == 2 && argv[0] == "apt-mark" && argv[1] == "showmanual" {
		var b strings.Builder
		for p := range f.Manual {
			if _, ok := f.Installed[p]; ok {
				b.WriteString(p + "\n")
			}
		}
		return b.String(), nil
	}
	if len(argv) > 4 && argv[0] == "env" && argv[2] == "apt-get" && contains(argv, "-s") {
		var b strings.Builder
		for _, p := range f.purgeSet(aptPackages(argv)) {
			fmt.Fprintf(&b, "Purg %s [%s]\n", p, f.Installed[p])
		}
		return b.String(), nil
	}
	if len(argv) < 3 || argv[0] != "dpkg-query" {
		return "", fmt.Errorf("fake apt: unexpected %v", argv)
	}
	var b strings.Builder
	missing := false
	for _, p := range argv[3:] {
		v, ok := f.Installed[p]
		switch {
		case ok && f.Broken[p]:
			fmt.Fprintf(&b, "%s\tiF \t%s\n", p, v)
		case ok:
			fmt.Fprintf(&b, "%s\tii \t%s\n", p, v)
		case f.Config[p]:
			fmt.Fprintf(&b, "%s\trc \t1.0\n", p)
		case p == "docker.io":
			fmt.Fprintf(&b, "%s\tun \t\n", p) // known to dpkg, never installed
		default:
			missing = true
		}
	}
	if missing {
		return b.String(), errors.New("exit status 1")
	}
	return b.String(), nil
}

// Stream answers env DEBIAN_FRONTEND=noninteractive apt-get ... update|install.
func (f *FakeApt) Stream(ctx context.Context, argv []string, line func(string)) error {
	f.mu.Lock()
	f.Calls = append(f.Calls, argv)
	delay, failUpdate, failInstall := f.Delay, f.FailUpdate, f.FailInstall
	f.mu.Unlock()
	if len(argv) < 4 || argv[0] != "env" || argv[2] != "apt-get" {
		return fmt.Errorf("fake apt: unexpected %v", argv)
	}
	emit := func(l string) error {
		if delay > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
		}
		line(l)
		return nil
	}
	pkgs := aptPackages(argv)
	verb := ""
	for _, a := range argv[3:] {
		if a == "update" || a == "install" || a == "purge" {
			verb = a
		}
	}
	if verb == "purge" {
		_ = emit("Reading package lists...")
		f.mu.Lock()
		gone := f.purgeSet(pkgs)
		f.mu.Unlock()
		for _, p := range gone {
			if err := emit(fmt.Sprintf("Purging configuration files for %s ...", p)); err != nil {
				return err
			}
			f.mu.Lock()
			delete(f.Installed, p)
			delete(f.Config, p)
			f.mu.Unlock()
		}
		return nil
	}
	if verb == "update" {
		for _, l := range []string{"Hit:1 http://ports.ubuntu.com/ubuntu-ports noble InRelease",
			"Hit:2 https://download.docker.com/linux/ubuntu noble InRelease", "Reading package lists..."} {
			if err := emit(l); err != nil {
				return err
			}
		}
		if failUpdate {
			_ = emit("E: Failed to fetch https://ppa.example/noble/InRelease  403  Forbidden")
			return errors.New("exit status 100")
		}
		return nil
	}
	_ = emit("Reading package lists...")
	_ = emit("Building dependency tree...")
	if failInstall {
		_ = emit("E: Unable to locate package " + strings.Join(pkgs, " "))
		return errors.New("exit status 100")
	}
	for _, p := range pkgs {
		v := fakeVersions[p]
		if v == "" {
			f.mu.Lock()
			v = f.Installed[p]
			f.mu.Unlock()
		}
		if err := emit(fmt.Sprintf("Unpacking %s (%s) ...", p, v)); err != nil {
			return err
		}
		if err := emit(fmt.Sprintf("Setting up %s (%s) ...", p, v)); err != nil {
			return err
		}
		f.mu.Lock()
		f.Installed[p] = v
		delete(f.Broken, p)
		f.mu.Unlock()
	}
	return emit("Processing triggers for man-db (2.12.0-4build2) ...")
}

// aptPackages are the package words of an apt-get argv (after its verb).
func aptPackages(argv []string) []string {
	var pkgs []string
	verb := false
	for _, a := range argv[3:] {
		switch {
		case a == "install" || a == "purge":
			verb = true
		case verb && !strings.HasPrefix(a, "-") && !strings.Contains(a, "::"):
			pkgs = append(pkgs, a)
		}
	}
	return pkgs
}

// purgeSet is what a purge of pkgs removes: each installed (or config-left)
// package and what depends on it.
func (f *FakeApt) purgeSet(pkgs []string) []string {
	var out []string
	seen := map[string]bool{}
	var add func(p string)
	add = func(p string) {
		if seen[p] {
			return
		}
		if _, ok := f.Installed[p]; !ok && !f.Config[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
		for _, d := range f.DependsOn[p] {
			add(d)
		}
	}
	for _, p := range pkgs {
		add(p)
	}
	return out
}

func contains(list []string, w string) bool {
	for _, x := range list {
		if x == w {
			return true
		}
	}
	return false
}
