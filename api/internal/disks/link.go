// internal/disks/link.go - how a disk is attached, read from sysfs only.
// Read-only and unprivileged except the optional debugfs read for eMMC/SD bus
// timing (root only, skipped when absent). A fact the kernel does not expose is
// left empty, never guessed.
package disks

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"cortex/api/internal/types"
)

// Package vars so tests can point them at fixture trees.
var (
	sysClassBlock = "/sys/class/block"
	debugfsRoot   = "/sys/kernel/debug"
)

// readLink resolves the disk's sysfs device path and reads the link facts of
// the controller that owns it. The resolved path threads through every hop
// (PCIe function, USB hub, bridge), so walking up it finds the right node.
func readLink(kernel string) types.DiskLink {
	dev, err := filepath.EvalSymlinks(filepath.Join(sysClassBlock, kernel))
	if err != nil {
		return types.DiskLink{}
	}
	switch {
	case strings.HasPrefix(kernel, "mmcblk"):
		return mmcLink(dev)
	case strings.Contains(dev, "/usb"):
		return usbLink(dev)
	case strings.Contains(dev, "/nvme/"):
		return pcieLink(dev)
	case strings.Contains(dev, "/ata"):
		return types.DiskLink{Transport: "SATA"}
	case strings.Contains(dev, "/host") || strings.Contains(dev, "/target"):
		return types.DiskLink{Transport: "SAS/SCSI"}
	}
	return types.DiskLink{}
}

// pcieLink reads the negotiated and maximum PCIe link of the first ancestor
// that is a PCI function (it exposes current_link_speed).
func pcieLink(dev string) types.DiskLink {
	l := types.DiskLink{Transport: "PCIe", Driver: "nvme"}
	fn, ok := ancestorWith(dev, "current_link_speed")
	if !ok {
		return l
	}
	cur, curW := gts(attr(fn, "current_link_speed")), attr(fn, "current_link_width")
	max, maxW := gts(attr(fn, "max_link_speed")), attr(fn, "max_link_width")
	if g := pcieGen(cur); g != "" && curW != "" {
		l.Standard = fmt.Sprintf("PCIe %s x%s", g, curW)
	}
	if cur != "" && curW != "" {
		l.Speed = fmt.Sprintf("%s GT/s x%s", cur, curW)
	}
	if g := pcieGen(max); g != "" && maxW != "" {
		l.MaxSpeed = fmt.Sprintf("PCIe %s x%s (%s GT/s)", g, maxW, max)
	}
	return l
}

// gts takes the number off a sysfs link speed ("5.0 GT/s PCIe" -> "5.0").
func gts(s string) string {
	f := strings.Fields(s)
	if len(f) == 0 {
		return ""
	}
	if _, err := strconv.ParseFloat(f[0], 64); err != nil {
		return ""
	}
	return f[0]
}

// pcieGen maps a per-lane transfer rate to its PCIe generation.
func pcieGen(rate string) string {
	switch rate {
	case "2.5":
		return "1.0"
	case "5.0", "5":
		return "2.0"
	case "8.0", "8":
		return "3.0"
	case "16.0", "16":
		return "4.0"
	case "32.0", "32":
		return "5.0"
	case "64.0", "64":
		return "6.0"
	}
	return ""
}

// usbLink reads the USB device the disk hangs off (first ancestor exposing
// idVendor and speed: the bridge) and the driver bound to its interface (the
// hop just below it on the path).
func usbLink(dev string) types.DiskLink {
	l := types.DiskLink{Transport: "USB"}
	var iface string
	for d := dev; d != "/" && d != "." && d != ""; d = filepath.Dir(d) {
		if fileExists(filepath.Join(d, "idVendor")) && fileExists(filepath.Join(d, "speed")) {
			mfr, prod := attr(d, "manufacturer"), attr(d, "product")
			l.Bridge = strings.TrimSpace(mfr + " " + prod)
			l.BridgeID = attr(d, "idVendor") + ":" + attr(d, "idProduct")
			l.USBVersion = attr(d, "version")
			l.USBPort = filepath.Base(d)
			mbps := attr(d, "speed")
			l.Standard = usbStandard(mbps)
			if mbps != "" {
				l.Speed = mbps + " Mbps"
			}
			if iface != "" {
				if t, err := os.Readlink(filepath.Join(iface, "driver")); err == nil {
					l.Driver = filepath.Base(t)
				}
			}
			return l
		}
		iface = d
	}
	return l
}

