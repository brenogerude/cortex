// internal/accounts/read.go - reads the machine's accounts: passwd, group and
// shadow, sudo's own answer on who is an administrator, and sshd's own answer
// on who may enter.
package accounts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"cortex/api/internal/types"
)

// entry is one passwd line.
type entry struct {
	name             string
	uid, gid         int
	full, home, path string
}

func parsePasswd(text string) []entry {
	var out []entry
	for _, l := range strings.Split(text, "\n") {
		f := strings.Split(l, ":")
		if len(f) < 7 {
			continue
		}
		uid, err1 := strconv.Atoi(f[2])
		gid, err2 := strconv.Atoi(f[3])
		if err1 != nil || err2 != nil {
			continue
		}
		full, _, _ := strings.Cut(f[4], ",")
		out = append(out, entry{f[0], uid, gid, full, f[5], f[6]})
	}
	return out
}

type group struct {
	name    string
	gid     int
	members []string
}

func parseGroup(text string) []group {
	var out []group
	for _, l := range strings.Split(text, "\n") {
		f := strings.Split(l, ":")
		if len(f) < 4 {
			continue
		}
		gid, err := strconv.Atoi(f[2])
		if err != nil {
			continue
		}
		g := group{name: f[0], gid: gid, members: []string{}}
		for _, m := range strings.Split(f[3], ",") {
			if m = strings.TrimSpace(m); m != "" {
				g.members = append(g.members, m)
			}
		}
		out = append(out, g)
	}
	return out
}

// secret is what the page needs from a shadow line; the hash is dropped here,
// but for a fingerprint of it.
type secret struct {
	state   types.PasswordState
	expired bool
	stamp   string // changes when the password does; says nothing about it
}

func parseShadow(text string, now time.Time) map[string]secret {
	today := now.Unix() / 86400
	out := map[string]secret{}
	for _, l := range strings.Split(text, "\n") {
		f := strings.Split(l, ":")
		if len(f) < 8 {
			continue
		}
		s := secret{state: types.PasswordSet}
		rest := strings.TrimLeft(f[1], "!")
		sum := sha256.Sum256([]byte(f[0] + ":" + rest))
		s.stamp = hex.EncodeToString(sum[:])
		switch {
		case f[1] == "":
			s.state = types.PasswordEmpty
		case rest == "" || rest == "*" || rest[0] != '$' && len(rest) < 13:
			s.state = types.PasswordNone
		case rest != f[1]:
			s.state = types.PasswordLocked
		}
		if day, err := strconv.ParseInt(f[7], 10, 64); err == nil && day <= today {
			s.expired = true
		}
		out[f[0]] = s
	}
	return out
}

// canLogin reports whether a shell lets a person in.
func canLogin(shell string) bool {
	switch path.Base(shell) {
	case "nologin", "false", "sync", "halt", "shutdown":
		return false
	}
	return true
}

func isPerson(uid int) bool { return uid >= firstUID && uid <= lastUID }

// sudoRights reads `sudo -l -U name`: whether it may run everything as
// root, and whether without its password.
func sudoRights(out string) (admin, noPassword bool) {
	_, rules, ok := strings.Cut(out, "may run the following commands")
	if !ok {
		return false, false
	}
	for _, l := range strings.Split(rules, "\n")[1:] {
		l = strings.TrimSpace(l)
		who, cmd, ok := strings.Cut(l, ")")
		if !ok || !strings.HasPrefix(who, "(ALL") && !strings.HasPrefix(who, "(root") {
			continue
		}
		cmd = strings.TrimSpace(cmd)
		bare := strings.TrimSpace(strings.TrimPrefix(cmd, "NOPASSWD:"))
		if bare != "ALL" {
			continue
		}
		admin = true
		noPassword = bare != cmd // the last rule wins, as in sudo
	}
	return admin, noPassword
}

// snapshot is one reading of the machine, with what a change needs beyond
// the page's data.
type snapshot struct {
	data    types.AccountsData
	entries map[string]entry
	secrets map[string]secret
	synced  map[string]string // the password stamp Samba was last given, by name
	sshd    sshdView
	noPass  []string // the accounts in Cortex's own no-password sudoers file
}

func (s *snapshot) user(name string) *types.AccountUser {
	for i := range s.data.Users {
		if s.data.Users[i].Name == name {
			return &s.data.Users[i]
		}
	}
	return nil
}

func (s *snapshot) group(name string) *types.AccountGroup {
	for i := range s.data.Groups {
		if s.data.Groups[i].Name == name {
			return &s.data.Groups[i]
		}
	}
	return nil
}

var groupNotes = map[string]string{
	"docker": "Anyone in it controls every container, which is the same as being root.",
	"adm":    "Reads the system's logs.",
	"disk":   "Reads and writes the disks directly, which is the same as being root.",
	"shadow": "Reads every password hash.",
}

