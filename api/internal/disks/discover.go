// internal/disks/discover.go - find the physical disks attached right now.
// Read-only: lsblk for identity, sysfs for bus/link, /dev/disk/by-path for the
// physical port, /proc/self/mounts for what each disk carries.
package disks

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"cortex/api/internal/provider"
	"cortex/api/lib/lsblk"
	"cortex/api/lib/smart"
)

// Package vars so tests can point them at fixtures.
var (
	byPathDir  = "/dev/disk/by-path"
	byIDDir    = "/dev/disk/by-id"
	mountsFile = "/proc/self/mounts"
	listDisks  = lsblk.Disks
	topology   = provider.DiskTopology
	linkOf     = readLink
	smarts     = newSmartCache(smartTTL, smart.Read)
)

// mmcAreas are the eMMC hardware partitions the kernel exposes as extra whole
// disks (boot0/boot1/rpmb). They are part of the eMMC, not separate media.
var mmcAreas = regexp.MustCompile(`^mmcblk\d+(boot\d+|rpmb)$`)

// physical reports whether an lsblk row is a real, readable disk: a "disk"
// type, not a virtual device, not an eMMC hardware partition, and with media
// (a USB bridge with no disk behind it reports 0 bytes).
func physical(d lsblk.Device) bool {
	return d.Type == "disk" && !provider.IsVirtualDisk(d.Name) && !mmcAreas.MatchString(d.Name) && d.SizeBytes > 0
}

// Discover lists attached physical disks (see physical) with their link,
// identifiers, mounts and SMART summary.
func Discover(ctx context.Context) ([]Live, error) { return discover(ctx, false) }

// discoverLight lists the same disks from lsblk and the /dev/disk links only:
// no power query and no SMART read, so it never sends a disk an ATA command.
func discoverLight(ctx context.Context) ([]Live, error) { return discover(ctx, true) }

func discover(ctx context.Context, light bool) ([]Live, error) {
	devs, err := listDisks(ctx)
	if err != nil {
		return nil, err
	}
	paths := byPathIndex(readLinks(byPathDir))
	ids := byIDIndex(readLinks(byIDDir))
	mounts := mountsByDisk(readFile(mountsFile))
	var out []Live
	for _, d := range devs {
		if !physical(d) {
			continue
		}
		l := Live{
			Kernel: d.Name, Model: d.Model, Serial: d.Serial, WWN: d.WWN,
			SizeBytes: d.SizeBytes, Rotational: d.Rotational, Bus: d.Tran,
			ByPath: paths[d.Name], ByID: ids[d.Name], Mounts: mounts[d.Name],
			Link: linkOf(d.Name),
		}
		if light {
			out = append(out, l)
			continue
		}
		// hdparm -C and smartctl are ATA pass-through commands. Sent to a USB
		// disk that has commands in flight (an SMR drive draining a long
		// write), they can time out in the bridge, and the kernel answers with
		// a UAS abort and a USB reset of the disk. A busy disk is plainly
		// spinning, and its last SMART report is served until it is idle.
		busy := inflight(d.Name)
		if d.Rotational {
			if busy {
				l.PowerState = "active/idle"
			} else {
				l.PowerState = drivePower(ctx, "/dev/"+d.Name)
			}
		}
		skip := asleep(l.PowerState) || (busy && smarts.has("/dev/"+d.Name, d.Serial))
		rep, at, serr := smarts.get(ctx, "/dev/"+d.Name, d.Serial, skip)
		l.Health = healthFrom(rep, serr, at)
		if serr == nil {
			applySmartLink(&l.Link, rep)
			l.SmartModel = rep.Model
			if l.Model == "" {
				l.Model = rep.Model // some bridges hide the model from lsblk
			}
		}
		driveIdentity(&l, rep, serr == nil, usbSerial(l.Link.USBPort))
		if t, ok := topology(d.Name); ok {
			if t.Bus != "" {
				l.Bus = t.Bus
			}
			l.LinkMbps = t.LinkMbps
		}
		out = append(out, l)
	}
	return out, nil
}

// readLinks returns link name -> kernel name for every entry of a
// /dev/disk/by-* directory.
func readLinks(dir string) map[string]string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, e := range entries {
		target, err := os.Readlink(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		out[e.Name()] = filepath.Base(target)
	}
	return out
}

