// internal/pools/devices.go - member management of a mounted pool: per-disk
// state, remove, replace (with cancel), grow to the disk size and resetting
// the error counters.
//
// Remove and replace move all of a member's data and take hours. replace runs
// in the kernel's background on its own; `device remove` blocks until done, so
// it runs as a transient systemd unit named after the pool and devid. Its
// state (running, failed with output) is read back from systemd.
package pools

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"cortex/api/internal/types"
	"cortex/api/lib/btrfs"
)

const removeUnitPrefix = "cortex-devrm-"

func removeUnit(uuid string, devid int) string {
	return fmt.Sprintf("%s%s-%d", removeUnitPrefix, uuid, devid)
}

// removeUnits reads the remove units of one pool: running devids, and the
// failed ones with the last lines of their output.
func (s *Service) removeUnits(ctx context.Context, uuid string) (running map[int]bool, failed map[int]string) {
	running, failed = map[int]bool{}, map[int]string{}
	prefix := removeUnitPrefix + uuid + "-"
	text, err := s.d.Run(ctx, []string{"systemctl", "list-units", "--all", "--plain", "--no-legend", prefix + "*"})
	if err != nil {
		return running, failed
	}
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || !strings.HasPrefix(f[0], prefix) {
			continue
		}
		id, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(f[0], prefix), ".service"))
		if err != nil {
			continue
		}
		switch f[2] {
		case "active", "activating":
			running[id] = true
		case "failed":
			out, _ := s.d.Run(ctx, []string{"journalctl", "-u", f[0], "-n", "3", "-o", "cat", "--no-pager"})
			failed[id] = strings.TrimSpace(out)
			if failed[id] == "" {
				failed[id] = "the remove failed; see the journal of " + f[0]
			}
		}
	}
	return running, failed
}

// Devices reads every member of a mounted pool with its sizes, error
// counters and any remove or replace in progress.
func (s *Service) Devices(ctx context.Context, uuid string) (types.PoolDevices, error) {
	out := types.PoolDevices{Devices: []types.PoolDevice{}}
	fs, err := s.mountedPool(ctx, uuid)
	if err != nil {
		return out, err
	}
	out.Mount, out.Profile = fs.Mount, string(profileOf(fs))
	show, err := s.d.Run(ctx, btrfs.ShowRawArgv(fs.Mount))
	if err != nil {
		return out, fmt.Errorf("read members of %s: %w", Name(fs), err)
	}
	stats := map[string]types.DeviceErrors{}
	if text, err := s.d.Run(ctx, btrfs.DeviceStatsArgv(fs.Mount)); err == nil || text != "" {
		stats = btrfs.ParseDeviceStats(text)
	}
	if text, err := s.d.Run(ctx, btrfs.ReplaceStatusArgv(fs.Mount)); err == nil {
		out.Replace.Running, out.Replace.Percent, out.Replace.Detail = btrfs.ParseReplaceStatus(text)
	}
	running, failed := s.removeUnits(ctx, uuid)
	for _, e := range btrfs.ParseShowRaw(show) {
		d := types.PoolDevice{DevID: e.DevID, Path: e.Path, SizeBytes: e.SizeBytes, UsedBytes: e.UsedBytes, Missing: e.Missing,
			Removing: running[e.DevID], RemoveError: failed[e.DevID]}
		if e.Missing {
			d.Errors = stats["devid:"+strconv.Itoa(e.DevID)]
		} else {
			d.Errors = stats[e.Path]
			if text, err := s.d.Run(ctx, []string{"blockdev", "--getsize64", e.Path}); err == nil {
				d.DiskBytes, _ = strconv.ParseInt(strings.TrimSpace(text), 10, 64)
			}
		}
		out.Devices = append(out.Devices, d)
	}
	return out, nil
}

