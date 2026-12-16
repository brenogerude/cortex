// internal/accounts/fake.go - a machine's accounts in memory, for the dev
// loop (SYSTEM_MOCK=1) and the tests. It answers the commands the service
// runs, sudo and sshd included, from the same state the files are made of.
package accounts

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FakeUser is one account of the fake machine. Hash is its shadow field.
type FakeUser struct {
	Name, Full, Home, Shell, Hash string
	UID                           int
	Expired                       bool
}

// FakeHost is the machine. FailOn makes a command fail: "chpasswd" or
// "systemctl reload" maps to what it prints. SSHIgnored is an sshd_config
// that does not read Cortex's file; SSHExtra are directives of its own.
type FakeHost struct {
	mu         sync.Mutex
	Users      []*FakeUser
	Groups     map[string]int
	Members    map[string][]string
	Files      map[string]string
	Keys       map[string]string
	Samba      map[string]bool
	NoSamba    bool
	NoSSH      bool
	SSHIgnored bool
	SSHExtra   map[string]string
	FailOn     map[string]string
	Calls      []string
	Stdin      []string
	Time       time.Time
	timers     []*fakeTimer
	realTime   bool
}

type fakeTimer struct {
	at   time.Time
	f    func()
	done bool
}

const (
	fakeKeyA = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f ana@laptop"
	fakeSSH  = "/fake/10-cortex.conf"
	fakeSudo = "/fake/cortex-nopasswd"
	fakeWait = "/fake/ssh-revert.json"
	fakeSync = "/fake/samba-synced.json"
)

// NewFake is a home server: root, an administrator, a plain account, Cortex's
// own and a few of packages.
func NewFake() *FakeHost {
	return &FakeHost{
		Users: []*FakeUser{
			{Name: "root", Full: "root", Home: "/root", Shell: "/bin/bash", Hash: "$y$password"},
			{Name: "daemon", Full: "daemon", UID: 1, Home: "/usr/sbin", Shell: NoLogin, Hash: "*"},
			{Name: "sshd", UID: 100, Home: "/run/sshd", Shell: NoLogin, Hash: "!"},
			{Name: "git", UID: 110, Home: "/srv/git", Shell: "/usr/bin/git-shell", Hash: "!"},
			{Name: "ana", Full: "Ana Souza", UID: 1000, Home: "/home/ana", Shell: "/bin/bash", Hash: "$y$password"},
			{Name: "cortex", UID: 1001, Home: "/home/cortex", Shell: NoLogin, Hash: "!"},
			{Name: "bob", Full: "Bob", UID: 1002, Home: "/home/bob", Shell: "/bin/bash", Hash: "$y$password"},
		},
		Groups:  map[string]int{"root": 0, "daemon": 1, "adm": 4, "sudo": 27, "users": 100, "sshd": 101, "git": 110, "docker": 989, "ana": 1000, "cortex": 1001, "bob": 1002, "media": 1100},
		Members: map[string][]string{"sudo": {"ana"}, "docker": {"ana", "cortex"}, "cortex": {"ana"}, "media": {"bob"}},
		Files:   map[string]string{"/etc/shells": "# shells\n/bin/sh\n/usr/bin/sh\n/bin/bash\n/usr/bin/bash\n/usr/bin/dash\n"},
		Keys:    map[string]string{"/home/ana/.ssh/authorized_keys": fakeKeyA + "\n"},
		Samba:   map[string]bool{"bob": true}, SSHExtra: map[string]string{}, FailOn: map[string]string{}, realTime: true,
	}
}

// Deps are the service's, answered by the fake.
func (f *FakeHost) Deps() Deps {
	return Deps{Run: f.run, RunInput: f.runInput, ReadFile: f.readFile, Service: "cortex",
		SSHConf: fakeSSH, Sudoers: fakeSudo, State: fakeWait, Synced: fakeSync,
		WriteFile: func(p string, b []byte, _ os.FileMode) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.Files[p] = string(b)
			return nil
		},
		Remove: func(p string) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			if _, ok := f.Files[p]; !ok {
				return fs.ErrNotExist
			}
			delete(f.Files, p)
			return nil
		},
		ReadKeys: func(_ context.Context, _, file string) (string, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.Keys[file], nil
		},
		WriteKeys: func(_ context.Context, _, file, text string) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.Keys[file] = text
			return nil
		},
		Now: f.now, After: f.after,
	}
}

func (f *FakeHost) now() time.Time {
	if f.realTime {
		return time.Now()
	}
	return f.Time
}