// byPathIndex maps a whole-disk kernel name to its port path. Partition links
// ("-part1") are ignored. When udev publishes several aliases for one disk the
// lexically first wins, so the choice is stable across reboots.
func byPathIndex(links map[string]string) map[string]string {
	names := make([]string, 0, len(links))
	for name := range links {
		names = append(names, name)
	}
	sort.Strings(names)
	out := map[string]string{}
	for _, name := range names {
		if strings.Contains(name, "-part") {
			continue
		}
		kernel := links[name]
		if _, ok := out[kernel]; !ok {
			out[kernel] = name
		}
	}
	return out
}

// byIDIndex maps a whole-disk kernel name to all its /dev/disk/by-id names,
// sorted. Partition links are dropped.
func byIDIndex(links map[string]string) map[string][]string {
	out := map[string][]string{}
	for name, kernel := range links {
		if strings.Contains(name, "-part") {
			continue
		}
		out[kernel] = append(out[kernel], name)
	}
	for k := range out {
		sort.Strings(out[k])
	}
	return out
}

// mountsByDisk maps a whole-disk kernel name to the mount points of its
// partitions (or of the disk itself), first mount per source only.
func mountsByDisk(text string) map[string][]string {
	out := map[string][]string{}
	seenSrc := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || !strings.HasPrefix(f[0], "/dev/") || seenSrc[f[0]] {
			continue
		}
		seenSrc[f[0]] = true
		disk := parentDisk(strings.TrimPrefix(f[0], "/dev/"))
		out[disk] = append(out[disk], f[1])
	}
	return out
}

// parentDisk strips a partition suffix: sda1 -> sda, nvme0n1p2 -> nvme0n1,
// mmcblk0p1 -> mmcblk0.
func parentDisk(name string) string {
	// nvme/mmc names end in a digit even as whole disks, so only a "p<digits>"
	// suffix marks a partition there.
	if strings.HasPrefix(name, "nvme") || strings.HasPrefix(name, "mmcblk") {
		if i := strings.LastIndex(name, "p"); i > 0 && isDigits(name[i+1:]) {
			return name[:i]
		}
		return name
	}
	trimmed := strings.TrimRight(name, "0123456789")
	if trimmed == "" {
		return name
	}
	return trimmed
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func readFile(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return string(b)
}

// usbSerial is the serial a USB device reports in its descriptor ("" when the
// disk is not on USB or the device has none).
func usbSerial(port string) string {
	if port == "" {
		return ""
	}
	return attr(filepath.Join(usbDevicesDir, port), "serial")
}

// driveIdentity makes Serial (and Model) the drive's own, not the USB bridge's.
// When udev cannot read the drive's serial at probe time (a slow spin-up, a
// bridge that hides it), it falls back to the bridge's USB serial, which belongs
// to the bay ("0000000000000003"): the disk would get a new identity, and two
// disks swapping bays would swap identities. SMART reads the drive's ATA
// IDENTIFY, so its serial wins; without SMART, a bridge serial is dropped so the
// disk shows as unidentified instead of being registered as a new disk.
func driveIdentity(l *Live, rep smart.Report, smartOK bool, bridgeSerial string) {
	if sn := strings.TrimSpace(rep.Serial); smartOK && sn != "" {
		if sn != l.Serial {
			l.Serial = sn
			if m := strings.TrimSpace(rep.Model); m != "" {
				l.Model = m
			}
			// udev lost the WWN with the serial (it could not read the
			// drive at probe time); identity is keyed on the WWN when the
			// drive has one, so it comes back from SMART too.
			if l.WWN == "" {
				l.WWN = rep.WWN
			}
		}
		return
	}
	if bridgeSerial != "" && l.Serial == bridgeSerial {
		l.Serial = ""
	}
}

// inflight reports whether the disk has I/O in flight right now
// (/sys/class/block/<name>/inflight: reads and writes queued at the device).
var inflight = func(name string) bool {
	f := strings.Fields(readString(filepath.Join(sysClassBlock, name, "inflight")))
	for _, v := range f {
		if v != "0" {
			return true
		}
	}
	return false
}