// member resolves devid on a mounted pool and refuses while the pool is
// already moving data (balance, replace or another remove).
func (s *Service) member(ctx context.Context, uuid string, devid int) (types.Filesystem, types.PoolDevices, types.PoolDevice, error) {
	var none types.PoolDevice
	fs, err := s.mountedPool(ctx, uuid)
	if err != nil {
		return fs, types.PoolDevices{}, none, err
	}
	devs, err := s.Devices(ctx, uuid)
	if err != nil {
		return fs, devs, none, err
	}
	switch {
	case fs.BalanceRunning:
		return fs, devs, none, fmt.Errorf("%w: a balance is running on %s; wait for it or cancel it first", ErrConflict, Name(fs))
	case devs.Replace.Running:
		return fs, devs, none, fmt.Errorf("%w: a disk replace is running on %s (%.1f%% done)", ErrConflict, Name(fs), devs.Replace.Percent)
	}
	for _, d := range devs.Devices {
		if d.Removing {
			return fs, devs, none, fmt.Errorf("%w: a disk is being removed from %s; wait for it to finish", ErrConflict, Name(fs))
		}
	}
	for _, d := range devs.Devices {
		if d.DevID == devid && devid > 0 {
			return fs, devs, d, nil
		}
	}
	return fs, devs, none, fmt.Errorf("%w: %s has no member with devid %d", ErrNotFound, Name(fs), devid)
}

func devName(d types.PoolDevice) string {
	if d.Missing {
		return fmt.Sprintf("missing disk (devid %d)", d.DevID)
	}
	return fmt.Sprintf("%s (devid %d)", d.Path, d.DevID)
}

// RemoveDevice moves a member's data onto the others and drops it from the
// pool, detached. It keeps the pool at its profile's minimum size and needs
// room for the member's data on the remaining disks.
func (s *Service) RemoveDevice(ctx context.Context, uuid string, r types.PoolDeviceRequest) (types.PoolResult, error) {
	res := types.PoolResult{DryRun: r.DryRun, Steps: []types.PoolStep{}, Warnings: []string{}}
	fs, devs, d, err := s.member(ctx, uuid, r.DevID)
	if err != nil {
		return res, err
	}
	res.Confirm = Name(fs)
	prof := profileOf(fs)
	left := len(devs.Devices) - 1
	if min := prof.MinDevices(); left < min {
		return res, fmt.Errorf("%w: %s needs at least %d disks; it would keep %d. Replace the disk instead, or convert the pool first", ErrInvalid, strings.ToUpper(string(prof)), min, left)
	}
	var room int64
	for _, o := range devs.Devices {
		if o.DevID != d.DevID && !o.Missing {
			room += o.SizeBytes - o.UsedBytes
		}
	}
	if room < d.UsedBytes {
		return res, fmt.Errorf("%w: the other disks have %d bytes unallocated, %s holds %d; free space or add a disk first", ErrConflict, room, devName(d), d.UsedBytes)
	}
	unit := removeUnit(fs.UUID, d.DevID)
	res.Warnings = append(res.Warnings,
		fmt.Sprintf("All data on %s moves to the other %d disks. Expect hours of heavy I/O; the pool stays usable.", devName(d), left),
		"The pool keeps its redundancy level, but has less capacity once the disk is out.")
	if d.Missing {
		res.Warnings = append(res.Warnings, "The disk is missing, so its data is rebuilt from the other disks' copies and parity. A second failure during the rebuild can lose data.")
	}
	res.Steps = append(res.Steps,
		types.PoolStep{Argv: []string{"systemctl", "reset-failed", unit + ".service"}, Note: "clear a previous failed remove", Optional: true},
		types.PoolStep{Argv: append([]string{"systemd-run", "--unit=" + unit, "--description=Remove a disk from " + Name(fs)}, btrfs.DeviceRemoveArgv(d.DevID, fs.Mount, d.Missing)...),
			Note: "move the data off " + devName(d) + " in the background, then drop it"},
	)
	if r.DryRun {
		return res, nil
	}
	if r.Confirm != res.Confirm {
		return res, fmt.Errorf("%w: type the pool name %q to confirm", ErrInvalid, res.Confirm)
	}
	return s.execute(ctx, "remove "+devName(d)+" from "+Name(fs), res, nil)
}

