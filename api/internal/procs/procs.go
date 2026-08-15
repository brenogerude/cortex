// internal/procs/procs.go - process termination for the System Health page.
// Decides WHICH processes may be signalled; lib/proc does the signalling.
package procs

import (
	"errors"
	"fmt"
	"strings"
	"syscall"

	"cortex/api/internal/types"
	"cortex/api/lib/host"
	"cortex/api/lib/proc"
)

var (
	ErrInvalid   = errors.New("invalid request")
	ErrNotFound  = errors.New("process not found")
	ErrProtected = errors.New("process is protected")
)

// Deps are the process primitives, swappable in tests.
type Deps struct {
	Stat   func(pid int) (host.ProcStat, error)
	Signal func(pid int, sig syscall.Signal) error
	Self   int // this server's pid: never signalled
}

// Service signals processes on request, after the safety checks in Kill.
type Service struct{ d Deps }

// New fills unset deps with the real primitives.
func New(d Deps) *Service {
	if d.Stat == nil {
		d.Stat = proc.Stat
	}
	if d.Signal == nil {
		d.Signal = proc.Signal
	}
	return &Service{d: d}
}

var signals = map[types.KillSignal]syscall.Signal{
	types.SignalTerm: syscall.SIGTERM,
	types.SignalKill: syscall.SIGKILL,
}

// protected reports why a process must not be signalled from the UI, or "".
// pid 1 and this server would take the box or the UI down; kernel threads
// ignore signals anyway; sshd is the only way back in on a headless server, and
// systemd's own daemons hold the system together.
func (s *Service) protected(st host.ProcStat) string {
	switch {
	case st.Pid <= 1:
		return "it is the init process"
	case st.Pid == s.d.Self:
		return "it is Cortex itself"
	case st.Pid == 2 || st.Ppid == 2:
		return "it is a kernel thread"
	case st.Name == "sshd" || st.Name == "init" || st.Name == "systemd" || strings.HasPrefix(st.Name, "systemd-"):
		return "stopping " + st.Name + " could lock you out of the server"
	}
	return ""
}

// Kill sends TERM or KILL to pid after checking it exists and is not
// protected.
func (s *Service) Kill(pid int, signal types.KillSignal) (types.KillResult, error) {
	sig, ok := signals[signal]
	if !ok {
		return types.KillResult{}, fmt.Errorf("%w: signal must be TERM or KILL, got %q", ErrInvalid, signal)
	}
	if pid <= 0 {
		return types.KillResult{}, fmt.Errorf("%w: pid must be positive", ErrInvalid)
	}
	st, err := s.d.Stat(pid)
	if errors.Is(err, proc.ErrNoProcess) {
		return types.KillResult{}, fmt.Errorf("%w: pid %d", ErrNotFound, pid)
	}
	if err != nil {
		return types.KillResult{}, err
	}
	if why := s.protected(st); why != "" {
		return types.KillResult{}, fmt.Errorf("%w: %s (pid %d) cannot be stopped here: %s", ErrProtected, st.Name, pid, why)
	}
	if err := s.d.Signal(pid, sig); err != nil {
		if errors.Is(err, proc.ErrNoProcess) {
			return types.KillResult{}, fmt.Errorf("%w: pid %d exited", ErrNotFound, pid)
		}
		return types.KillResult{}, fmt.Errorf("signal %s to %d: %w", signal, pid, err)
	}
	return types.KillResult{Pid: pid, Name: st.Name, Signal: signal}, nil
}
