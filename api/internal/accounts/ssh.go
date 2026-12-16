// internal/accounts/ssh.go - who may enter over SSH. Cortex keeps one file,
// 10-cortex.conf, beside the machine's own sshd_config; sshd itself is asked
// what it makes of the whole, before and after. A change that takes access
// away from someone goes back by itself unless it is kept.
package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	"cortex/api/internal/types"
)

const sshMarker = "# Written by Cortex (Users and Groups). Changes made here are overwritten."

// sshdView is what sshd answered about the accounts.
type sshdView struct {
	managed bool
	carry   []string // packages' accounts with a login shell that may enter: kept as they are
	files   []string // authorized_keys files, relative to the home folder
}

// sshdConf is the part of `sshd -T` the page reads.
type sshdConf map[string][]string

func (c sshdConf) one(k string) string {
	if len(c[k]) == 0 {
		return ""
	}
	return c[k][0]
}

// effective asks sshd what it would do for one account.
func (s *Service) effective(ctx context.Context, name string) (sshdConf, error) {
	argv := []string{"sshd", "-T", "-C", "user=" + name + ",host=localhost,addr=127.0.0.1"}
	o, err := s.d.Run(ctx, argv)
	if err != nil && strings.Contains(o, "privilege separation directory") {
		// A socket-started sshd makes it only when someone connects.
		if _, merr := s.d.Run(ctx, []string{"mkdir", "-p", "-m", "755", "/run/sshd"}); merr == nil {
			o, err = s.d.Run(ctx, argv)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("sshd: %s", firstLine(o, err))
	}
	c := sshdConf{}
	for _, l := range strings.Split(o, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), " ")
		if ok {
			c[k] = append(c[k], strings.Fields(v)...)
		}
	}
	return c, nil
}

// listed reports whether a name matches one of sshd's user patterns. A
// pattern may end in @host, which only narrows it.
func listed(patterns []string, names ...string) bool {
	for _, p := range patterns {
		p, _, _ = strings.Cut(p, "@")
		for _, n := range names {
			if ok, err := path.Match(p, n); err == nil && ok {
				return true
			}
		}
	}
	return false
}

func access(c sshdConf, u types.AccountUser) types.SSHAccess {
	switch {
	case !canLogin(u.Shell), listed(c["denyusers"], u.Name), listed(c["denygroups"], u.Groups...),
		len(c["allowusers"]) > 0 && !listed(c["allowusers"], u.Name),
		len(c["allowgroups"]) > 0 && !listed(c["allowgroups"], u.Groups...):
		return types.SSHOff
	}
	password := c.one("passwordauthentication") == "yes" || c.one("kbdinteractiveauthentication") == "yes"
	if u.UID == 0 {
		switch c.one("permitrootlogin") {
		case "no":
			return types.SSHOff
		case "yes":
		default:
			return types.SSHKeyOnly
		}
	}
	if password {
		return types.SSHPassword
	}
	return types.SSHKeyOnly
}

// foreign says why Cortex must not write the list: another file decides.
func foreign(c sshdConf, ours []string) string {
	for _, k := range []string{"denyusers", "allowgroups", "denygroups"} {
		if len(c[k]) > 0 {
			return "sshd_config already decides who enters (" + map[string]string{"denyusers": "DenyUsers", "allowgroups": "AllowGroups", "denygroups": "DenyGroups"}[k] + "), so Cortex leaves it alone"
		}
	}
	for _, u := range c["allowusers"] {
		if !slices.Contains(ours, u) {
			return "sshd_config already decides who enters (AllowUsers), so Cortex leaves it alone"
		}
	}
	if c.one("pubkeyauthentication") == "no" {
		return "sshd_config turns SSH keys off, so Cortex leaves it alone"
	}
	return ""
}

func allowUsers(conf string) []string {
	var out []string
	for _, l := range strings.Split(conf, "\n") {
		if f := strings.Fields(l); len(f) > 1 && f[0] == "AllowUsers" {
			out = append(out, f[1:]...)
		}
	}
	return out
}