// ReplaceDevice copies a member (present, failing or missing) onto a new disk
// in the background; the new disk must be at least as big.
func (s *Service) ReplaceDevice(ctx context.Context, uuid string, r types.PoolDeviceRequest) (types.PoolResult, error) {
	res := types.PoolResult{DryRun: r.DryRun, Steps: []types.PoolStep{}, Warnings: []string{}}
	fs, _, d, err := s.member(ctx, uuid, r.DevID)
	if err != nil {
		return res, err
	}
	res.Confirm = Name(fs)
	cs, nodes, err := s.picked(ctx, []string{r.DiskID}, r.EraseExistingData)
	if err != nil {
		return res, err
	}
	c := cs[0]
	if c.SizeBytes > 0 && c.SizeBytes < d.SizeBytes {
		return res, fmt.Errorf("%w: %s (%d bytes) is smaller than the member it replaces (%d bytes)", ErrInvalid, c.Alias, c.SizeBytes, d.SizeBytes)
	}
	steps, warns := wipeSteps(cs, nodes)
	res.Warnings = append(warns, fmt.Sprintf("%s is copied onto %s (%s). Expect hours of heavy I/O; the pool stays usable.", devName(d), c.Alias, c.Device))
	if !d.Missing {
		res.Warnings = append(res.Warnings, "The old disk is read only where no other good copy exists, sparing it if it is failing. It leaves the pool when the copy finishes.")
	}
	if c.SizeBytes > d.SizeBytes {
		res.Warnings = append(res.Warnings, "The new disk is bigger: once the replace finishes, use Grow to full size to make the extra space usable.")
	}
	res.Steps = append(steps, types.PoolStep{Argv: btrfs.ReplaceStartArgv(d.DevID, c.Device, fs.Mount, d.Missing), Note: fmt.Sprintf("copy %s onto %s in the background", devName(d), c.Alias)})
	if r.DryRun {
		return res, nil
	}
	if r.Confirm != res.Confirm {
		return res, fmt.Errorf("%w: type the pool name %q to confirm", ErrInvalid, res.Confirm)
	}
	return s.execute(ctx, "replace "+devName(d)+" on "+Name(fs), res, nil)
}

// CancelReplace stops a running replace; the old disk stays a member and the
// new one is left unused.
func (s *Service) CancelReplace(ctx context.Context, uuid string) (types.PoolResult, error) {
	fs, err := s.mountedPool(ctx, uuid)
	if err != nil {
		return types.PoolResult{Steps: []types.PoolStep{}}, err
	}
	return s.runOne(ctx, "cancel replace on "+Name(fs), types.PoolStep{Argv: btrfs.ReplaceCancelArgv(fs.Mount), Note: "cancel the replace"})
}

// GrowDevice makes a member use its whole disk (after moving to a bigger one).
func (s *Service) GrowDevice(ctx context.Context, uuid string, r types.PoolDeviceRequest) (types.PoolResult, error) {
	none := types.PoolResult{Steps: []types.PoolStep{}}
	fs, _, d, err := s.member(ctx, uuid, r.DevID)
	if err != nil {
		return none, err
	}
	if d.Missing {
		return none, fmt.Errorf("%w: %s is missing", ErrConflict, devName(d))
	}
	if d.DiskBytes > 0 && d.DiskBytes <= d.SizeBytes {
		return none, fmt.Errorf("%w: %s already uses its whole disk", ErrConflict, devName(d))
	}
	return s.runOne(ctx, "grow "+devName(d)+" on "+Name(fs), types.PoolStep{Argv: btrfs.ResizeMaxArgv(d.DevID, fs.Mount), Note: "grow " + devName(d) + " to its whole disk"})
}

// ResetDeviceErrors zeroes a member's error counters, after the cause (a
// cable, a scrub that repaired everything) is dealt with.
func (s *Service) ResetDeviceErrors(ctx context.Context, uuid string, r types.PoolDeviceRequest) (types.PoolResult, error) {
	none := types.PoolResult{Steps: []types.PoolStep{}}
	fs, err := s.mountedPool(ctx, uuid)
	if err != nil {
		return none, err
	}
	devs, err := s.Devices(ctx, uuid)
	if err != nil {
		return none, err
	}
	for _, d := range devs.Devices {
		if d.DevID == r.DevID && d.DevID > 0 {
			if d.Missing {
				return none, fmt.Errorf("%w: %s is missing", ErrConflict, devName(d))
			}
			return s.runOne(ctx, "reset errors of "+devName(d)+" on "+Name(fs), types.PoolStep{Argv: btrfs.ResetStatsArgv(d.Path), Note: "zero the error counters of " + devName(d)})
		}
	}
	return none, fmt.Errorf("%w: %s has no member with devid %d", ErrNotFound, Name(fs), r.DevID)
}
