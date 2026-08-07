// internal/provider/drives.go
package provider

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"cortex/api/internal/types"
	"cortex/api/lib/smart"
)

// sysBlockRoot lists whole block devices only (partitions live under them). A
// package var so tests can point it at a fixture tree.
var sysBlockRoot = "/sys/block"

// virtualPrefixes are kernel block devices with no physical disk behind them,
// so no SMART data: loop images, RAM disks, flash MTD, device-mapper, md RAID,
// optical drives.
var virtualPrefixes = []string{"loop", "ram", "zram", "mtdblock", "dm-", "md", "sr", "nbd"}

// collectDrives reports one Drive per physical disk: identity and health from
// smartctl, bus and USB link from sysfs. A disk smartctl cannot read is still
// listed (Health UNKNOWN) so a dead or bridged disk never silently disappears.
func collectDrives(ctx context.Context) (any, error) {
	ctx = collectorCtx(ctx)
	names, err := physicalDisks()
	if err != nil {
		return types.DrivesData{Drives: []types.Drive{}}, fmt.Errorf("drives: %w", err)
	}
	drives := make([]types.Drive, 0, len(names))
	var failed []string
	for _, name := range names {
		d := types.Drive{Device: "/dev/" + name, Health: types.HealthUnknown}
		if disk, ok := readDisk(name); ok {
			d.SizeBytes = disk.SizeBytes
			d.Bus = disk.Bus
			d.USBSpeedMbps = disk.LinkMbps
		}
		d.USBGen = linkLabel(d.Bus, d.USBSpeedMbps)
		if r, err := smart.Read(ctx, d.Device); err == nil {
			applySmart(&d, r)
		} else {
			failed = append(failed, name)
		}
		drives = append(drives, d)
	}
	if len(failed) > 0 && len(failed) == len(names) {
		return types.DrivesData{Drives: drives}, fmt.Errorf("drives: smartctl failed for %s", strings.Join(failed, ", "))
	}
	return types.DrivesData{Drives: drives}, nil
}

func applySmart(d *types.Drive, r smart.Report) {
	d.Model = r.Model
	d.Serial = r.Serial
	if r.SizeBytes > 0 {
		d.SizeBytes = r.SizeBytes
	}
	d.TempC = r.TempC
	d.PowerOnHours = r.PowerOnHours
	d.ReallocatedSectors = r.Reallocated
	d.PendingSectors = r.Pending
	switch {
	case r.Healthy == nil:
		d.Health = types.HealthUnknown
	case *r.Healthy:
		d.Health = types.HealthPass
	default:
		d.Health = types.HealthFail
	}
}

// physicalDisks returns the kernel names of whole, non-virtual disks, sorted.
func physicalDisks() ([]string, error) {
	paths, err := filepath.Glob(filepath.Join(sysBlockRoot, "*"))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range paths {
		name := filepath.Base(p)
		if isVirtual(name) {
			continue
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}

func isVirtual(name string) bool {
	for _, pre := range virtualPrefixes {
		if strings.HasPrefix(name, pre) {
			return true
		}
	}
	return false
}

// linkLabel names the negotiated link for display: the USB generation for USB
// disks (from the link speed sysfs reports), else the bus itself.
func linkLabel(bus string, mbps int) string {
	switch bus {
	case "usb":
		switch {
		case mbps >= 20000:
			return "USB 3.2 Gen 2x2 (20 Gbps)"
		case mbps >= 10000:
			return "USB 3.2 Gen 2 (10 Gbps)"
		case mbps >= 5000:
			return "USB 3.2 Gen 1 (5 Gbps)"
		case mbps >= 480:
			return "USB 2.0 (480 Mbps)"
		case mbps > 0:
			return fmt.Sprintf("USB (%d Mbps)", mbps)
		}
		return "USB"
	case "nvme":
		return "NVMe"
	case "sata":
		return "SATA"
	case "":
		return ""
	}
	return strings.ToUpper(bus)
}

// IsVirtualDisk reports whether a kernel block device name has no physical
// disk behind it (loop, ram, mtd, device-mapper, md, optical).
func IsVirtualDisk(name string) bool { return isVirtual(name) }
