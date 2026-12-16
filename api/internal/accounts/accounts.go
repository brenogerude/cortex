// internal/accounts/accounts.go - the Users and Groups page: the Linux
// accounts and groups of this machine, with the passwords, administrator
// rights, SSH access and keys, Cortex sign-in and Samba access of each.
//
// Safety rules:
//   - Packages' accounts, and the one Cortex runs as, are shown, never changed.
//     Root keeps its account; only its password, SSH access and keys change.
//   - No change leaves the machine without a usable administrator, or without
//     anyone who can sign in to Cortex. Nobody removes or disables the
//     account they are signed in with.
//   - A password goes to chpasswd or smbpasswd on stdin: never in an argument,
//     a log or an answer. Hashes never leave the reader.
//   - File Sharing takes the account's own password. Samba keeps its own hash
//     of it, so whatever sets one here sets both; a change made elsewhere is
//     noticed by the stamp of the last one given to Samba.
//   - Files in a home folder are read and written as their owner, so a link
//     planted there leads nowhere its owner could not already reach.
//   - Taking SSH access away waits for Keep (ssh.go).
//   - One change runs at a time, and finishes even if the page goes away.
package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/user"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/btrfs"
	"cortex/api/lib/cron"
	"cortex/api/lib/privfs"
)

const (
	// LoginGroup is the group whose members sign in to Cortex.
	LoginGroup = "cortex"
	// NoLogin is the shell of an account nobody opens a session with.
	NoLogin = "/usr/sbin/nologin"

	// People's accounts and groups, as in login.defs.
	firstUID, lastUID = 1000, 60000

	minPassword, maxPassword = 8, 256
	maxKeysText              = 64 << 10
	opTimeout                = time.Minute

	// chkpwd is pam_unix's own password check, as at the sign-in.
	chkpwd = "/usr/sbin/unix_chkpwd"
)

var (
	ErrInvalid   = errors.New("invalid request")
	ErrNotFound  = errors.New("no such account or group")
	ErrProtected = errors.New("protected")
	ErrBusy      = errors.New("another account change is running")
	ErrPending   = errors.New("an SSH change is waiting: keep it or revert it first")
)

// InvalidError carries a message that is safe to show.
type InvalidError struct{ Msg string }

func (e InvalidError) Error() string { return e.Msg }
func (e InvalidError) Unwrap() error { return ErrInvalid }

func invalid(f string, a ...any) error { return InvalidError{Msg: fmt.Sprintf(f, a...)} }

func protected(f string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrProtected, fmt.Sprintf(f, a...))
}

