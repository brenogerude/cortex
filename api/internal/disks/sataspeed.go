// internal/disks/sataspeed.go - the SATA link speed cap on Seagate drives,
// set with openSeaChest_Configure --phySpeed (0 full negotiation, 1 up to
// 1.5 Gb/s, 2 up to 3.0 Gb/s). Some drive and USB bridge pairs corrupt data
// on the 6 Gb/s link (SMART 199 climbs, writes fail, the disk drops off the
// bus); at 3 Gb/s the link is reliable and still well above what a disk or
// USB 3 delivers. The drive keeps the cap itself, so it follows the drive to
// any bay or machine; it applies when the drive next negotiates its link.
package disks

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/sudo"
)

// SATA cap limits and their --phySpeed values.
var phySpeedOf = map[string]string{"none": "0", "3.0": "2", "1.5": "1"}

const seaChestTimeout = 90 * time.Second

// Package vars so tests can fake the tool.
var (
	haveSeaChest = func() bool { _, err := exec.LookPath("openSeaChest_Configure"); return err == nil }
	runSeaChest  = func(ctx context.Context, args ...string) (string, int, error) {
		ctx, cancel := context.WithTimeout(ctx, seaChestTimeout)
		defer cancel()
		out, err := exec.CommandContext(ctx, "sudo", append([]string{"-n", "openSeaChest_Configure"}, args...)...).CombinedOutput()
		code := 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		}
		return sudo.Clean(out), code, err
	}
)

// seagateSATA reports whether a disk is a Seagate drive on a SATA link (the
// only drives openSeaChest can cap).
// The model is read from SMART too: USB bridges often split it, putting
// "ST5000DM" in the vendor field so lsblk shows only "003-2FH18L".
func seagateSATA(l Live) bool {
	seagate := false
	for _, m := range []string{l.SmartModel, l.Model} {
		m = strings.ToUpper(strings.TrimSpace(m))
		if strings.HasPrefix(m, "ST") || strings.HasPrefix(m, "SEAGATE") {
			seagate = true
		}
	}
	return seagate && strings.HasPrefix(l.Link.Interface, "SATA")
}

// sgOf finds the SCSI generic node (/dev/sgN) of a disk, which openSeaChest
// addresses on Linux.
func sgOf(kernel string) (string, error) {
	ents, err := os.ReadDir(filepath.Join(sysClassBlock, kernel, "device", "scsi_generic"))
	if err != nil || len(ents) == 0 {
		return "", fmt.Errorf("no /dev/sg node for %s (is the sg driver loaded?)", kernel)
	}
	return "/dev/" + ents[0].Name(), nil
}

func sataCapOf(rec *record, l Live) types.DiskSataCap {
	return types.DiskSataCap{Supported: seagateSATA(l), Tool: haveSeaChest(), Limit: rec.SataCap,
		SetAt: rec.SataCapAt, Error: rec.SataCapErr, Output: rec.SataCapOut}
}

// lastLines keeps the tail of a command's output for the page.
func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// SetSataCap caps (or uncaps) a drive's SATA link speed. The disk must be
// attached, a Seagate SATA drive, and not in use (a link renegotiation under
// a mounted filesystem is a write error). openSeaChest is tried as is, then
// with --forceATA, which some USB bridges need for the ATA command to pass.
func (s *Service) SetSataCap(ctx context.Context, id string, r types.SataCapRequest) (types.DisksData, error) {
	// Judge "in use" on a fresh read, not the last tick's: the disk may have
	// been unmounted a moment ago.
	if _, err := s.Collect(ctx); err != nil {
		log.Printf("disks: sata cap: refresh before check: %v", err)
	}
	val, ok := phySpeedOf[r.Limit]
	if !ok {
		return s.decorate(s.reg.View()), invalid("limit must be none, 3.0 or 1.5")
	}
	l, alias, err := s.reg.liveAndAlias(id)
	if err != nil {
		return s.decorate(s.reg.View()), err
	}
	switch {
	case !seagateSATA(l):
		return s.decorate(s.reg.View()), invalid("%s is not a Seagate SATA drive; only those take a link speed cap", alias)
	case !haveSeaChest():
		return s.decorate(s.reg.View()), invalid("openSeaChest is not installed: install it on the Dependencies page")
	case r.Confirm != alias:
		return s.decorate(s.reg.View()), invalid("type the disk's name (%s) to confirm", alias)
	case inUse([]Live{l})[l.Kernel]:
		return s.decorate(s.reg.View()), invalid("%s is in use: unmount its pool first, a link change under a mounted filesystem fails writes", alias)
	}
	sg, err := sgOf(l.Kernel)
	if err != nil {
		return s.decorate(s.reg.View()), err
	}
	out, code, runErr := runSeaChest(ctx, "-d", sg, "--phySpeed", val)
	if runErr != nil && (code == 3 || code == 4) {
		out2, _, err2 := runSeaChest(ctx, "-d", sg, "--forceATA", "--phySpeed", val)
		out, runErr = out+"\n-- retried with --forceATA\n"+out2, err2
	}
	msg := ""
	if runErr != nil {
		msg = fmt.Sprintf("openSeaChest could not change the link speed (exit %d): the bridge may not pass the command through", code)
	}
	log.Printf("disks: sata cap %s on %s (%s): exit %d %v", r.Limit, alias, sg, code, runErr)
	if err := s.reg.recordSataCap(id, r.Limit, s.now().UTC().Format(time.RFC3339), msg, lastLines(out, 12)); err != nil {
		return s.decorate(s.reg.View()), err
	}
	v, err := s.commit(s.reg.View(), nil)
	if msg != "" {
		return v, InvalidError{Msg: msg}
	}
	return v, err
}