func (s *Service) readSSH(ctx context.Context, snap *snapshot) {
	d := &snap.data
	if s.pending != nil {
		p := *s.pending
		d.SSH.Pending = &types.PendingChange{Summary: p.summary, Deadline: p.deadline.UTC().Format(time.RFC3339)}
	}
	first, err := s.effective(ctx, "root")
	if err != nil {
		if !strings.Contains(err.Error(), "not found") {
			d.SSH.Installed, d.SSH.Foreign = true, err.Error()
		}
		return
	}
	conf, rerr := s.d.ReadFile(s.d.SSHConf)
	snap.sshd.managed = rerr == nil
	d.SSH.Installed, d.SSH.Managed = true, rerr == nil
	d.SSH.Foreign = foreign(first, allowUsers(string(conf)))
	for _, f := range first["authorizedkeysfile"] {
		f = strings.TrimPrefix(f, "%h/")
		if f != "none" && !strings.HasPrefix(f, "/") && !strings.Contains(f, "%") && !strings.Contains(f, "..") {
			snap.sshd.files = append(snap.sshd.files, f)
		}
	}
	for i := range d.Users {
		u := &d.Users[i]
		if u.System {
			if access(first, *u) != types.SSHOff {
				snap.sshd.carry = append(snap.sshd.carry, u.Name)
			}
			continue
		}
		c := first
		if u.UID != 0 {
			if c, err = s.effective(ctx, u.Name); err != nil {
				u.KeysError = err.Error()
				continue
			}
		}
		u.SSH = access(c, *u)
		if len(snap.sshd.files) == 0 {
			u.KeysError = "sshd_config keeps the keys outside the home folders"
			continue
		}
		for _, f := range snap.sshd.files {
			text, err := s.keysFile(ctx, u.Name, path.Join(u.Home, f))
			if err != nil {
				u.KeysError = err.Error()
				break
			}
			u.Keys = append(u.Keys, parseKeys(text)...)
		}
	}
}

// renderSSH writes the whole list. Root's way in has its own directive; the
// others get a block each way, so the machine's own default does not matter.
func renderSSH(want map[string]types.SSHAccess, carry []string) string {
	var keys, passwords []string
	for _, n := range slices.Sorted(maps.Keys(want)) {
		switch want[n] {
		case types.SSHKeyOnly:
			keys = append(keys, n)
		case types.SSHPassword:
			passwords = append(passwords, n)
		}
	}
	all := append(append(append([]string{}, keys...), passwords...), carry...)
	sort.Strings(all)
	root := map[types.SSHAccess]string{types.SSHKeyOnly: "prohibit-password", types.SSHPassword: "yes"}[want["root"]]
	if root == "" {
		root = "no"
	}
	out := sshMarker + "\nAllowUsers " + strings.Join(all, " ") + "\nPermitRootLogin " + root + "\n"
	if len(keys) > 0 {
		out += "\nMatch User " + strings.Join(keys, ",") + "\n  PasswordAuthentication no\n  KbdInteractiveAuthentication no\n"
	}
	if len(passwords) > 0 {
		out += "\nMatch User " + strings.Join(passwords, ",") + "\n  PasswordAuthentication yes\n"
	}
	return out
}

var rank = map[types.SSHAccess]int{types.SSHOff: 0, types.SSHKeyOnly: 1, types.SSHPassword: 2}

// current is everyone's access now, as the starting point of a new list.
func (snap *snapshot) current() map[string]types.SSHAccess {
	out := map[string]types.SSHAccess{}
	for _, u := range snap.data.Users {
		if !u.System {
			out[u.Name] = u.SSH
		}
	}
	return out
}

// sshBackup is the file as it was before a change, also kept on disk while
// the change waits, so a restart in between still undoes it.
type sshBackup struct {
	Existed bool   `json:"existed"`
	Content string `json:"content"`
}

// pending is an applied change waiting for Keep.
type pending struct {
	summary  string
	deadline time.Time
	prev     sshBackup
	stop     func() bool
}

