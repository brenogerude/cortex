// internal/sysdeps/sysdeps_test.go
package sysdeps

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
)

// newTest is an instance running the network and storage modules (the
// whole catalog has a block), unless modules says otherwise.
func newTest(t *testing.T, modules ...string) (*Service, *FakeApt) {
	t.Helper()
	if len(modules) == 0 {
		modules = []string{"network", "storage"}
	}
	f := NewFakeApt()
	s := New(Deps{Run: f.Run, Stream: f.Stream, LookPath: f.LookPath, Modules: func() []string { return modules },
		ReadFile: func(string) ([]byte, error) {
			return []byte("NAME=\"Ubuntu\"\nPRETTY_NAME=\"Ubuntu 24.04.5 LTS\"\n"), nil
		}})
	return s, f
}

func item(d types.DepsData, id string) types.Dependency {
	for _, it := range d.Items {
		if it.ID == id {
			return it
		}
	}
	return types.Dependency{}
}

func TestParseDpkg(t *testing.T) {
	out := "btrfs-progs\tii \t6.6.3-1.1build2\ndocker.io\tun \t\nlibc6:arm64\tii \t2.39\ndpkg-query: no packages found matching dnsmasq\n"
	m := ParseDpkg(out)
	cases := []struct {
		name, pkg, abbrev, state string
	}{
		{"GIVEN an installed package: WHEN parsed -> THEN ii and installed", "btrfs-progs", "ii", "installed"},
		{"GIVEN a package dpkg knows but never installed: WHEN parsed -> THEN missing", "docker.io", "un", "missing"},
		{"GIVEN an :arch suffix: WHEN parsed -> THEN keyed by the bare name", "libc6", "ii", "installed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if m[c.pkg].abbrev != c.abbrev || stateOf(m[c.pkg].abbrev) != c.state {
				t.Fatalf("got %+v", m[c.pkg])
			}
		})
	}
	if _, ok := m["dpkg-query: no packages found matching dnsmasq"]; ok || len(m) != 3 {
		t.Fatalf("stderr line parsed: %v", m)
	}
	if stateOf("iF") != "broken" || stateOf("rc") != "config" || stateOf("un") != "missing" {
		t.Fatal("status letters")
	}
}

func TestGet(t *testing.T) {
	s, f := newTest(t)
	f.Broken["hdparm"] = true
	d, err := s.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		id    string
		check func(it types.Dependency) bool
	}{
		{"GIVEN docker-ce from Docker's repo: WHEN read -> THEN installed via docker-ce, no reinstall", "docker",
			func(it types.Dependency) bool {
				return it.State == "installed" && it.Package == "docker-ce" && !it.CanReinstall && !it.CanInstall
			}},
		{"GIVEN dnsmasq absent: WHEN read -> THEN missing and installable", "dnsmasq",
			func(it types.Dependency) bool { return it.State == "missing" && it.CanInstall && it.BinaryPath == "" }},
		{"GIVEN iproute2 installed: WHEN read -> THEN version, binary path and reinstall offered", "iproute2",
			func(it types.Dependency) bool {
				return it.Version == "6.1.0-1ubuntu6.4" && it.BinaryPath == "/usr/sbin/ip" && it.CanReinstall
			}},
		{"GIVEN a half-configured package: WHEN read -> THEN broken and installable", "hdparm",
			func(it types.Dependency) bool { return it.State == "broken" && it.CanInstall }},
		{"GIVEN samba installed: WHEN read -> THEN reinstall not offered", "samba",
			func(it types.Dependency) bool { return it.State == "installed" && !it.CanReinstall }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if it := item(d, c.id); !c.check(it) {
				t.Fatalf("got %+v", it)
			}
		})
	}
	if len(d.Items) != len(Catalog) || d.System != "Ubuntu 24.04.5 LTS" || d.Job != nil {
		t.Fatalf("page: %d items, system %q, job %v", len(d.Items), d.System, d.Job)
	}
}

