// internal/auth/sysauth/sysauth.go
package sysauth

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"os/user"
	"regexp"
	"slices"
	"time"
)

// Verifier checks a dashboard login against the host's accounts.
type Verifier interface {
	Verify(ctx context.Context, user, pass string) error
}

// ErrDenied is the only error a caller may show: it never says why.
var ErrDenied = errors.New("invalid username or password")

const (
	defaultGroup  = "cortex"
	defaultChkpwd = "/usr/sbin/unix_chkpwd"
	helperTimeout = 5 * time.Second
	maxPassLen    = 512
)

var validName = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// System checks the password with pam_unix's own helper, so every hash the
// host's libcrypt knows (yescrypt, sha512-crypt, ...) works without cgo.
type System struct {
	Group  string // only members may log in; default "cortex"
	Chkpwd string // default "/usr/sbin/unix_chkpwd"

	// Test seams; each defaults to the real call when nil.
	Run         func(ctx context.Context, stdin []byte, argv ...string) (exit int, err error) // default runHelper
	Lookup      func(name string) (*user.User, error)                                         // default user.Lookup
	LookupGroup func(name string) (*user.Group, error)                                        // default user.LookupGroup
	Groups      func(u *user.User) ([]string, error)                                          // default u.GroupIds
	Euid        func() int                                                                    // default os.Geteuid
}

// Verify returns nil only for a non-root member of s.Group whose password the
// helper confirms and whose account has not expired. The helper runs before
// any account lookup, so a wrong password and an unknown user cost the same.
func (s System) Verify(ctx context.Context, name, pass string) error {
	if !validName.MatchString(name) || len(pass) == 0 || len(pass) > maxPassLen {
		return deny(name, "malformed username or password length")
	}

	exit, err := s.helper(ctx, append([]byte(pass), 0), name, "nonull")
	if err != nil {
		return deny(name, "helper missing: "+err.Error())
	}
	if exit != 0 {
		return deny(name, "password rejected")
	}

	u, err := s.lookup(name)
	if err != nil {
		return deny(name, "user lookup: "+err.Error())
	}
	if u.Uid == "0" {
		return deny(name, "root may not log in")
	}

	group := s.Group
	if group == "" {
		group = defaultGroup
	}
	g, err := s.lookupGroup(group)
	if err != nil {
		return deny(name, "group lookup: "+err.Error())
	}
	gids, err := s.groups(u)
	if err != nil {
		return deny(name, "group list: "+err.Error())
	}
	if u.Gid != g.Gid && !slices.Contains(gids, g.Gid) {
		return deny(name, "not a member of group "+group)
	}

	exit, err = s.helper(ctx, nil, name, "chkexpiry")
	if err != nil {
		return deny(name, "helper missing: "+err.Error())
	}
	if exit != 0 {
		return deny(name, "account expired")
	}
	return nil
}

// deny logs the real reason server-side and returns the opaque error.
func deny(name, reason string) error {
	log.Printf("auth: login refused for %q: %s", name, reason)
	return ErrDenied
}

// helper runs Chkpwd with args under a timeout, through `sudo -n` when not
// root (unix_chkpwd only checks other users' passwords for root).
func (s System) helper(ctx context.Context, stdin []byte, args ...string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, helperTimeout)
	defer cancel()
	chk := s.Chkpwd
	if chk == "" {
		chk = defaultChkpwd
	}
	argv := append([]string{chk}, args...)
	euid := os.Geteuid
	if s.Euid != nil {
		euid = s.Euid
	}
	if euid() != 0 {
		argv = append([]string{"sudo", "-n"}, argv...)
	}
	run := runHelper
	if s.Run != nil {
		run = s.Run
	}
	return run(ctx, stdin, argv...)
}

func (s System) lookup(name string) (*user.User, error) {
	if s.Lookup != nil {
		return s.Lookup(name)
	}
	return user.Lookup(name)
}

func (s System) lookupGroup(name string) (*user.Group, error) {
	if s.LookupGroup != nil {
		return s.LookupGroup(name)
	}
	return user.LookupGroup(name)
}

func (s System) groups(u *user.User) ([]string, error) {
	if s.Groups != nil {
		return s.Groups(u)
	}
	return u.GroupIds()
}

// runHelper execs argv with stdin on a pipe (never a tty). It returns the
// exit code with a nil error when the process ran, and -1 with the error when
// it could not start.
func runHelper(ctx context.Context, stdin []byte, argv ...string) (int, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), nil
	}
	if err != nil {
		return -1, err
	}
	return 0, nil
}
