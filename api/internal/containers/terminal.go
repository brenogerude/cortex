// internal/containers/terminal.go - a shell in a container, joined to
// whoever asked. It ends with its page: nothing is left running.
package containers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"cortex/api/lib/docker"
)

const (
	// idleAfter closes a terminal nobody types in.
	idleAfter = 15 * time.Minute
	// openTimeout bounds the wait for the shell's first sign of life.
	openTimeout = 20 * time.Second
	// endTimeout bounds ending the shell after the page is gone.
	endTimeout = 15 * time.Second
)

// Shell is what to open and how large.
type Shell struct {
	Program    string // "": bash where there is one, else sh
	User       string // "": the container's own
	Cols, Rows int
}

// Console is the far side of a terminal. Read gives what was typed, or a
// new size (cols > 0).
type Console interface {
	Read() (typed []byte, cols, rows int, err error)
	Write([]byte) error
}

// shellRe and userRe are what a program and a user may look like: a bare
// name or a path; a name or number, with a group.
var (
	shellRe = regexp.MustCompile(`^/?[A-Za-z0-9._/-]{1,64}$`)
	userRe  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}(:[A-Za-z0-9._-]{1,64})?$`)
)

// opener says its process id between two control bytes, then becomes the
// shell asked for. The id is how the shell is ended later.
const opener = `if [ -n "$1" ]; then command -v "$1" >/dev/null 2>&1 || { echo "no $1 in this container"; exit 127; }; s=$1
elif command -v bash >/dev/null 2>&1; then s=bash; else s=sh; fi
printf '\001%d\002' "$$"; exec "$s"`

var openedRe = regexp.MustCompile("\x01([0-9]+)\x02")

// closer ends that shell as a closed terminal would (its programs with it),
// and for good when it does not listen.
const closer = `kill -HUP "$1" 2>/dev/null || exit 0
for i in 1 2 3; do kill -0 "$1" 2>/dev/null || exit 0; sleep 1; done
kill -KILL "$1"`

// Terminal opens a shell in container id for con and returns, as an error,
// why it ended.
func (s *Service) Terminal(ctx context.Context, id string, sh Shell, from string, con Console) error {
	if sh.Program != "" && !shellRe.MatchString(sh.Program) || sh.User != "" && !userRe.MatchString(sh.User) {
		return errors.New("This shell or user name is not valid.")
	}
	c, _, err := s.find(ctx, id)
	if err != nil {
		return err
	}
	if c.State != "running" {
		return fmt.Errorf("%s does not run: start it first.", c.Name)
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	t, pid, first, err := s.openShell(ctx, id, sh)
	s.note("terminal", c.Name, c.Stack, from, err)
	if err != nil {
		return err
	}
	defer s.note("terminal closed", c.Name, c.Stack, from, nil)
	defer s.endShell(context.WithoutCancel(ctx), t, id, sh.User, pid)

	idle := time.AfterFunc(idleAfter, func() { cancel(fmt.Errorf("Closed after %d minutes without typing.", int(idleAfter.Minutes()))) })
	defer idle.Stop()
	go func() {
		for {
			typed, cols, rows, err := con.Read()
			if err != nil {
				cancel(errors.New("The page was closed."))
				return
			}
			if cols > 0 && rows > 0 {
				_ = t.Resize(ctx, cols, rows)
				continue
			}
			idle.Reset(idleAfter)
			if _, err := t.Write(typed); err != nil {
				return // the read below ends too
			}
		}
	}()
	// The read below waits for output: only closing the connection ends it.
	stop := context.AfterFunc(ctx, func() { t.Close() })
	defer stop()
	if len(first) > 0 {
		if err := con.Write(first); err != nil {
			return err
		}
	}
	buf := make([]byte, 32<<10)
	for {
		n, err := t.Read(buf)
		if n > 0 {
			if err := con.Write(bytes.Clone(buf[:n])); err != nil {
				return err
			}
		}
		if err != nil {
			if cause := context.Cause(ctx); cause != nil {
				return cause
			}
			return errors.New("The shell ended.")
		}
	}
}

// openShell starts the shell and waits until it runs: its process id, and
// what it printed after it.
func (s *Service) openShell(ctx context.Context, id string, sh Shell) (*docker.Terminal, string, []byte, error) {
	t, err := s.d.Client.Open(ctx, id, sh.User, []string{"sh", "-c", opener, "sh", sh.Program}, sh.Cols, sh.Rows)
	if err != nil {
		return nil, "", nil, noShell(err.Error())
	}
	late := time.AfterFunc(openTimeout, func() { t.Close() })
	defer late.Stop()
	var out []byte
	buf := make([]byte, 4<<10)
	for {
		n, err := t.Read(buf)
		out = append(out, buf[:n]...)
		if m := openedRe.FindSubmatchIndex(out); m != nil {
			return t, string(out[m[2]:m[3]]), out[m[1]:], nil
		}
		if err == nil && len(out) < 64<<10 {
			continue
		}
		t.Close()
		return nil, "", nil, noShell(strings.TrimSpace(string(out)))
	}
}

// noShell words why a shell did not start.
func noShell(said string) error {
	switch {
	case strings.Contains(said, `"sh"`) && (strings.Contains(said, "not found") || strings.Contains(said, "no such file")):
		return errors.New("This container has no shell. Many small images hold only their own program.")
	case said == "":
		return errors.New("The shell did not start.")
	}
	return errors.New(said)
}

// endShell makes sure the shell is gone.
func (s *Service) endShell(ctx context.Context, t *docker.Terminal, id, user, pid string) {
	defer t.Close()
	ctx, cancel := context.WithTimeout(ctx, endTimeout)
	defer cancel()
	if on, err := t.Running(ctx); err != nil || !on {
		return
	}
	_ = s.d.Client.Run(ctx, id, user, []string{"sh", "-c", closer, "sh", pid})
}
