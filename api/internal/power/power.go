// internal/power/power.go - restarting or shutting down the machine an
// instance runs on: a core feature, every instance (master or node) can do
// it to its own host. The action is checked first (systemctl --dry-run, so
// a missing privilege fails the request) and run after the caller has its
// answer, since it stops this process too.
package power

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"time"

	"cortex/api/lib/sudo"
)

// Action is what happens to the machine.
type Action string

const (
	Reboot   Action = "reboot"
	Poweroff Action = "poweroff"
)

// ErrInvalid: an unknown action, or a host that cannot be switched.
var ErrInvalid = errors.New("invalid power action")

// Parse is the action named s.
func Parse(s string) (Action, error) {
	switch a := Action(strings.TrimSpace(s)); a {
	case Reboot, Poweroff:
		return a, nil
	}
	return "", fmt.Errorf("%w: %q (reboot or poweroff)", ErrInvalid, s)
}

// Switch runs power actions on this machine. Zero fields take the real
// host primitives.
type Switch struct {
	Run func(ctx context.Context, argv []string) (string, error) // as root
	// Simulated: a fake host (SYSTEM_MOCK); never touch the real machine.
	Simulated bool
	// Delay is how long the action waits once prepared, so the reply that
	// asked for it reaches the browser first. 0: one second.
	Delay time.Duration
}

// Prepare checks that a can run here and returns the func that runs it.
func (s *Switch) Prepare(ctx context.Context, a Action) (func(), error) {
	if _, err := Parse(string(a)); err != nil {
		return nil, err
	}
	if s.Simulated {
		return nil, fmt.Errorf("%w: a simulated host has no machine to %s", ErrInvalid, a)
	}
	run := s.Run
	if run == nil {
		run = runRoot
	}
	if out, err := run(ctx, []string{"systemctl", "--dry-run", string(a)}); err != nil {
		return nil, fmt.Errorf("cannot %s this machine: %s", a, firstLine(out, err))
	}
	delay := s.Delay
	if delay == 0 {
		delay = time.Second
	}
	return func() {
		time.Sleep(delay)
		log.Printf("power: %s", a)
		if out, err := run(context.Background(), []string{"systemctl", string(a)}); err != nil {
			log.Printf("power: %s: %s", a, firstLine(out, err))
		}
	}, nil
}

// runRoot runs argv as root: directly when this process is root (a joined
// node's core), through sudo -n otherwise (the master's core).
func runRoot(ctx context.Context, argv []string) (string, error) {
	if os.Geteuid() != 0 {
		argv = append([]string{"sudo", "-n"}, argv...)
	}
	out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput()
	text := sudo.Clean(out)
	if err != nil {
		return text, fmt.Errorf("%s: %w", strings.Join(argv, " "), err)
	}
	return text, nil
}

func firstLine(out string, err error) string {
	if l, _, _ := strings.Cut(strings.TrimSpace(out), "\n"); l != "" {
		return l
	}
	return err.Error()
}