var (
	// newNameRe is what a new account or group may be called (and what the
	// sign-in accepts); nameRe is what an existing one may be, still free of
	// anything sshd, sudo or a shell would read as more than a name.
	newNameRe = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	nameRe    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,63}$`)
)

// Deps is everything the service touches on the host. Unset ones are the
// real thing.
type Deps struct {
	Run       func(ctx context.Context, argv []string) (string, error)
	RunInput  func(ctx context.Context, argv []string, stdin string) (string, error)
	ReadFile  func(path string) ([]byte, error)
	WriteFile func(path string, data []byte, perm os.FileMode) error
	Remove    func(path string) error
	// ReadKeys and WriteKeys act as the account that owns the file.
	ReadKeys  func(ctx context.Context, name, file string) (string, error)
	WriteKeys func(ctx context.Context, name, file, text string) error
	Now       func() time.Time
	After     func(d time.Duration, f func()) (stop func() bool)

	Passwd, Group, Shadow, Shells string
	SSHConf                       string        // Cortex's own sshd drop-in
	Sudoers                       string        // Cortex's own sudoers drop-in
	State                         string        // an SSH change waiting for Keep
	Synced                        string        // which password Samba was last given
	Service                       string        // the account this process runs as
	Confirm                       time.Duration // how long a change waits for Keep
}

// Service implements the Users and Groups page.
type Service struct {
	d       Deps
	mu      sync.Mutex
	pending *pending

	// revoke ends an account's Cortex sessions (set once, before serving).
	revoke func(name string)
}

// readKeys prints a file if it is there; writeKeys replaces it in one step.
const (
	readKeysSh  = `[ -e "$1" ] || exit 0; [ "$(wc -c < "$1")" -le 262144 ] || { echo "the file is too big"; exit 1; }; cat -- "$1"`
	writeKeysSh = `set -e; umask 077; d=$(dirname -- "$1"); mkdir -p -- "$d"; t=$(mktemp "$d/.cortex-keys.XXXXXX"); trap 'rm -f -- "$t"' EXIT; cat > "$t"; mv -f -- "$t" "$1"`
)

func New(d Deps) *Service {
	def := func(p *string, v string) {
		if *p == "" {
			*p = v
		}
	}
	def(&d.Passwd, "/etc/passwd")
	def(&d.Group, "/etc/group")
	def(&d.Shadow, "/etc/shadow")
	def(&d.Shells, "/etc/shells")
	def(&d.SSHConf, "/etc/ssh/sshd_config.d/10-cortex.conf")
	def(&d.Sudoers, "/etc/sudoers.d/cortex-nopasswd")
	def(&d.Synced, "/var/lib/cortex/samba-synced.json")
	if d.Service == "" {
		d.Service = LoginGroup
		if u, err := user.Current(); err == nil && u.Uid != "0" {
			d.Service = u.Username
		}
	}
	if d.Run == nil {
		d.Run = btrfs.Run
	}
	if d.RunInput == nil {
		d.RunInput = cron.RunInput
	}
	if d.ReadFile == nil {
		d.ReadFile = os.ReadFile
	}
	if d.WriteFile == nil {
		d.WriteFile = privfs.WriteFileAtomic
	}
	if d.Remove == nil {
		d.Remove = privfs.Remove
	}
	if d.ReadKeys == nil {
		d.ReadKeys = func(ctx context.Context, name, file string) (string, error) {
			return d.RunInput(ctx, []string{"-u", name, "--", "sh", "-c", readKeysSh, "sh", file}, "")
		}
	}
	if d.WriteKeys == nil {
		d.WriteKeys = func(ctx context.Context, name, file, text string) error {
			if o, err := d.RunInput(ctx, []string{"-u", name, "--", "sh", "-c", writeKeysSh, "sh", file}, text); err != nil {
				return errors.New("could not write the keys: " + firstLine(o, err))
			}
			return nil
		}
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.After == nil {
		d.After = func(t time.Duration, f func()) func() bool { return time.AfterFunc(t, f).Stop }
	}
	if d.Confirm == 0 {
		d.Confirm = 90 * time.Second
	}
	return &Service{d: d}
}

// OnRevoke sets what ends an account's Cortex sessions.
func (s *Service) OnRevoke(f func(name string)) { s.revoke = f }

func (s *Service) endSessions(name string) {
	if s.revoke != nil {
		s.revoke(name)
	}
}

func firstLine(out string, err error) string {
	l, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	if l == "" {
		return err.Error()
	}
	return l
}

// Data reads the page.
func (s *Service) Data(ctx context.Context, self string) (types.AccountsData, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, err := s.read(ctx, self)
	if err != nil {
		return types.AccountsData{}, err
	}
	return snap.data, nil
}

// change runs one mutation on a fresh reading and answers with another, so
// the page always shows the real state, failures included.
func (s *Service) change(ctx context.Context, self string, waits bool, f func(ctx context.Context, snap *snapshot) error) (types.AccountsData, error) {
	if !s.mu.TryLock() {
		return types.AccountsData{}, ErrBusy
	}
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), opTimeout)
	defer cancel()
	snap, err := s.read(ctx, self)
	if err != nil {
		return types.AccountsData{}, err
	}
	if s.pending != nil && !waits {
		return snap.data, ErrPending
	}
	ferr := f(ctx, snap)
	after, err := s.read(ctx, self)
	if err != nil {
		if ferr != nil {
			return types.AccountsData{}, ferr
		}
		return types.AccountsData{}, err
	}
	// Whoever could sign in to Cortex and no longer can is signed out now.
	for _, u := range snap.data.Users {
		if u.Cortex {
			if now := after.user(u.Name); now == nil || !now.Cortex {
				s.endSessions(u.Name)
			}
		}
	}
	return after.data, ferr
}

func (s *Service) run(ctx context.Context, argv ...string) error {
	if o, err := s.d.Run(ctx, argv); err != nil {
		return errors.New(argv[0] + ": " + strings.TrimPrefix(firstLine(o, err), argv[0]+": "))
	}
	return nil
}

// person is an account the page may change; root only where allowRoot.
func (snap *snapshot) person(name string, allowRoot bool) (*types.AccountUser, error) {
	u := snap.user(name)
	switch {
	case u == nil:
		return nil, fmt.Errorf("%w: %s", ErrNotFound, name)
	case u.Protected != "":
		return nil, protected("%s cannot be changed, %s", name, u.Protected)
	case u.UID == 0 && !allowRoot:
		return nil, protected("root always keeps its account and its rights")
	}
	return u, nil
}

// usableAdmin can become root from a session of its own.
func usableAdmin(u types.AccountUser) bool {
	return u.UID != 0 && u.Protected == "" && u.Admin && !u.Disabled && (u.Password == types.PasswordSet || u.SudoNoPassword)
}

// guard refuses a change that would take the last administrator or the last
// Cortex sign-in away. after edits a copy of the accounts the way the change
// would (an account renamed to "" is gone).
func (snap *snapshot) guard(after func(u *types.AccountUser)) error {
	var admins, logins, admins2, logins2 int
	for _, u := range snap.data.Users {
		if usableAdmin(u) {
			admins++
		}
		if cortexLogin(u) {
			logins++
		}
		u.Groups = slices.Clone(u.Groups)
		inAdmin := slices.Contains(u.Groups, snap.data.AdminGroup)
		after(&u)
		if u.Name == "" {
			continue
		}
		if now := slices.Contains(u.Groups, snap.data.AdminGroup); now != inAdmin {
			u.Admin = now
		}
		if usableAdmin(u) {
			admins2++
		}
		if cortexLogin(u) {
			logins2++
		}
	}
	if admins > 0 && admins2 == 0 {
		return protected("no administrator with a working password would be left")
	}
	if logins > 0 && logins2 == 0 {
		return protected("nobody could sign in to Cortex anymore")
	}
	return nil
}

func checkPassword(p string) error {
	switch {
	case len(p) < minPassword:
		return invalid("the password needs at least %d characters", minPassword)
	case len(p) > maxPassword:
		return invalid("the password has more than %d characters", maxPassword)
	case strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f }):
		return invalid("the password has control characters")
	}
	return nil
}

func checkFullName(n string) (string, error) {
	n = strings.TrimSpace(n)
	if len(n) > 100 || strings.ContainsFunc(n, func(r rune) bool { return r < 0x20 || r == 0x7f || r == ':' || r == ',' }) {
		return "", invalid("the full name is too long or has a colon, a comma or control characters")
	}
	return n, nil
}

// groupList checks that every group exists and drops repeats.
func (snap *snapshot) groupList(in []string) ([]string, error) {
	out := []string{}
	for _, g := range in {
		if snap.group(g) == nil {
			return nil, invalid("there is no group %q", g)
		}
		if !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	return out, nil
}

func (s *Service) setPassword(ctx context.Context, name, password string) error {
	if o, err := s.d.RunInput(ctx, []string{"chpasswd"}, name+":"+password+"\n"); err != nil {
		return errors.New("the password was refused: " + firstLine(o, errors.New("chpasswd failed")))
	}
	return nil
}

// CreateUser adds an account with everything it asks for, or not at all: a
// step that fails takes the new account away again.
func (s *Service) CreateUser(ctx context.Context, self string, r types.NewAccount) (types.AccountsData, error) {
	return s.change(ctx, self, false, func(ctx context.Context, snap *snapshot) error {
		if !newNameRe.MatchString(r.Name) {
			return invalid("a name has up to 32 lowercase letters, digits, - or _, and starts with a letter")
		}
		if snap.user(r.Name) != nil {
			return invalid("there is already an account named %s", r.Name)
		}
		if snap.group(r.Name) != nil {
			return invalid("there is already a group named %s, and the account needs one of its own by that name", r.Name)
		}
		full, err := checkFullName(r.FullName)
		if err != nil {
			return err
		}
		if !slices.Contains(snap.data.Shells, r.Shell) {
			return invalid("%q is not one of this machine's shells", r.Shell)
		}
		groups, err := snap.groupList(r.Groups)
		if err != nil {
			return err
		}
		if r.Password != "" {
			if err := checkPassword(r.Password); err != nil {
				return err
			}
		}
		var keys []string
		if strings.TrimSpace(r.Keys) != "" {
			if keys, err = checkKeys(r.Keys); err != nil {
				return err
			}
		}
		if r.SSH == "" {
			r.SSH = types.SSHOff
		}
		if _, ok := rank[r.SSH]; !ok {
			return invalid("unknown SSH access %q", r.SSH)
		}
		if r.SSH != types.SSHOff && !canLogin(r.Shell) {
			return invalid("SSH access needs a login shell")
		}
		if len(keys) > 0 && len(snap.sshd.files) == 0 {
			return invalid("this machine does not keep SSH keys in the home folders")
		}
		argv := []string{"useradd", "--create-home", "--user-group", "--shell", r.Shell, "--comment", full}
		if len(groups) > 0 {
			argv = append(argv, "--groups", strings.Join(groups, ","))
		}
		home := false // the home folder was there before, so it is not ours to remove
		if _, err := s.d.Run(ctx, []string{"test", "-e", "/home/" + r.Name}); err == nil {
			home = true
		}
		if err := s.run(ctx, append(argv, r.Name)...); err != nil {
			return err
		}
		err = s.finishUser(ctx, snap, r, keys)
		if err != nil {
			undo := []string{"userdel", "--remove", r.Name}
			if home {
				undo = []string{"userdel", r.Name}
			}
			if uerr := s.run(ctx, undo...); uerr != nil {
				return fmt.Errorf("%w; the half-made account is still there: %v", err, uerr)
			}
			return err
		}
		log.Printf("accounts: %s created", r.Name)
		return nil
	})
}

func (s *Service) finishUser(ctx context.Context, snap *snapshot, r types.NewAccount, keys []string) error {
	if r.Password != "" {
		if err := s.setPassword(ctx, r.Name, r.Password); err != nil {
			return err
		}
	}
	fresh, err := s.read(ctx, "")
	if err != nil {
		return err
	}
	u := fresh.user(r.Name)
	if u == nil {
		return errors.New("useradd made no account")
	}
	if len(keys) > 0 {
		if err := s.d.WriteKeys(ctx, r.Name, u.Home+"/"+fresh.sshd.files[0], strings.Join(keys, "\n")+"\n"); err != nil {
			return err
		}
	}
	// Without a list yet, a new account with a credential could enter: the
	// first list is made here, with everyone else as they are.
	ssh := fresh.data.SSH
	if !ssh.Installed || u.SSH == r.SSH {
		return nil
	}
	if ssh.Foreign != "" && r.SSH == types.SSHOff {
		return invalid("SSH access cannot be kept off for it: %s", ssh.Foreign)
	}
	want := fresh.current()
	want[r.Name] = r.SSH
	// The new account is nobody's access taken away.
	u.SSH = types.SSHOff
	return s.setSSH(ctx, fresh, want, "")
}

// ChangeUser edits an account's name, shell, groups, sudo and whether it is
// disabled.
func (s *Service) ChangeUser(ctx context.Context, self, name string, r types.AccountChange) (types.AccountsData, error) {
	return s.change(ctx, self, false, func(ctx context.Context, snap *snapshot) error {
		u, err := snap.person(name, false)
		if err != nil {
			return err
		}
		var groups []string
		if r.Groups != nil {
			if groups, err = snap.groupList(*r.Groups); err != nil {
				return err
			}
			if u.Self && slices.Contains(u.Groups, LoginGroup) && !slices.Contains(groups, LoginGroup) && u.PrimaryGroup != LoginGroup {
				return protected("you are signed in with this account")
			}
		}
		if r.Disabled != nil && *r.Disabled && u.Self {
			return protected("you are signed in with this account")
		}
		full := u.FullName
		if r.FullName != nil {
			if full, err = checkFullName(*r.FullName); err != nil {
				return err
			}
		}
		if r.Shell != nil && *r.Shell != u.Shell && !slices.Contains(snap.data.Shells, *r.Shell) {
			return invalid("%q is not one of this machine's shells", *r.Shell)
		}
		ours := slices.Contains(snap.noPass, name)
		noPass := ours
		if r.SudoNoPassword != nil {
			if !*r.SudoNoPassword && u.SudoNoPassword && !ours {
				return invalid("another sudoers file lets %s run sudo without a password", name)
			}
			noPass = *r.SudoNoPassword
		}
		admin := u.Admin
		if groups != nil {
			if was, now := slices.Contains(u.Groups, snap.data.AdminGroup), slices.Contains(groups, snap.data.AdminGroup); was != now {
				admin = now
			}
		}
		if !admin {
			if r.SudoNoPassword != nil && *r.SudoNoPassword {
				return invalid("%s is not an administrator", name)
			}
			noPass = false // it would keep the account an administrator
		}
		if err := snap.guard(func(x *types.AccountUser) {
			if x.Name != name {
				return
			}
			if groups != nil {
				x.Groups = append(slices.Clone(groups), x.PrimaryGroup)
			}
			if r.Disabled != nil {
				x.Disabled = *r.Disabled
			}
			if ours != noPass {
				x.SudoNoPassword = noPass
			}
		}); err != nil {
			return err
		}

		if full != u.FullName {
			if err := s.run(ctx, "usermod", "--comment", full, name); err != nil {
				return err
			}
		}
		if r.Shell != nil && *r.Shell != u.Shell {
			if err := s.run(ctx, "usermod", "--shell", *r.Shell, name); err != nil {
				return err
			}
		}
		if ours != noPass {
			if err := s.setNoPassword(ctx, snap.noPass, name, noPass); err != nil {
				return err
			}
		}
		if groups != nil {
			if err := s.run(ctx, "usermod", "--groups", strings.Join(groups, ","), name); err != nil {
				return err
			}
		}
		if r.Disabled != nil && *r.Disabled != u.Disabled {
			day, flag := "", "-e"
			if *r.Disabled {
				day, flag = "1", "-d"
			}
			if err := s.run(ctx, "usermod", "--expiredate", day, name); err != nil {
				return err
			}
			if u.Samba && (flag == "-d" || u.Password == types.PasswordSet) {
				if err := s.run(ctx, "smbpasswd", flag, name); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// noPasswordNames reads the accounts in Cortex's sudoers file.
func noPasswordNames(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if n, _, ok := strings.Cut(l, " ALL=(ALL:ALL) NOPASSWD: ALL"); ok {
			out = append(out, n)
		}
	}
	return out
}

func (s *Service) setNoPassword(ctx context.Context, now []string, name string, on bool) error {
	names := slices.DeleteFunc(slices.Clone(now), func(n string) bool { return n == name })
	if on {
		names = append(names, name)
	}
	if len(names) == 0 {
		return s.d.Remove(s.d.Sudoers)
	}
	slices.Sort(names)
	text := "# Written by Cortex (Users and Groups). Changes made here are overwritten.\n"
	for _, n := range names {
		text += n + " ALL=(ALL:ALL) NOPASSWD: ALL\n"
	}
	// A broken sudoers file would lock Cortex itself out.
	if o, err := s.d.RunInput(ctx, []string{"visudo", "-c", "-f", "-"}, text); err != nil {
		return errors.New("sudo refused the change: " + firstLine(o, err))
	}
	return s.d.WriteFile(s.d.Sudoers, []byte(text), 0o440)
}

// passwordChanged ends the account's Cortex sessions; the route spares the
// caller's own.
func (s *Service) passwordChanged(u *types.AccountUser) {
	log.Printf("accounts: password of %s changed", u.Name)
	if !u.Self {
		s.endSessions(u.Name)
	}
}

// giveSamba makes File Sharing take the password the account has now, and
// remembers which one that was.
func (s *Service) giveSamba(ctx context.Context, snap *snapshot, u *types.AccountUser, password string) error {
	if o, err := s.d.RunInput(ctx, []string{"smbpasswd", "-s", "-a", u.Name}, password+"\n"+password+"\n"); err != nil {
		return errors.New("File Sharing did not take the password: " + firstLine(o, errors.New("smbpasswd failed")))
	}
	flag := "-e" // adding it again leaves a disabled one disabled
	if u.Disabled {
		flag = "-d"
	}
	if err := s.run(ctx, "smbpasswd", flag, u.Name); err != nil {
		return err
	}
	sh, err := s.d.Run(ctx, []string{"cat", s.d.Shadow})
	if err != nil {
		return err
	}
	snap.synced[u.Name] = parseShadow(sh, s.d.Now())[u.Name].stamp
	return s.saveSynced(snap)
}

func (s *Service) dropSamba(ctx context.Context, snap *snapshot, name string) error {
	if err := s.run(ctx, "pdbedit", "-x", "-u", name); err != nil {
		return err
	}
	delete(snap.synced, name)
	return s.saveSynced(snap)
}

func (s *Service) saveSynced(snap *snapshot) error {
	b, err := json.Marshal(snap.synced)
	if err != nil {
		return err
	}
	return s.d.WriteFile(s.d.Synced, b, 0o600)
}

// SetPassword gives an account a new password, and unlocks it. File Sharing,
// when the account is in it, gets the same one.
func (s *Service) SetPassword(ctx context.Context, self, name, password string) (types.AccountsData, error) {
	return s.change(ctx, self, false, func(ctx context.Context, snap *snapshot) error {
		u, err := snap.person(name, true)
		if err != nil {
			return err
		}
		if err := checkPassword(password); err != nil {
			return err
		}
		if err := s.setPassword(ctx, name, password); err != nil {
			return err
		}
		s.passwordChanged(u)
		if u.Samba {
			return s.giveSamba(ctx, snap, u, password)
		}
		return nil
	})
}

// LockPassword refuses an account's password, File Sharing included, until it
// is unlocked; its SSH
// keys keep working.
func (s *Service) LockPassword(ctx context.Context, self, name string, locked bool) (types.AccountsData, error) {
	return s.change(ctx, self, false, func(ctx context.Context, snap *snapshot) error {
		u, err := snap.person(name, true)
		if err != nil {
			return err
		}
		if !locked {
			if u.Password != types.PasswordLocked {
				return invalid("%s has no locked password", name)
			}
			if err := s.run(ctx, "usermod", "--unlock", name); err != nil || !u.Samba || u.Disabled {
				return err
			}
			return s.run(ctx, "smbpasswd", "-e", name)
		}
		if u.Password != types.PasswordSet && u.Password != types.PasswordEmpty {
			return invalid("%s has no password to lock", name)
		}
		if u.Self {
			return protected("you are signed in with this account")
		}
		if err := snap.guard(func(x *types.AccountUser) {
			if x.Name == name {
				x.Password = types.PasswordLocked
			}
		}); err != nil {
			return err
		}
		if err := s.run(ctx, "usermod", "--lock", name); err != nil || !u.Samba {
			return err
		}
		return s.run(ctx, "smbpasswd", "-d", name)
	})
}

// SetSSH changes how an account may enter over SSH.
func (s *Service) SetSSH(ctx context.Context, self, name string, a types.SSHAccess) (types.AccountsData, error) {
	return s.change(ctx, self, false, func(ctx context.Context, snap *snapshot) error {
		u, err := snap.person(name, true)
		if err != nil {
			return err
		}
		if _, ok := rank[a]; !ok {
			return invalid("unknown SSH access %q", a)
		}
		if a != types.SSHOff && !canLogin(u.Shell) {
			return invalid("%s has no login shell, which SSH needs", name)
		}
		want := snap.current()
		want[name] = a
		return s.setSSH(ctx, snap, want, map[types.SSHAccess]string{
			types.SSHOff: name + " has no SSH access", types.SSHKeyOnly: name + " enters over SSH with a key only", types.SSHPassword: name + " enters over SSH with a password or a key",
		}[a])
	})
}

// Confirm keeps the waiting SSH change; Revert undoes it now.
func (s *Service) Confirm(ctx context.Context, self string) (types.AccountsData, error) {
	return s.change(ctx, self, true, func(context.Context, *snapshot) error {
		if s.pending == nil {
			return invalid("nothing is waiting: the change already went back")
		}
		if err := s.dropState(); err != nil {
			return err
		}
		s.pending.stop()
		s.pending = nil
		return nil
	})
}

func (s *Service) Revert(ctx context.Context, self string) (types.AccountsData, error) {
	return s.change(ctx, self, true, func(ctx context.Context, _ *snapshot) error {
		if s.pending == nil {
			return invalid("nothing is waiting: the change already went back")
		}
		s.pending.stop()
		return s.revertSSH(ctx)
	})
}

func (s *Service) keysFile(ctx context.Context, name, file string) (string, error) {
	text, err := s.d.ReadKeys(ctx, name, file)
	if err != nil {
		return "", errors.New("could not read the keys: " + firstLine(text, err))
	}
	return text, nil
}

// AddKeys appends public keys to an account, what ssh-copy-id does.
func (s *Service) AddKeys(ctx context.Context, self, name, text string) (types.AccountsData, error) {
	return s.change(ctx, self, false, func(ctx context.Context, snap *snapshot) error {
		u, err := snap.person(name, true)
		if err != nil {
			return err
		}
		lines, err := checkKeys(text)
		if err != nil {
			return err
		}
		if u.KeysError != "" {
			return invalid("%s", u.KeysError)
		}
		if len(snap.sshd.files) == 0 {
			return invalid("this machine has no SSH server")
		}
		var fresh []string
		for _, l := range lines {
			k, _ := parseKey(l)
			same := func(x types.SSHKey) bool { return x.Fingerprint == k.Fingerprint }
			if !slices.ContainsFunc(u.Keys, same) && !slices.ContainsFunc(parseKeys(strings.Join(fresh, "\n")), same) {
				fresh = append(fresh, l)
			}
		}
		if len(fresh) == 0 {
			return invalid("%s already has that key", name)
		}
		file := u.Home + "/" + snap.sshd.files[0]
		cur, err := s.keysFile(ctx, name, file)
		if err != nil {
			return err
		}
		if cur != "" && !strings.HasSuffix(cur, "\n") {
			cur += "\n"
		}
		return s.d.WriteKeys(ctx, name, file, cur+strings.Join(fresh, "\n")+"\n")
	})
}

// RemoveKey takes one key away, by fingerprint; every other line stays.
func (s *Service) RemoveKey(ctx context.Context, self, name, fingerprint string) (types.AccountsData, error) {
	return s.change(ctx, self, false, func(ctx context.Context, snap *snapshot) error {
		u, err := snap.person(name, true)
		if err != nil {
			return err
		}
		found := false
		for _, f := range snap.sshd.files {
			file := u.Home + "/" + f
			cur, err := s.keysFile(ctx, name, file)
			if err != nil {
				return err
			}
			lines := strings.Split(cur, "\n")
			keep := slices.DeleteFunc(slices.Clone(lines), func(l string) bool {
				k, ok := parseKey(l)
				return ok && k.Fingerprint == fingerprint
			})
			if len(keep) == len(lines) {
				continue
			}
			found = true
			if err := s.d.WriteKeys(ctx, name, file, strings.Join(keep, "\n")); err != nil {
				return err
			}
		}
		if !found {
			return fmt.Errorf("%w: %s has no such key", ErrNotFound, name)
		}
		return nil
	})
}

// AddSamba lets an account open the shared folders, with the password it
// already has or, with r.New, one it gets now for everything. Samba cannot read
// the system's hash, so the password has to be typed once.
func (s *Service) AddSamba(ctx context.Context, self, name string, r types.AccountSamba) (types.AccountsData, error) {
	return s.change(ctx, self, false, func(ctx context.Context, snap *snapshot) error {
		u, err := snap.person(name, false)
		if err != nil {
			return err
		}
		if !snap.data.Samba {
			return invalid("Samba is not installed on this machine")
		}
		if r.New {
			if err := checkPassword(r.Password); err != nil {
				return err
			}
			if err := s.setPassword(ctx, name, r.Password); err != nil {
				return err
			}
			s.passwordChanged(u)
			return s.giveSamba(ctx, snap, u, r.Password)
		}
		if u.Password != types.PasswordSet {
			return invalid("%s has no working password: give it a new one", name)
		}
		// smbpasswd reads lines, so a line break would give Samba another one.
		if r.Password == "" || len(r.Password) > maxPassword || strings.ContainsAny(r.Password, "\r\n\x00") {
			return invalid("that is not the password of %s", name)
		}
		if _, err := s.d.RunInput(ctx, []string{chkpwd, name, "nonull"}, r.Password+"\x00"); err != nil {
			return invalid("that is not the password of %s", name)
		}
		return s.giveSamba(ctx, snap, u, r.Password)
	})
}

// RemoveSamba takes the shared folders away; the account stays as it is.
func (s *Service) RemoveSamba(ctx context.Context, self, name string) (types.AccountsData, error) {
	return s.change(ctx, self, false, func(ctx context.Context, snap *snapshot) error {
		u := snap.user(name)
		if u == nil || !u.Samba {
			return fmt.Errorf("%w: %s is not in File Sharing", ErrNotFound, name)
		}
		return s.dropSamba(ctx, snap, name)
	})
}

// DeleteUser removes an account; its home folder goes only when asked.
func (s *Service) DeleteUser(ctx context.Context, self, name string, removeHome bool) (types.AccountsData, error) {
	return s.change(ctx, self, false, func(ctx context.Context, snap *snapshot) error {
		u, err := snap.person(name, false)
		if err != nil {
			return err
		}
		if u.Self {
			return protected("you are signed in with this account")
		}
		if err := snap.guard(func(x *types.AccountUser) {
			if x.Name == name {
				x.Name = ""
			}
		}); err != nil {
			return err
		}
		if removeHome {
			if !strings.HasPrefix(u.Home, "/home/") || strings.Contains(u.Home, "..") {
				return invalid("its home folder %s is not under /home: remove the account without it", u.Home)
			}
			for _, o := range snap.data.Users {
				if o.Name != name && (o.Home == u.Home || strings.HasPrefix(o.Home, u.Home+"/")) {
					return invalid("%s also uses the folder %s: remove the account without it", o.Name, u.Home)
				}
			}
		}
		if snap.sshd.managed && snap.data.SSH.Foreign == "" && u.SSH != types.SSHOff {
			want := snap.current()
			delete(want, name)
			if err := s.setSSH(ctx, snap, want, ""); err != nil {
				return err
			}
		}
		argv := []string{"userdel", name}
		if removeHome {
			argv = []string{"userdel", "--remove", name}
		}
		if err := s.run(ctx, argv...); err != nil {
			if snap.sshd.managed && snap.data.SSH.Foreign == "" {
				_ = s.setSSH(ctx, snap, snap.current(), "")
			}
			return err
		}
		log.Printf("accounts: %s removed (home folder removed: %v)", name, removeHome)
		// What is left names an account that is gone: a later one by the same
		// name must not inherit it.
		if slices.Contains(snap.noPass, name) {
			if err := s.setNoPassword(ctx, snap.noPass, name, false); err != nil {
				return err
			}
		}
		if u.Samba {
			return s.dropSamba(ctx, snap, name)
		}
		return nil
	})
}

// CreateGroup adds a group, with members.
func (s *Service) CreateGroup(ctx context.Context, self string, r types.NewGroup) (types.AccountsData, error) {
	return s.change(ctx, self, false, func(ctx context.Context, snap *snapshot) error {
		if !newNameRe.MatchString(r.Name) {
			return invalid("a name has up to 32 lowercase letters, digits, - or _, and starts with a letter")
		}
		if snap.group(r.Name) != nil {
			return invalid("there is already a group named %s", r.Name)
		}
		for _, m := range r.Members {
			if _, err := snap.person(m, true); err != nil {
				return err
			}
		}
		if err := s.run(ctx, "groupadd", r.Name); err != nil {
			return err
		}
		return s.setMembers(ctx, r.Name, nil, r.Members)
	})
}

func (s *Service) setMembers(ctx context.Context, group string, now, want []string) error {
	for _, m := range now {
		if !slices.Contains(want, m) {
			if err := s.run(ctx, "gpasswd", "-d", m, group); err != nil {
				return err
			}
		}
	}
	for i, m := range want {
		if !slices.Contains(now, m) && !slices.Contains(want[:i], m) {
			if err := s.run(ctx, "gpasswd", "-a", m, group); err != nil {
				return err
			}
		}
	}
	return nil
}

// SetMembers replaces who is in a group. Packages' accounts in it stay.
func (s *Service) SetMembers(ctx context.Context, self, name string, members []string) (types.AccountsData, error) {
	return s.change(ctx, self, false, func(ctx context.Context, snap *snapshot) error {
		g := snap.group(name)
		if g == nil {
			return fmt.Errorf("%w: %s", ErrNotFound, name)
		}
		want := slices.Clone(members)
		for _, m := range members {
			if slices.Contains(g.Members, m) {
				continue
			}
			if _, err := snap.person(m, true); err != nil {
				return err
			}
		}
		for _, m := range g.Members {
			if u := snap.user(m); u != nil && u.Protected != "" && !slices.Contains(want, m) {
				want = append(want, m)
			} else if u != nil && u.Self && name == LoginGroup && !slices.Contains(want, m) {
				return protected("you are signed in with this account")
			}
		}
		if err := snap.guard(func(x *types.AccountUser) {
			x.Groups = slices.DeleteFunc(x.Groups, func(v string) bool { return v == name && x.PrimaryGroup != name })
			if slices.Contains(want, x.Name) {
				x.Groups = append(x.Groups, name)
			}
		}); err != nil {
			return err
		}
		if name == snap.data.AdminGroup {
			for _, n := range snap.noPass {
				if !slices.Contains(want, n) {
					if err := s.setNoPassword(ctx, snap.noPass, n, false); err != nil {
						return err
					}
					snap.noPass = slices.DeleteFunc(slices.Clone(snap.noPass), func(v string) bool { return v == n })
				}
			}
		}
		return s.setMembers(ctx, name, g.Members, want)
	})
}

// DeleteGroup removes a group nothing depends on.
func (s *Service) DeleteGroup(ctx context.Context, self, name string) (types.AccountsData, error) {
	return s.change(ctx, self, false, func(ctx context.Context, snap *snapshot) error {
		g := snap.group(name)
		if g == nil {
			return fmt.Errorf("%w: %s", ErrNotFound, name)
		}
		if g.Protected != "" {
			return protected("%s cannot be removed, %s", name, g.Protected)
		}
		return s.run(ctx, "groupdel", name)
	})
}
