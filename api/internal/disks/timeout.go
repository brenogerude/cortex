// internal/disks/timeout.go - the kernel command timeout per disk (see
// types.DiskCmdTimeout): read from and written to sysfs, put back on every
// discovery pass so it survives the disk dropping off and coming back, a
// reboot, or a fresh install with the same registry.
package disks

import (
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"cortex/api/internal/types"
	"cortex/api/lib/privfs"
)

const (
	minCmdTimeout = 30
	maxCmdTimeout = 600
)

func timeoutFile(kernel string) string {
	return filepath.Join(sysClassBlock, kernel, "device", "timeout")
}

// cmdTimeoutOf is the kernel's current command timeout for a disk (0 when
// unknown).
func cmdTimeoutOf(kernel string) int {
	if kernel == "" {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(readString(timeoutFile(kernel))))
	return n
}

// timeoutApplier writes chosen timeouts and remembers failures per disk.
type timeoutApplier struct {
	mu   sync.Mutex
	errs map[string]string // disk ID -> last error
}

// sync writes the chosen timeout of every attached disk whose kernel value
// differs. Disks with nothing chosen are left alone.
func (a *timeoutApplier) sync(disks []types.DiskEntry) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.errs == nil {
		a.errs = map[string]string{}
	}
	for _, d := range disks {
		want := d.CmdTimeout.Chosen
		if !d.Present || want == 0 || d.CmdTimeout.Current == want {
			delete(a.errs, d.ID)
			continue
		}
		kernel := strings.TrimPrefix(d.Device, "/dev/")
		if err := privfs.WriteFile(timeoutFile(kernel), []byte(strconv.Itoa(want)), 0o644); err != nil {
			a.errs[d.ID] = err.Error()
			continue
		}
		delete(a.errs, d.ID)
	}
}

// decorate fills the current value and any error into the view.
func (a *timeoutApplier) decorate(disks []types.DiskEntry) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range disks {
		d := &disks[i]
		if d.Present {
			d.CmdTimeout.Current = cmdTimeoutOf(strings.TrimPrefix(d.Device, "/dev/"))
		}
		d.CmdTimeout.Error = a.errs[d.ID]
	}
}