func (f *FakeHost) after(d time.Duration, fn func()) func() bool {
	if f.realTime {
		return time.AfterFunc(d, fn).Stop
	}
	t := &fakeTimer{at: f.Time.Add(d), f: fn}
	f.timers = append(f.timers, t)
	return func() bool { was := !t.done; t.done = true; return was }
}

// Advance moves the fake clock and runs what came due.
func (f *FakeHost) Advance(d time.Duration) {
	f.Time = f.Time.Add(d)
	for _, t := range f.timers {
		if !t.done && !t.at.After(f.Time) {
			t.done = true
			t.f()
		}
	}
}

func (f *FakeHost) user(name string) *FakeUser {
	for _, u := range f.Users {
		if u.Name == name {
			return u
		}
	}
	return nil
}

func (f *FakeHost) readFile(p string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var b strings.Builder
	switch p {
	case "/etc/passwd":
		for _, u := range f.Users {
			fmt.Fprintf(&b, "%s:x:%d:%d:%s,,,:%s:%s\n", u.Name, u.UID, f.Groups[u.Name], u.Full, u.Home, u.Shell)
		}
	case "/etc/group":
		for g, id := range f.Groups {
			fmt.Fprintf(&b, "%s:x:%d:%s\n", g, id, strings.Join(f.Members[g], ","))
		}
	default:
		t, ok := f.Files[p]
		if !ok {
			return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
		}
		return []byte(t), nil
	}
	return []byte(b.String()), nil
}

func (f *FakeHost) runInput(ctx context.Context, argv []string, stdin string) (string, error) {
	f.mu.Lock()
	f.Stdin = append(f.Stdin, stdin)
	f.mu.Unlock()
	if argv[0] == "chpasswd" || argv[0] == "smbpasswd" || argv[0] == chkpwd {
		argv = append(slices.Clone(argv), "\x00"+stdin)
	}
	return f.run(ctx, argv)
}

func fail(out string) (string, error) { return out, errors.New("exit status 1") }

func (f *FakeHost) run(_ context.Context, argv []string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	line := strings.Join(argv, " ")
	cmd, _, _ := strings.Cut(line, " \x00")
	f.Calls = append(f.Calls, cmd)
	for k, out := range f.FailOn {
		if strings.HasPrefix(cmd, k) {
			return fail(out)
		}
	}
	last := argv[len(argv)-1]
	switch argv[0] {
	case "cat":
		if last == "/etc/shadow" {
			return f.shadow(), nil
		}
		if t, ok := f.Files[last]; ok {
			return t, nil
		}
		return fail("cat: " + last + ": No such file or directory")
	case "test":
		return fail("")
	case "env":
		return f.sudoList(last), nil
	case "pdbedit":
		if f.NoSamba {
			return fail("sudo: pdbedit: command not found")
		}
		if argv[1] == "-x" {
			delete(f.Samba, last)
			return "", nil
		}
		out := ""
		for n := range f.Samba {
			out += n + ":1000:\n"
		}
		return out, nil
	case "smbpasswd":
		switch argv[1] {
		case "-s":
			f.Samba[argv[3]] = true
		}
		return "", nil
	case "sshd":
		if f.NoSSH {
			return fail("sudo: sshd: command not found")
		}
		if argv[1] == "-t" {
			return "", nil
		}
		name, _, _ := strings.Cut(strings.TrimPrefix(last, "user="), ",")
		return f.sshd(name), nil
	case "systemctl":
		if argv[1] == "is-active" && last != "ssh" {
			return fail("inactive")
		}
		return "active", nil
	case "visudo", "mkdir":
		return "", nil
	case "chpasswd":
		n, p, _ := strings.Cut(strings.TrimSpace(strings.TrimPrefix(last, "\x00")), ":")
		u := f.user(n)
		if u == nil || p == "" {
			return fail("chpasswd: no such account")
		}
		u.Hash = "$y$" + p
		return "", nil
	case chkpwd: // the fake's hash is the password itself
		if u := f.user(argv[1]); u == nil || u.Hash != "$y$"+strings.Trim(last, "\x00") {
			return fail("")
		}
		return "", nil
	case "useradd":
		return f.useradd(argv[1:])
	case "usermod":
		return f.usermod(argv[1], argv[2], last)
	case "userdel":
		f.Users = slices.DeleteFunc(f.Users, func(u *FakeUser) bool { return u.Name == last })
		delete(f.Groups, last)
		for g := range f.Members {
			f.leave(last, g)
		}
		if argv[1] == "--remove" {
			delete(f.Keys, "/home/"+last+"/.ssh/authorized_keys")
		}
		return "", nil
	case "groupadd":
		f.Groups[last] = f.nextID()
		return "", nil
	case "groupdel":
		delete(f.Groups, last)
		delete(f.Members, last)
		return "", nil
	case "gpasswd":
		f.leave(argv[2], last)
		if argv[1] == "-a" {
			f.Members[last] = append(f.Members[last], argv[2])
		}
		return "", nil
	}
	return fail(argv[0] + ": the fake machine does not know this")
}