// setSSH writes the list, makes sshd read it back and reloads it. When
// someone who could enter no longer can, the change waits to be kept.
func (s *Service) setSSH(ctx context.Context, snap *snapshot, want map[string]types.SSHAccess, summary string) error {
	if !snap.data.SSH.Installed {
		return invalid("this machine has no SSH server")
	}
	if f := snap.data.SSH.Foreign; f != "" {
		return invalid("%s", f)
	}
	narrower, someone := false, false
	for n, a := range snap.current() {
		w, stays := want[n]
		if stays && rank[w] < rank[a] {
			narrower = true
		}
	}
	for _, a := range want {
		someone = someone || a != types.SSHOff
	}
	if !someone {
		return invalid("at least one account must keep SSH access; stop the ssh service to close it for everyone")
	}
	prev := sshBackup{}
	if b, err := s.d.ReadFile(s.d.SSHConf); err == nil {
		prev = sshBackup{true, string(b)}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	text := renderSSH(want, snap.sshd.carry)
	if prev.Existed && prev.Content == text {
		return nil
	}
	if narrower {
		b, _ := json.Marshal(prev)
		if err := s.d.WriteFile(s.d.State, b, 0o600); err != nil {
			return err
		}
	}
	err := s.d.WriteFile(s.d.SSHConf, []byte(text), 0o644)
	if err == nil {
		err = s.verifySSH(ctx, snap, want)
	}
	if err == nil {
		err = s.reloadSSH(ctx)
	}
	if err != nil {
		if rerr := s.restoreSSH(ctx, prev); rerr != nil {
			return fmt.Errorf("%w; putting the old list back also failed: %v", err, rerr)
		}
		return err
	}
	if !narrower {
		return nil
	}
	p := &pending{summary: summary, deadline: s.d.Now().Add(s.d.Confirm), prev: prev}
	p.stop = s.d.After(s.d.Confirm, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.pending != p {
			return
		}
		log.Printf("accounts: %q not kept in %s, reverting", summary, s.d.Confirm)
		ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
		defer cancel()
		if err := s.revertSSH(ctx); err != nil {
			log.Printf("accounts: revert: %v", err)
		}
	})
	s.pending = p
	return nil
}

// verifySSH makes sshd check the syntax and answer for every account, so a
// machine whose sshd_config never reads the file is found out here.
func (s *Service) verifySSH(ctx context.Context, snap *snapshot, want map[string]types.SSHAccess) error {
	if o, err := s.d.Run(ctx, []string{"sshd", "-t"}); err != nil {
		return fmt.Errorf("sshd refused the list: %s", firstLine(o, err))
	}
	for n, a := range want {
		u := snap.user(n)
		if u == nil {
			continue
		}
		c, err := s.effective(ctx, n)
		if err != nil {
			return err
		}
		if got := access(c, *u); got != a {
			return invalid("sshd_config overrides Cortex's list (%s would get %q, not %q), so nothing was changed", n, got, a)
		}
	}
	return nil
}

// reloadSSH makes a running sshd read its files again; open sessions stay.
func (s *Service) reloadSSH(ctx context.Context) error {
	for _, unit := range []string{"ssh", "sshd"} {
		if o, err := s.d.Run(ctx, []string{"systemctl", "is-active", unit}); err == nil && strings.TrimSpace(o) == "active" {
			if o, err := s.d.Run(ctx, []string{"systemctl", "reload", unit}); err != nil {
				return fmt.Errorf("reload %s: %s", unit, firstLine(o, err))
			}
			return nil
		}
	}
	return nil
}

func (s *Service) restoreSSH(ctx context.Context, b sshBackup) error {
	var err error
	if b.Existed {
		err = s.d.WriteFile(s.d.SSHConf, []byte(b.Content), 0o644)
	} else if err = s.d.Remove(s.d.SSHConf); errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return err
	}
	if err := s.reloadSSH(ctx); err != nil {
		return err
	}
	return s.dropState()
}

func (s *Service) dropState() error {
	if err := s.d.Remove(s.d.State); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (s *Service) revertSSH(ctx context.Context) error {
	p := s.pending
	s.pending = nil
	return s.restoreSSH(ctx, p.prev)
}

// Recover undoes a change that was still waiting when Cortex stopped.
func (s *Service) Recover(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.d.ReadFile(s.d.State)
	if err != nil {
		return
	}
	var prev sshBackup
	if err := json.Unmarshal(b, &prev); err != nil {
		log.Printf("accounts: %s: %v", s.d.State, err)
		return
	}
	log.Printf("accounts: an SSH change was never kept, putting the old list back")
	if err := s.restoreSSH(ctx, prev); err != nil {
		log.Printf("accounts: revert: %v", err)
	}
}