func TestInstallRefusals(t *testing.T) {
	cases := []struct {
		name string
		req  types.DepsInstallRequest
		want string
	}{
		{"GIVEN no ids: WHEN installing -> THEN refused", types.DepsInstallRequest{}, "at least one"},
		{"GIVEN an id outside the catalog: WHEN installing -> THEN refused", types.DepsInstallRequest{IDs: []string{"curl; rm -rf /"}}, "unknown dependency"},
		{"GIVEN an installed entry: WHEN installing -> THEN refused", types.DepsInstallRequest{IDs: []string{"iptables"}}, "already installed"},
		{"GIVEN Docker: WHEN reinstalling -> THEN refused", types.DepsInstallRequest{IDs: []string{"docker"}, Reinstall: true}, "cannot be reinstalled"},
		{"GIVEN a missing entry: WHEN reinstalling -> THEN refused", types.DepsInstallRequest{IDs: []string{"dnsmasq"}, Reinstall: true}, "not installed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, f := newTest(t)
			_, err := s.Install(context.Background(), c.req)
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err %v", err)
			}
			if len(f.Calls) != 0 {
				t.Fatalf("apt ran: %v", f.Calls)
			}
		})
	}
}

func TestInstallJob(t *testing.T) {
	cases := []struct {
		name       string
		req        types.DepsInstallRequest
		failUpdate bool
		failInst   bool
		check      func(t *testing.T, d types.DepsData, f *FakeApt)
	}{
		{"GIVEN dnsmasq and wireguard missing: WHEN installed -> THEN apt installs dnsmasq-base and wireguard-tools, both show installed",
			types.DepsInstallRequest{IDs: []string{"dnsmasq", "wireguard-tools", "dnsmasq"}}, false, false,
			func(t *testing.T, d types.DepsData, f *FakeApt) {
				last := strings.Join(f.Calls[1], " ")
				if !strings.HasPrefix(last, "env DEBIAN_FRONTEND=noninteractive apt-get -y -o DPkg::Lock::Timeout=180 install --no-install-recommends") ||
					!strings.HasSuffix(last, "--force-confold dnsmasq-base wireguard-tools") {
					t.Fatalf("argv %q", last)
				}
				if strings.Join(f.Calls[0][3:], " ") != "-y -o DPkg::Lock::Timeout=180 update" {
					t.Fatalf("update argv %v", f.Calls[0])
				}
				if d.Job.State != "ok" || item(d, "dnsmasq").State != "installed" || item(d, "wireguard-tools").Version == "" {
					t.Fatalf("job %+v", d.Job)
				}
				if d.Job.Log[0] != "$ apt-get -y -o DPkg::Lock::Timeout=180 update" {
					t.Fatalf("log %v", d.Job.Log)
				}
			}},
		{"GIVEN a failing third-party repo: WHEN installing -> THEN the update failure is logged and the install still runs",
			types.DepsInstallRequest{IDs: []string{"bridge-utils"}}, true, false,
			func(t *testing.T, d types.DepsData, f *FakeApt) {
				if d.Job.State != "ok" || !strings.Contains(strings.Join(d.Job.Log, "\n"), "apt-get update failed") || item(d, "bridge-utils").State != "installed" {
					t.Fatalf("job %+v", d.Job)
				}
			}},
		{"GIVEN apt refuses: WHEN installing -> THEN the job fails with apt's error in the log",
			types.DepsInstallRequest{IDs: []string{"bridge-utils"}}, false, true,
			func(t *testing.T, d types.DepsData, f *FakeApt) {
				if d.Job.State != "failed" || d.Job.Error == "" || d.Job.Finished == "" || item(d, "bridge-utils").State != "missing" {
					t.Fatalf("job %+v", d.Job)
				}
			}},
		{"GIVEN iproute2 installed: WHEN reinstalled -> THEN apt gets --reinstall iproute2",
			types.DepsInstallRequest{IDs: []string{"iproute2"}, Reinstall: true}, false, false,
			func(t *testing.T, d types.DepsData, f *FakeApt) {
				if !strings.HasSuffix(strings.Join(f.Calls[1], " "), "--reinstall iproute2") || d.Job.Action != "reinstall" {
					t.Fatalf("argv %v", f.Calls[1])
				}
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, f := newTest(t)
			f.FailUpdate, f.FailInstall = c.failUpdate, c.failInst
			d, err := s.Install(context.Background(), c.req)
			if err != nil || d.Job == nil {
				t.Fatalf("start: %v", err)
			}
			s.Wait()
			d, err = s.Get(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			c.check(t, d, f)
		})
	}
}

func TestInstallBusy(t *testing.T) {
	s, f := newTest(t)
	f.Delay = 20e6 // 20ms per line keeps the first job running
	d, err := s.Install(context.Background(), types.DepsInstallRequest{IDs: []string{"dnsmasq"}})
	if err != nil {
		t.Fatal(err)
	}
	if d.Job.State != "running" || d.Job.Log == nil || item(d, "bridge-utils").CanInstall {
		t.Fatalf("GIVEN a running job: WHEN read -> THEN no install offered; got %+v", item(d, "bridge-utils"))
	}
	if _, err := s.Install(context.Background(), types.DepsInstallRequest{IDs: []string{"bridge-utils"}}); !errors.Is(err, ErrBusy) {
		t.Fatalf("GIVEN a running job: WHEN a second starts -> THEN busy; got %v", err)
	}
	s.Wait()
}

func TestExecStream(t *testing.T) {
	old := streamPrefix
	streamPrefix = nil
	t.Cleanup(func() { streamPrefix = old })
	cases := []struct {
		name    string
		script  string
		want    string
		wantErr bool
	}{
		{"GIVEN a command writing to stdout and stderr: WHEN streamed -> THEN every line arrives in order", "echo one; echo two >&2; echo three", "one|two|three", false},
		{"GIVEN a command exiting 100: WHEN streamed -> THEN its lines arrive and an error is returned", "echo E: broken; exit 100", "E: broken", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got []string
			err := ExecStream(context.Background(), []string{"sh", "-c", c.script}, func(l string) { got = append(got, l) })
			if strings.Join(got, "|") != c.want || (err != nil) != c.wantErr {
				t.Fatalf("got %v, err %v", got, err)
			}
		})
	}
}

