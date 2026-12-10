// lib/btrfs/device.go - per-member reads and argv for device remove, replace,
// resize and error-counter reset on a mounted pool.
package btrfs

import (
	"regexp"
	"strconv"
	"strings"

	"cortex/api/internal/types"
)

// DeviceEntry is one member line of `btrfs filesystem show --raw <mount>`.
type DeviceEntry struct {
	DevID     int
	SizeBytes int64
	UsedBytes int64
	Path      string // "" when the device is missing
	Missing   bool
}

// ShowRawArgv lists a mounted pool's members with byte sizes.
func ShowRawArgv(mount string) []string {
	return []string{"btrfs", "filesystem", "show", "--raw", mount}
}

// DeviceStatsArgv reads every member's error counters.
func DeviceStatsArgv(mount string) []string { return []string{"btrfs", "device", "stats", mount} }

// ResetStatsArgv prints and zeroes one member's error counters.
func ResetStatsArgv(path string) []string { return []string{"btrfs", "device", "stats", "-z", path} }

// ReplaceStatusArgv prints the replace state once (no live loop).
func ReplaceStatusArgv(mount string) []string {
	return []string{"btrfs", "replace", "status", "-1", mount}
}

// ReplaceStartArgv starts replacing member devid with dev in the background.
// -r reads from the old disk only when no other good copy exists, sparing a
// failing disk; it is left out when the old disk is missing.
func ReplaceStartArgv(devid int, dev, mount string, missing bool) []string {
	argv := []string{"btrfs", "replace", "start", "-f"}
	if !missing {
		argv = append(argv, "-r")
	}
	return append(argv, strconv.Itoa(devid), dev, mount)
}

// ReplaceCancelArgv stops a running replace; the old disk stays a member.
func ReplaceCancelArgv(mount string) []string { return []string{"btrfs", "replace", "cancel", mount} }

// DeviceRemoveArgv moves a member's data to the others and drops it ("missing"
// for a member that is gone). It blocks until done, so callers detach it.
func DeviceRemoveArgv(devid int, mount string, missing bool) []string {
	what := strconv.Itoa(devid)
	if missing {
		what = "missing"
	}
	return []string{"btrfs", "device", "remove", what, mount}
}

// ResizeMaxArgv grows one member to the whole size of its device.
func ResizeMaxArgv(devid int, mount string) []string {
	return []string{"btrfs", "filesystem", "resize", strconv.Itoa(devid) + ":max", mount}
}

var devLine = regexp.MustCompile(`^\s*devid\s+(\d+)\s+size\s+(\d+)\s+used\s+(\d+)\s+path\s+(.+?)\s*$`)

// ParseShowRaw reads the member lines of `filesystem show --raw`. A missing
// member shows as "path <missing disk>" (or with a MISSING suffix).
func ParseShowRaw(text string) []DeviceEntry {
	var out []DeviceEntry
	for _, line := range strings.Split(text, "\n") {
		m := devLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		id, _ := strconv.Atoi(m[1])
		size, _ := strconv.ParseInt(m[2], 10, 64)
		used, _ := strconv.ParseInt(m[3], 10, 64)
		path := m[4]
		missing := strings.Contains(path, "<missing") || strings.HasSuffix(path, "MISSING")
		if missing {
			path = ""
		}
		out = append(out, DeviceEntry{DevID: id, SizeBytes: size, UsedBytes: used, Path: path, Missing: missing})
	}
	return out
}

var statLine = regexp.MustCompile(`^\[(.+)\]\.(\w+)\s+(\d+)\s*$`)

// ParseDeviceStats reads `device stats` per member: "[/dev/sda].write_io_errs 0".
// Keys are the bracketed device ("/dev/sda", or "devid:3" for a missing one).
func ParseDeviceStats(text string) map[string]types.DeviceErrors {
	out := map[string]types.DeviceErrors{}
	for _, line := range strings.Split(text, "\n") {
		m := statLine.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[3])
		e := out[m[1]]
		switch m[2] {
		case "read_io_errs":
			e.Read = n
		case "write_io_errs":
			e.Write = n
		case "flush_io_errs":
			e.Flush = n
		case "corruption_errs":
			e.Corruption = n
		case "generation_errs":
			e.Generation = n
		}
		out[m[1]] = e
	}
	return out
}

var replacePct = regexp.MustCompile(`([\d.]+)% done`)

// ParseReplaceStatus reads `replace status -1`: running with its percent, or
// the last outcome line ("Never started", "Started on ..., finished on ...").
func ParseReplaceStatus(text string) (running bool, percent float64, detail string) {
	detail = strings.TrimSpace(text)
	if m := replacePct.FindStringSubmatch(detail); m != nil {
		p, _ := strconv.ParseFloat(m[1], 64)
		return true, p, detail
	}
	return false, 0, detail
}
