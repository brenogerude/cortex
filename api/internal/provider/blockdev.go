// internal/provider/blockdev.go - resolve a filesystem's backing block devices
// to bus/topology facts using sysfs only. Read-only, no external tool, no
// privilege: everything comes from /sys, so it is safe to prove against live
// disks. Unknown or absent attributes degrade to zero/empty rather than
// fabricating a value.
package provider

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"cortex/api/internal/types"
)

// sysBlock is the sysfs block root. A package var so tests can point it at a
// fixture tree instead of the host's /sys.
var sysBlock = "/sys/class/block"

// disksFor maps each filesystem device path (e.g. "/dev/sda1") to a Disk. A
// device that sysfs cannot resolve is skipped, not faked.
func disksFor(devicePaths []string) []types.Disk {
	out := make([]types.Disk, 0, len(devicePaths))
	for _, dp := range devicePaths {
		name := strings.TrimPrefix(strings.TrimSpace(dp), "/dev/")
		if name == "" {
			continue
		}
		if d, ok := readDisk(name); ok {
			out = append(out, d)
		}
	}
	return out
}

// readDisk builds one Disk for a kernel device name (partition or whole disk).
// Whole-disk facts (bus, rotational, size) come from the parent block device;
// USB link speed/version are walked out of the parent's sysfs ancestry.
func readDisk(name string) (types.Disk, bool) {
	link, err := filepath.EvalSymlinks(filepath.Join(sysBlock, name))
	if err != nil {
		return types.Disk{}, false
	}
	parent := name
	plink := link
	if isPartition(name) {
		parent = filepath.Base(filepath.Dir(link))
		if pl, e := filepath.EvalSymlinks(filepath.Join(sysBlock, parent)); e == nil {
			plink = pl
		}
	}
	d := types.Disk{
		Device:     name,
		Parent:     parent,
		Bus:        busFromPath(plink),
		Rotational: readBool(filepath.Join(sysBlock, parent, "queue", "rotational")),
		SizeBytes:  readSectors(filepath.Join(sysBlock, parent, "size")),
	}
	if d.Bus == "usb" {
		d.LinkMbps, d.USBVersion = usbLink(plink)
	}
	return d, true
}

// isPartition reports whether the kernel device name is a partition (it exposes
// a `partition` attribute) rather than a whole disk.
func isPartition(name string) bool {
	_, err := os.Stat(filepath.Join(sysBlock, name, "partition"))
	return err == nil
}

// busFromPath classifies the transport from a resolved sysfs device path. The
// path threads through the controller that owns the disk, so a single substring
// identifies the bus (e.g. ".../usb3/3-1/..." or ".../nvme/nvme0/...").
func busFromPath(p string) string {
	switch {
	case strings.Contains(p, "/nvme/"):
		return "nvme"
	case strings.Contains(p, "/usb"):
		return "usb"
	case strings.Contains(p, "/ata"):
		return "sata"
	case p == "":
		return ""
	default:
		return "scsi"
	}
}

// usbLink walks up the parent disk's sysfs ancestry to the USB device node,
// which is the first ancestor exposing both `speed` (Mbps) and `version`
// (bcdUSB). Returns zero values if no such ancestor exists.
func usbLink(diskPath string) (mbps int, version string) {
	for d := diskPath; d != "/" && d != "." && d != ""; d = filepath.Dir(d) {
		sp := filepath.Join(d, "speed")
		vp := filepath.Join(d, "version")
		if fileExists(sp) && fileExists(vp) {
			mbps = readInt(sp)
			version = strings.TrimSpace(readString(vp))
			return
		}
	}
	return
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func readString(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return string(b)
}

func readInt(p string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(readString(p)))
	return n
}

func readBool(p string) bool {
	return strings.TrimSpace(readString(p)) == "1"
}

// readSectors reads a sysfs `size` file (count of 512-byte sectors) and returns
// bytes.
func readSectors(p string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(readString(p)), 10, 64)
	return n * 512
}

// DiskTopology exposes the sysfs bus/link facts of one kernel device to other
// packages (the disk registry) without exporting the sysfs plumbing.
func DiskTopology(name string) (types.Disk, bool) { return readDisk(name) }