func (f *FakeHost) leave(name, group string) {
	f.Members[group] = slices.DeleteFunc(f.Members[group], func(m string) bool { return m == name })
}

func (f *FakeHost) nextID() int {
	id := firstUID
	for _, v := range f.Groups {
		if isPerson(v) && v >= id {
			id = v + 1
		}
	}
	return id
}

func (f *FakeHost) shadow() string {
	out := ""
	for _, u := range f.Users {
		day := ""
		if u.Expired {
			day = "1"
		}
		out += u.Name + ":" + u.Hash + ":20000:0:99999:7::" + day + ":\n"
	}
	return out
}

func (f *FakeHost) sudoList(name string) string {
	rule := ""
	if slices.Contains(f.Members["sudo"], name) {
		rule = "    (ALL : ALL) ALL\n"
	}
	if name == "cortex" || strings.Contains(f.Files[fakeSudo], "\n"+name+" ALL=") {
		rule += "    (ALL : ALL) NOPASSWD: ALL\n"
	}
	if rule == "" {
		return "User " + name + " is not allowed to run sudo on nas."
	}
	return "Matching Defaults entries for " + name + " on nas:\n    env_reset\n\nUser " + name + " may run the following commands on nas:\n" + rule
}

// sshd applies Cortex's file the way sshd does: the first value wins, a
// Match block speaks only for the accounts it names.
func (f *FakeHost) sshd(name string) string {
	v := map[string]string{"permitrootlogin": "without-password", "pubkeyauthentication": "yes", "passwordauthentication": "yes",
		"kbdinteractiveauthentication": "no", "authorizedkeysfile": ".ssh/authorized_keys .ssh/authorized_keys2"}
	for k, x := range f.SSHExtra {
		v[k] = x
	}
	if !f.SSHIgnored {
		applies := true
		for _, l := range strings.Split(f.Files[fakeSSH], "\n") {
			w := strings.Fields(l)
			if len(w) < 2 || w[0] == "#" {
				continue
			}
			if w[0] == "Match" {
				applies = slices.Contains(strings.Split(w[2], ","), name)
			} else if applies {
				k := strings.ToLower(w[0])
				if k == "allowusers" && v[k] != "" {
					w = append(w, v[k])
				}
				v[k] = strings.Join(w[1:], " ")
			}
		}
	}
	out := ""
	for k, x := range v {
		out += k + " " + x + "\n"
	}
	return out
}

func (f *FakeHost) useradd(a []string) (string, error) {
	u := &FakeUser{Name: a[len(a)-1], Hash: "!", UID: f.nextID()}
	u.Home = "/home/" + u.Name
	for i, x := range a[:len(a)-1] {
		switch x {
		case "--shell":
			u.Shell = a[i+1]
		case "--comment":
			u.Full = a[i+1]
		case "--groups":
			for _, g := range strings.Split(a[i+1], ",") {
				f.Members[g] = append(f.Members[g], u.Name)
			}
		}
	}
	f.Groups[u.Name] = u.UID
	f.Users = append(f.Users, u)
	return "", nil
}

func (f *FakeHost) usermod(flag, val, name string) (string, error) {
	u := f.user(name)
	if u == nil {
		return fail("usermod: user '" + name + "' does not exist")
	}
	switch flag {
	case "--comment":
		u.Full = val
	case "--shell":
		u.Shell = val
	case "--groups":
		for g := range f.Members {
			f.leave(name, g)
		}
		for _, g := range strings.Split(val, ",") {
			if g != "" {
				f.Members[g] = append(f.Members[g], name)
			}
		}
	case "--expiredate":
		u.Expired = val != ""
	case "--lock":
		u.Hash = "!" + strings.TrimPrefix(u.Hash, "!")
	case "--unlock":
		u.Hash = strings.TrimPrefix(u.Hash, "!")
	default:
		return fail("usermod: unknown option " + strconv.Quote(flag))
	}
	return "", nil
}
