// api/lib/proc/proc.go - the ONLY place a process is signalled. Reads one
// process's /proc/<pid>/stat and sends it a signal; nothing else.
package proc

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"syscall"

	"cortex/api/lib/host"
)

// ErrNoProcess means the pid does not exist (or exited meanwhile).
var ErrNoProcess = errors.New("no such process")

// Stat reads /proc/<pid>/stat for one process.
func Stat(pid int) (host.ProcStat, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if errors.Is(err, os.ErrNotExist) {
		return host.ProcStat{}, ErrNoProcess
	}
	if err != nil {
		return host.ProcStat{}, fmt.Errorf("read stat %d: %w", pid, err)
	}
	_, procs := host.ParseProcStats(string(b))
	if len(procs) != 1 {
		return host.ProcStat{}, fmt.Errorf("parse stat %d: unexpected format", pid)
	}
	return procs[0], nil
}

// Signal sends sig to pid. A process that is already gone reports
// ErrNoProcess.
func Signal(pid int, sig syscall.Signal) error {
	err := syscall.Kill(pid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return ErrNoProcess
	}
	return err
}