// usbStandard names the USB signalling mode for a sysfs speed in Mbps.
func usbStandard(mbps string) string {
	switch mbps {
	case "1.5":
		return "USB 1.0 Low Speed"
	case "12":
		return "USB 1.1 Full Speed"
	case "480":
		return "USB 2.0 High Speed"
	case "5000":
		return "USB 3.2 Gen 1"
	case "10000":
		return "USB 3.2 Gen 2"
	case "20000":
		return "USB 3.2 Gen 2x2"
	}
	if mbps != "" {
		return "USB"
	}
	return ""
}

// mmcLink reads the card type and eMMC revision from the card node (parent of
// the block dir), and the bus timing from the host's debugfs ios file when it
// is readable.
func mmcLink(dev string) types.DiskLink {
	card := filepath.Dir(filepath.Dir(dev)) // .../mmc0/mmc0:0001/block/mmcblk0 -> .../mmc0:0001
	l := types.DiskLink{Driver: "mmcblk"}
	switch attr(card, "type") {
	case "MMC":
		l.Transport = "eMMC"
		l.Standard = emmcVersion(attr(card, "rev"))
	case "SD":
		l.Transport = "SD"
		l.Standard = "SD"
	default:
		l.Transport = "MMC"
	}
	host := filepath.Base(filepath.Dir(card)) // "mmc0"
	if mode, clock := mmcIOS(readString(filepath.Join(debugfsRoot, host, "ios"))); mode != "" {
		l.Mode = mode
		l.Speed = clock
	}
	return l
}

// emmcVersion maps the EXT_CSD revision sysfs reports ("0x8") to the eMMC spec.
func emmcVersion(rev string) string {
	n, err := strconv.ParseInt(strings.TrimPrefix(strings.ToLower(rev), "0x"), 16, 32)
	if err != nil {
		return "eMMC"
	}
	v := map[int64]string{0: "4.0", 1: "4.1", 2: "4.2", 3: "4.3", 5: "4.41", 6: "4.5", 7: "5.0", 8: "5.1"}[n]
	if v == "" {
		return "eMMC"
	}
	return "eMMC " + v
}

// mmcIOS pulls the timing mode and actual clock out of a debugfs ios dump:
// "timing spec:	10 (mmc HS400)" -> "HS400", "actual clock:	200000000 Hz" -> "200 MHz".
func mmcIOS(text string) (mode, clock string) {
	for _, line := range strings.Split(text, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "timing spec":
			if i, j := strings.Index(v, "("), strings.LastIndex(v, ")"); i >= 0 && j > i {
				// "(mmc HS400 enhanced strobe)": drop the bus word, keep the mode.
				if f := strings.Fields(v[i+1 : j]); len(f) > 1 {
					mode = strings.Join(f[1:], " ")
				} else if len(f) == 1 {
					mode = f[0]
				}
			}
		case "actual clock":
			if hz, err := strconv.ParseInt(strings.Fields(v + " ")[0], 10, 64); err == nil && hz > 0 {
				clock = fmt.Sprintf("%d MHz", hz/1_000_000)
			}
		}
	}
	return mode, clock
}

func ancestorWith(dev, file string) (string, bool) {
	for d := dev; d != "/" && d != "." && d != ""; d = filepath.Dir(d) {
		if fileExists(filepath.Join(d, file)) {
			return d, true
		}
	}
	return "", false
}

func attr(dir, name string) string { return strings.TrimSpace(readString(filepath.Join(dir, name))) }

func readString(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return string(b)
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