// read takes a fresh reading. self is the account signed in to Cortex, if it
// is one of this machine's.
func (s *Service) read(ctx context.Context, self string) (*snapshot, error) {
	pw, err := s.d.ReadFile(s.d.Passwd)
	if err != nil {
		return nil, err
	}
	gr, err := s.d.ReadFile(s.d.Group)
	if err != nil {
		return nil, err
	}
	sh, err := s.d.Run(ctx, []string{"cat", s.d.Shadow})
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", s.d.Shadow, err)
	}
	secrets := parseShadow(sh, s.d.Now())
	groups := parseGroup(string(gr))
	names := map[int]string{}
	in := map[string][]string{}
	for _, g := range groups {
		names[g.gid] = g.name
		for _, m := range g.members {
			in[m] = append(in[m], g.name)
		}
	}
	out := &snapshot{entries: map[string]entry{}, secrets: secrets, synced: map[string]string{}}
	if b, err := s.d.ReadFile(s.d.Synced); err == nil {
		if err := json.Unmarshal(b, &out.synced); err != nil || out.synced == nil {
			out.synced = map[string]string{} // unreadable: every password asks to be synced again
		}
	}
	d := &out.data
	d.LoginGroup = LoginGroup
	for _, n := range []string{"sudo", "wheel"} {
		if d.AdminGroup == "" && slices.ContainsFunc(groups, func(g group) bool { return g.name == n }) {
			d.AdminGroup = n
		}
	}
	d.Shells = s.shells()
	if o, err := s.d.Run(ctx, []string{"cat", s.d.Sudoers}); err == nil {
		out.noPass = noPasswordNames(o)
	}
	samba, installed := s.sambaUsers(ctx)
	d.Samba = installed

	d.Users = []types.AccountUser{}
	primary := map[int][]string{}
	for _, e := range parsePasswd(string(pw)) {
		if _, dup := out.entries[e.name]; dup {
			continue
		}
		out.entries[e.name] = e
		primary[e.gid] = append(primary[e.gid], e.name)
		u := types.AccountUser{Name: e.name, UID: e.uid, FullName: e.full, Home: e.home, Shell: e.path, PrimaryGroup: names[e.gid],
			Groups: append([]string{}, in[e.name]...), Password: types.PasswordNone, SSH: types.SSHOff, Keys: []types.SSHKey{},
			System: e.uid != 0 && !isPerson(e.uid), Samba: samba[e.name], Self: self != "" && e.name == self}
		if u.PrimaryGroup != "" && !slices.Contains(u.Groups, u.PrimaryGroup) {
			u.Groups = append(u.Groups, u.PrimaryGroup)
		}
		sort.Strings(u.Groups)
		if x, ok := secrets[e.name]; ok {
			u.Password, u.Disabled = x.state, x.expired
			u.SambaStale = u.Samba && out.synced[e.name] != x.stamp
		}
		if e.name == s.d.Service || e.name == LoginGroup {
			u.Protected = "Cortex itself runs as it"
		} else if u.System {
			u.Protected = "it belongs to a package"
		} else if !nameRe.MatchString(e.name) {
			u.Protected = "its name has characters Cortex does not handle"
		}
		u.Admin = e.uid == 0
		if !u.System && e.uid != 0 {
			if o, err := s.d.Run(ctx, []string{"env", "LC_ALL=C", "sudo", "-l", "-U", e.name}); err == nil {
				u.Admin, u.SudoNoPassword = sudoRights(o)
			}
		}
		u.Cortex = cortexLogin(u)
		d.Users = append(d.Users, u)
	}
	sort.Slice(d.Users, func(i, j int) bool { return d.Users[i].UID < d.Users[j].UID })

	d.Groups = []types.AccountGroup{}
	for _, g := range groups {
		v := types.AccountGroup{Name: g.name, GID: g.gid, Members: g.members, Primary: primary[g.gid], System: !isPerson(g.gid), Note: groupNotes[g.name]}
		if v.Primary == nil {
			v.Primary = []string{}
		}
		switch {
		case g.name == d.AdminGroup:
			v.Note = "Its members run anything as root with sudo."
			v.Protected = "it says who is an administrator"
		case g.name == LoginGroup:
			v.Note = "Its members sign in to Cortex, which controls the whole machine."
			v.Protected = "it says who signs in to Cortex"
		case v.System:
			v.Protected = "it belongs to a package"
		case len(v.Primary) > 0:
			v.Protected = "it is the main group of " + strings.Join(v.Primary, ", ")
		}
		d.Groups = append(d.Groups, v)
	}
	sort.Slice(d.Groups, func(i, j int) bool { return d.Groups[i].Name < d.Groups[j].Name })

	s.readSSH(ctx, out)
	return out, nil
}

// cortexLogin mirrors what the sign-in checks (auth/sysauth): the group, a
// password, an account that is not disabled, never root.
func cortexLogin(u types.AccountUser) bool {
	return u.UID != 0 && slices.Contains(u.Groups, LoginGroup) && u.Password == types.PasswordSet && !u.Disabled
}

func (s *Service) shells() []string {
	out := []string{}
	b, _ := s.d.ReadFile(s.d.Shells)
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		// /bin/x and /usr/bin/x are one file on a merged /usr.
		if strings.HasPrefix(l, "/") && !slices.Contains(out, strings.Replace(l, "/usr/bin/", "/bin/", 1)) {
			out = append(out, l)
		}
	}
	return append(out, NoLogin)
}

// sambaUsers are the accounts Samba knows, and whether Samba is
// here at all.
func (s *Service) sambaUsers(ctx context.Context) (map[string]bool, bool) {
	o, err := s.d.Run(ctx, []string{"pdbedit", "-L"})
	if err != nil {
		return nil, false
	}
	out := map[string]bool{}
	for _, l := range strings.Split(o, "\n") {
		if n, _, ok := strings.Cut(strings.TrimSpace(l), ":"); ok && n != "" {
			out[n] = true
		}
	}
	return out, true
}
