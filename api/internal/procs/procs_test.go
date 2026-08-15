package procs

import (
	"errors"
	"syscall"
	"testing"

	"cortex/api/internal/types"
	"cortex/api/lib/host"
	"cortex/api/lib/proc"
)

func TestKill(t *testing.T) {
	table := map[int]host.ProcStat{
		1:   {Pid: 1, Ppid: 0, Name: "systemd"},
		15:  {Pid: 15, Ppid: 2, Name: "kworker/0:2"},
		300: {Pid: 300, Ppid: 1, Name: "sshd"},
		310: {Pid: 310, Ppid: 1, Name: "systemd-journald"},
		400: {Pid: 400, Ppid: 1, Name: "smbd"},
		500: {Pid: 500, Ppid: 1, Name: "cortex"},
		600: {Pid: 600, Ppid: 1, Name: "racy"},
	}
	cases := []struct {
		given, when string
		pid         int
		signal      types.KillSignal
		wantErr     error
		wantSig     syscall.Signal
	}{
		{"a normal process", "TERM is sent", 400, types.SignalTerm, nil, syscall.SIGTERM},
		{"a normal process", "KILL is sent", 400, types.SignalKill, nil, syscall.SIGKILL},
		{"a normal process", "an unknown signal is sent", 400, "HUP", ErrInvalid, 0},
		{"no pid", "pid 0 is sent", 0, types.SignalTerm, ErrInvalid, 0},
		{"a missing process", "TERM is sent", 999, types.SignalTerm, ErrNotFound, 0},
		{"init", "TERM is sent", 1, types.SignalTerm, ErrProtected, 0},
		{"a kernel thread", "KILL is sent", 15, types.SignalKill, ErrProtected, 0},
		{"sshd", "TERM is sent", 300, types.SignalTerm, ErrProtected, 0},
		{"a systemd daemon", "TERM is sent", 310, types.SignalTerm, ErrProtected, 0},
		{"Cortex itself", "TERM is sent", 500, types.SignalTerm, ErrProtected, 0},
		{"a process that exits before the signal", "TERM is sent", 600, types.SignalTerm, ErrNotFound, 0},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN signalled or refused", func(t *testing.T) {
			var sent syscall.Signal
			s := New(Deps{
				Self: 500,
				Stat: func(pid int) (host.ProcStat, error) {
					st, ok := table[pid]
					if !ok {
						return host.ProcStat{}, proc.ErrNoProcess
					}
					return st, nil
				},
				Signal: func(pid int, sig syscall.Signal) error {
					if pid == 600 {
						return proc.ErrNoProcess
					}
					sent = sig
					return nil
				},
			})
			res, err := s.Kill(tc.pid, tc.signal)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if sent != tc.wantSig {
				t.Fatalf("sent %v, want %v", sent, tc.wantSig)
			}
			if tc.wantErr == nil && (res.Pid != tc.pid || res.Signal != tc.signal || res.Name != table[tc.pid].Name) {
				t.Fatalf("result %+v", res)
			}
		})
	}
}
