package updates

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/types"
)

// FakeApt is a machine with updates waiting, in memory, for the dev loop
// (SYSTEM_MOCK=1) and the tests.
type FakeApt struct {
	mu        sync.Mutex
	packages  []types.UpdatePackage
	held      []string
	phased    []string
	removes   map[string]string // updating one takes another away
	stale     []string          // cgroups
	files     map[string]string
	auto      bool // unattended-upgrades is installed
	running   bool
	newKernel bool
	Delay     time.Duration // between two lines of a job
	Fail      string        // the next job ends with this error
	Argv      [][]string    // every command run
}

const fakeHistory = `
Start-Date: 2026-12-06  18:01:05
Commandline: apt install docker-ce docker-ce-cli containerd.io
Requested-By: ana (1000)
Install: docker-ce:amd64 (5:29.10.1-1), docker-ce-cli:amd64 (5:29.10.1-1), containerd.io:amd64 (2.4.2-4), iptables:amd64 (1.8.11-2, automatic)
End-Date: 2026-12-06  18:01:14

Start-Date: 2026-12-15  04:00:12
Commandline: /usr/bin/unattended-upgrade
Upgrade: login.defs:amd64 (1:4.17.4-2, 1:4.17.5-0), passwd:amd64 (1:4.17.4-2, 1:4.17.5-0)
End-Date: 2026-12-15  04:00:20
`

func NewFakeApt() *FakeApt {
	pkg := func(name, from, to, source string, security bool) types.UpdatePackage {
		return types.UpdatePackage{Name: name, From: from, To: to, Source: source, Security: security}
	}
	return &FakeApt{
		packages: []types.UpdatePackage{
			pkg("base-files", "13.8+deb13u7", "13.8+deb13u8", "Debian", false),
			pkg("curl", "8.14.1-2", "8.14.1-2+deb13u3", "Debian", true),
			pkg("docker-ce", "5:29.10.1-1", "5:29.10.2-1", "Docker", false),
			pkg("libssl3t64", "3.5.9-1~deb13u1", "3.5.10-1~deb13u1", "Debian", true),
			pkg("linux-image-amd64", "6.12.121-1", "6.12.122-1", "Debian", true),
			pkg("openssh-server", "1:10.0p1-7", "1:10.0p1-7+deb13u2", "Debian", true),
			pkg("samba", "2:4.22.4+dfsg-1", "2:4.22.6+dfsg-0", "Debian", false),
			pkg("tzdata", "2026e-0", "2026f-0", "Debian", false),
		},
		phased:  []string{"fwupd"},
		removes: map[string]string{"samba": "samba-vfs-old"},
		stale:   []string{"/system.slice/cron.service", "/system.slice/dbus.service", "/user.slice/user-1000.slice/session-3.scope", "/docker/4fd1"},
		files: map[string]string{
			historyFile:       fakeHistory,
			"/etc/os-release": "PRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\n",
		},
	}
}

func (f *FakeApt) Deps(dir string) Deps {
	return Deps{Run: f.Run, ReadFile: f.ReadFile, WriteFile: f.WriteFile, Remove: f.Remove, Launch: f.Launch, Alive: f.Alive, Dir: dir, Poll: 20 * time.Millisecond}
}

func (f *FakeApt) ReadFile(path string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t, ok := f.files[path]; ok {
		return []byte(t), nil
	}
	return nil, os.ErrNotExist
}

func (f *FakeApt) WriteFile(path string, b []byte, _ os.FileMode) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[path] = string(b)
	return nil
}

func (f *FakeApt) Remove(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.files[path]; !ok {
		return os.ErrNotExist
	}
	delete(f.files, path)
	return nil
}

func (f *FakeApt) Alive(context.Context) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running
}

// sim prints what apt-get -s would for these packages (nil: all).
func (f *FakeApt) sim(names []string) string {
	var b strings.Builder
	block := func(title string, list []string) {
		if len(list) > 0 {
			fmt.Fprintf(&b, "%s\n  %s\n", title, strings.Join(list, " "))
		}
	}
	block("The following upgrades have been deferred due to phasing:", f.phased)
	block("The following packages have been kept back:", f.held)
	for _, p := range f.packages {
		if names == nil && slices.Contains(f.held, p.Name) || names != nil && !slices.Contains(names, p.Name) {
			continue
		}
		if r := f.removes[p.Name]; r != "" && names != nil {
			fmt.Fprintf(&b, "Remv %s [1.0]\n", r)
		}
		suite := p.Source + ":13.8/stable"
		if p.Security {
			suite = p.Source + "-Security:13/stable-security"
		}
		fmt.Fprintf(&b, "Inst %s [%s] (%s %s [amd64])\n", p.Name, p.From, p.To, suite)
		if p.Name == "linux-image-amd64" {
			fmt.Fprintf(&b, "Inst linux-image-6.12.122+deb13-amd64 (6.12.122-1 %s [amd64])\n", suite)
		}
	}
	return b.String()
}