func TestExecStreamOrphanHoldsPipe(t *testing.T) {
	oldP, oldW := streamPrefix, waitDelay
	streamPrefix, waitDelay = nil, 200*time.Millisecond
	t.Cleanup(func() { streamPrefix, waitDelay = oldP, oldW })
	start := time.Now()
	var got []string
	// GIVEN a maintainer script that leaves a background process holding stdout:
	// WHEN streamed -> THEN ExecStream returns soon after the command exits.
	_ = ExecStream(context.Background(), []string{"sh", "-c", "echo setting up; sleep 5 & echo done"}, func(l string) { got = append(got, l) })
	if time.Since(start) > 3*time.Second || len(got) < 2 {
		t.Fatalf("took %s, lines %v", time.Since(start), got)
	}
}

func TestDismiss(t *testing.T) {
	cases := []struct {
		name    string
		delay   time.Duration
		wait    bool
		id      int
		wantJob bool
		wantErr bool
	}{
		{"GIVEN a finished job: WHEN dismissed -> THEN the page has no job", 0, true, 1, false, false},
		{"GIVEN a finished job: WHEN an old id is dismissed -> THEN the job stays", 0, true, 7, true, false},
		{"GIVEN a running job: WHEN dismissed -> THEN refused and the job stays", 50 * time.Millisecond, false, 1, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, f := newTest(t)
			f.Delay = c.delay
			if _, err := s.Install(context.Background(), types.DepsInstallRequest{IDs: []string{"dnsmasq"}}); err != nil {
				t.Fatal(err)
			}
			if c.wait {
				s.Wait()
			}
			d, err := s.Dismiss(context.Background(), c.id)
			if (err != nil) != c.wantErr || (d.Job != nil) != c.wantJob {
				t.Fatalf("err %v job %+v", err, d.Job)
			}
			s.Wait()
		})
	}
}

