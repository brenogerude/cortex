// api/lib/smart/smart.go - the ONLY place the smartctl CLI is named. Read-only:
// `smartctl -j -a` per device, no self-test start, no attribute writes.
package smart

import (
	"context"
	"fmt"
	"os/exec"
)

// hints are the -d device types tried in order. USB-SATA bridges often need
// `-d sat` before smartctl can reach the drive behind them; the first hint that
// yields a parseable report wins.
var hints = [][]string{nil, {"-d", "sat"}, {"-d", "scsi"}}

// Read returns the SMART report for one device path (e.g. "/dev/sda").
// smartctl's exit status is a bitmask that is non-zero for many healthy-but-
// noteworthy states, so the JSON body, not the exit code, decides success.
func Read(ctx context.Context, dev string) (Report, error) {
	var lastErr error
	for _, h := range hints {
		args := append([]string{"-n", "smartctl"}, h...)
		args = append(args, "-j", "-a", dev)
		out, err := exec.CommandContext(ctx, "sudo", args...).Output()
		r, perr := Parse(out)
		if perr == nil && r.Model != "" {
			return r, nil
		}
		lastErr = fmt.Errorf("smartctl %s: run=%v parse=%v", dev, err, perr)
	}
	return Report{}, lastErr
}