func (f *FakeApt) Run(_ context.Context, argv []string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Argv = append(f.Argv, argv)
	line := strings.Join(argv, " ")
	switch {
	case strings.Contains(line, "apt-get -s dist-upgrade"):
		return f.sim(nil), nil
	case strings.Contains(line, "apt-get -s install --only-upgrade"):
		return f.sim(argv[6:]), nil
	case line == "apt-mark showhold":
		return strings.Join(f.held, "\n"), nil
	case argv[0] == "apt-mark" && argv[1] == "hold":
		f.held = append(f.held, argv[2])
	case argv[0] == "apt-mark" && argv[1] == "unhold":
		f.held = slices.DeleteFunc(f.held, func(n string) bool { return n == argv[2] })
	case strings.Contains(line, staleSh):
		return strings.Join(f.stale, "\n"), nil
	case strings.Contains(line, timesSh):
		return fmt.Sprint(time.Now().Add(-26 * time.Hour).Unix()), nil
	case line == "uname -r":
		return "6.12.121+deb13-amd64\n", nil
	case line == "ls /boot":
		if f.newKernel {
			return "vmlinuz-6.12.121+deb13-amd64 vmlinuz-6.12.122+deb13-amd64", nil
		}
		return "vmlinuz-6.12.121+deb13-amd64", nil
	case argv[0] == "dpkg-query":
		if f.auto {
			return "ii ", nil
		}
		return "", errors.New("exit status 1")
	case argv[0] == "apt-config":
		on := "0"
		if strings.Contains(f.files[autoConf], `Unattended-Upgrade "1"`) {
			on = "1"
		}
		return "APT::Periodic::Unattended-Upgrade=" + on + "\n", nil
	case strings.Contains(line, nextSh):
		at := time.Now().Add(24 * time.Hour)
		return fmt.Sprintf("%d\n", time.Date(at.Year(), at.Month(), at.Day(), 4, 0, 0, 0, at.Location()).Unix()), nil
	case argv[0] == "test":
		return "", errors.New("exit status 1")
	}
	return "", nil
}

// Launch plays a job: the script's result happens to the machine, and its
// output and exit code go where the real one puts them.
func (f *FakeApt) Launch(_ context.Context, logFile string, argv []string) error {
	exit, script, args := argv[4], argv[5], argv[6:]
	f.mu.Lock()
	f.running = true
	fail := f.Fail
	f.Fail = ""
	var lines []string
	switch script {
	case checkSh:
		lines = []string{"$ apt-get update", "Hit:1 http://deb.debian.org/debian trixie InRelease", "Get:2 http://security.debian.org/debian-security trixie-security InRelease [43.4 kB]", "Fetched 43.4 kB in 1s (61.2 kB/s)"}
	case setupSh:
		lines = []string{"$ apt-get install " + autoPackage, "Setting up unattended-upgrades (2.12) ..."}
	case restartSh:
		for _, u := range args {
			lines = append(lines, "$ systemctl restart "+u)
		}
	default:
		lines = []string{"$ apt-get install --only-upgrade " + strings.Join(args, " ")}
		for _, n := range args {
			lines = append(lines, "Unpacking "+n+" ...", "Setting up "+n+" ...")
		}
	}
	f.mu.Unlock()
	go func() {
		w, err := os.OpenFile(logFile, os.O_APPEND|os.O_WRONLY, 0o640)
		if err != nil {
			return
		}
		defer w.Close()
		for _, l := range lines {
			time.Sleep(f.Delay)
			fmt.Fprintln(w, l)
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.running = false
		code := "0"
		if fail != "" {
			fmt.Fprintln(w, "E: "+fail)
			code = "100"
		} else {
			f.apply(script, args)
		}
		_ = os.WriteFile(exit, []byte(code+"\n"), 0o640)
	}()
	return nil
}

func (f *FakeApt) apply(script string, args []string) {
	switch script {
	case checkSh:
	case setupSh:
		f.auto = true
	case restartSh:
		f.stale = slices.DeleteFunc(f.stale, func(g string) bool {
			return slices.ContainsFunc(args, func(u string) bool { return strings.HasSuffix(g, "/"+u) })
		})
	default:
		var done []string
		f.packages = slices.DeleteFunc(f.packages, func(p types.UpdatePackage) bool {
			if slices.Contains(args, p.Name) {
				done = append(done, fmt.Sprintf("%s:amd64 (%s, %s)", p.Name, p.From, p.To))
				return true
			}
			return false
		})
		for _, n := range args {
			switch n {
			case "linux-image-amd64":
				f.newKernel = true
			case "libssl3t64":
				f.stale = append(f.stale, "/system.slice/ssh.service", "/system.slice/docker.service", "/system.slice/cortex-core.service")
			}
		}
		now := time.Now().Format("2006-01-02  15:04:05")
		f.files[historyFile] += fmt.Sprintf("\nStart-Date: %s\nCommandline: apt-get -y -o DPkg::Lock::Timeout=600 install\nUpgrade: %s\nEnd-Date: %s\n", now, strings.Join(done, ", "), now)
	}
}