func TestPlacement(t *testing.T) {
	cases := []struct {
		given, then string
		modules     []string
		config      []string          // packages removed with their config files left
		want        map[string]string // id -> "group required|optional", "" = not listed
	}{
		{given: "a node running only the core", then: "core entries stay, installed module entries are leftover, missing ones hidden",
			modules: []string{"none"},
			want: map[string]string{"smartmontools": "core required", "iproute2": "core required", "avahi-daemon": "core optional",
				"iptables": "leftover optional", "docker": "leftover optional", "btrfs-progs": "leftover optional", "dnsmasq": "", "openseachest": ""}},
		{given: "a node running storage", then: "storage entries in their block, network ones leftover",
			modules: []string{"storage"},
			want:    map[string]string{"btrfs-progs": "storage required", "samba": "storage required", "openseachest": "storage optional", "iptables": "leftover optional", "smartmontools": "core required"}},
		{given: "the master running the network module", then: "Docker is an optional network dependency, storage leftover",
			modules: []string{"network"},
			want:    map[string]string{"docker": "network optional", "iptables": "network required", "usb-modeswitch": "network required", "samba": "leftover optional"}},
		{given: "dnsmasq removed with its config left on a core-only node", then: "it is leftover, to purge",
			modules: []string{"none"}, config: []string{"dnsmasq-base"},
			want: map[string]string{"dnsmasq": "leftover optional"}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN read -> THEN "+c.then, func(t *testing.T) {
			s, f := newTest(t, c.modules...)
			for _, p := range c.config {
				f.Config[p] = true
			}
			d, err := s.Get(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			for id, want := range c.want {
				it := item(d, id)
				got := ""
				if it.ID != "" {
					req := "optional"
					if it.Required {
						req = "required"
					}
					got = it.Group + " " + req
				}
				if got != want {
					t.Fatalf("%s: got %q, want %q", id, got, want)
				}
				if got == "leftover optional" && (!it.CanUninstall || it.CanInstall) {
					t.Fatalf("%s: a leftover is uninstalled, not installed: %+v", id, it)
				}
			}
		})
	}
}

func TestUninstall(t *testing.T) {
	cases := []struct {
		given, when, then string
		modules           []string
		ids               []string
		wantErr           string
		purged            string // the purge argv's package words
		gone              []string
	}{
		{given: "samba left over on a network-only master", when: "uninstalled", then: "apt purges it with what only it needed",
			modules: []string{"network"}, ids: []string{"samba"}, purged: "samba", gone: []string{"samba"}},
		{given: "dnsmasq with only its config files left", when: "uninstalled", then: "the config files are purged",
			modules: []string{"network"}, ids: []string{"dnsmasq"}, purged: "dnsmasq-base", gone: []string{"dnsmasq-base"}},
		{given: "iptables left over, Docker installed on purpose depends on it", when: "uninstalled", then: "refused, naming Docker, and apt never runs",
			modules: []string{"storage"}, ids: []string{"iptables"}, wantErr: "kept iptables: apt would also remove docker-ce, which was installed on purpose and still needs it"},
		{given: "a dependency the storage module requires", when: "uninstalled", then: "refused",
			modules: []string{"storage"}, ids: []string{"btrfs-progs"}, wantErr: "requires it (storage)"},
		{given: "iproute2", when: "uninstalled", then: "refused: the core requires it",
			modules: []string{"network"}, ids: []string{"iproute2"}, wantErr: "cannot be uninstalled"},
		{given: "a dependency not on the system", when: "uninstalled", then: "refused",
			modules: []string{"network"}, ids: []string{"wireguard-tools"}, wantErr: "not installed"},
		{given: "an id outside the catalog", when: "uninstalled", then: "refused",
			modules: []string{"network"}, ids: []string{"curl; rm -rf /"}, wantErr: "unknown dependency"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			s, f := newTest(t, c.modules...)
			f.Config["dnsmasq-base"] = true
			d, err := s.Uninstall(context.Background(), types.DepsUninstallRequest{IDs: c.ids})
			if c.wantErr != "" {
				if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.wantErr) || len(f.Calls) != 0 {
					t.Fatalf("err %v, apt %v", err, f.Calls)
				}
				return
			}
			if err != nil || d.Job == nil || d.Job.Action != "uninstall" {
				t.Fatalf("start: %v %+v", err, d.Job)
			}
			s.Wait()
			argv := strings.Join(f.Calls[0], " ")
			if !strings.Contains(argv, "apt-get -y -o DPkg::Lock::Timeout=180 purge --auto-remove "+c.purged) || len(f.Calls) != 1 {
				t.Fatalf("argv %v", f.Calls)
			}
			for _, p := range c.gone {
				if _, ok := f.Installed[p]; ok || f.Config[p] {
					t.Fatalf("%s still there", p)
				}
			}
		})
	}
}
