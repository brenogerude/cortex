// api/lib/btrfs/pool.go - the mutating side of the btrfs wrapper: pool create,
// device add, balance, pool delete, and the /etc/fstab line that remounts a
// pool at boot. Builders are pure (argv out, nothing run) so the exact commands
// can be shown as a dry run and unit-tested; Run is the one place they execute.
// Removing a single device is deliberately absent: a member leaves a pool only
// with the whole pool.
package btrfs

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"cortex/api/lib/privfs"
	"cortex/api/lib/sudo"
)

// Profile is a data profile this server creates pools with.
type Profile string

const (
	Single Profile = "single"
	RAID1  Profile = "raid1"
	RAID5  Profile = "raid5"
	RAID6  Profile = "raid6"
)

// Metadata pairs each data profile with the metadata profile that matches its
// redundancy: single for a one-disk pool (no second copy to lose), raid1 for
// raid1 and raid5 (survives 1 disk), raid1c3 for raid6 (survives 2; raid1
// metadata would make the second parity useless).
func (p Profile) Metadata() string {
	switch p {
	case Single:
		return "single"
	case RAID6:
		return "raid1c3"
	}
	return "raid1"
}

// MinDevices is the smallest pool this server builds per profile. btrfs itself
// accepts fewer, but a 2-disk raid5 is a mirror and a 3-disk raid6 is a triple
// mirror, so neither is offered as parity.
func (p Profile) MinDevices() int {
	switch p {
	case Single:
		return 1
	case RAID1:
		return 2
	case RAID6:
		return 4
	}
	return 3
}

// MaxDevices is the largest pool per profile, 0 for no limit. single is a
// one-disk volume here: spanning disks without redundancy loses everything
// when any one of them fails.
func (p Profile) MaxDevices() int {
	if p == Single {
		return 1
	}
	return 0
}

// Valid reports whether p is a profile this server creates.
func (p Profile) Valid() bool { return p == Single || p == RAID1 || p == RAID5 || p == RAID6 }

// FormatLabelMax is the longest label each standalone filesystem accepts
// (ext4 16 bytes, xfs 12). A formatter missing here is not offered.
var FormatLabelMax = map[string]int{"ext4": 16, "xfs": 12}

// FormatArgv formats one whole device as a standalone ext4 or xfs volume.
// Like MkfsArgv it never forces: the caller wipes first, and mkfs.xfs refuses
// (mkfs.ext4 asks, and with no terminal declines) if a signature reappeared.
func FormatArgv(fstype, label, device string) []string {
	return []string{"mkfs." + fstype, "-L", label, device}
}

// BalanceMode is what happens to existing chunks after a device is added.
type BalanceMode string

const (
	// Extend restripes every chunk across all devices, keeping the profile.
	Extend BalanceMode = "extend"
	// ConvertRAID6 rewrites data as raid6 and metadata as raid1c3.
	ConvertRAID6 BalanceMode = "convert"
)

// PoolMountDir is where pools created here are mounted.
const PoolMountDir = "/mnt"

// FstabOptions: nofail keeps a missing disk from blocking boot. The device
// timeout must outlast USB enclosure enumeration (the ProBox disks appear about
// 60 s after boot); with 5 s the mount job failed on every boot and the pool
// stayed unmounted. nofail means the wait never delays boot itself.
const FstabOptions = "defaults,nofail,x-systemd.device-timeout=180s"

// WipeArgv clears every filesystem and partition-table signature on the given
// paths. Callers pass partitions before their disk.
func WipeArgv(paths []string) []string {
	return append([]string{"wipefs", "-a"}, paths...)
}

// DeepWipeArgv erases every signature wipefs knows (GPT primary and backup
// headers, protective MBR, md/RAID and enclosure metadata, filesystems) even
// where it would otherwise refuse. Callers pass partitions before their disk.
func DeepWipeArgv(paths []string) []string {
	return append([]string{"wipefs", "--all", "--force"}, paths...)
}

// RereadArgv makes the kernel drop the partitions it still remembers.
func RereadArgv(disk string) []string { return []string{"blockdev", "--rereadpt", disk} }

// MkfsArgv creates a pool on one or more devices. -f is never passed: the caller wipes
// first, so mkfs still refuses if anything reappeared in between.
func MkfsArgv(label string, p Profile, devices []string) []string {
	argv := []string{"mkfs.btrfs", "-L", label, "-d", string(p), "-m", p.Metadata()}
	return append(argv, devices...)
}

// MkdirArgv creates the mount point.
func MkdirArgv(mount string) []string { return []string{"mkdir", "-p", mount} }

// MountArgv mounts a pool by any member device.
func MountArgv(device, mount string) []string { return MountFSArgv("btrfs", device, mount) }

// MountFSArgv mounts a filesystem of the given type.
func MountFSArgv(fstype, device, mount string) []string {
	return []string{"mount", "-t", fstype, device, mount}
}

// UmountArgv unmounts a pool.
func UmountArgv(mount string) []string { return []string{"umount", mount} }

// DeviceAddArgv adds one device to a mounted pool.
func DeviceAddArgv(device, mount string) []string {
	return []string{"btrfs", "device", "add", device, mount}
}

// BalanceArgv starts a background balance (--bg returns at once; progress is read
// with `btrfs balance status`). Extend restripes everything in place; convert
// rewrites data to raid6 and metadata to raid1c3.
func BalanceArgv(mount string, mode BalanceMode) []string {
	if mode == ConvertRAID6 {
		return []string{"btrfs", "balance", "start", "--bg", "-dconvert=raid6", "-mconvert=raid1c3", mount}
	}
	return []string{"btrfs", "balance", "start", "--bg", "--full-balance", mount}
}

// ForgetArgv drops unmounted devices from the kernel's btrfs device list, so a
// wiped member is not still reported by `btrfs filesystem show`.
func ForgetArgv() []string { return []string{"btrfs", "device", "scan", "--forget"} }

// UUIDArgv reads a filesystem UUID from one of its devices.
func UUIDArgv(device string) []string {
	return []string{"blkid", "-s", "UUID", "-o", "value", device}
}

// FstabLine is the boot mount entry for a pool.
func FstabLine(uuid, mount string) string { return FstabLineFS(uuid, mount, "btrfs") }

// FstabLineFS is the boot mount entry for any filesystem by UUID.
func FstabLineFS(uuid, mount, fstype string) string {
	return fmt.Sprintf("UUID=%s  %s  %s  %s  0  0", uuid, mount, fstype, FstabOptions)
}

// Run executes one argv as root (sudo -n, like the read side) and returns the
// combined output so a failure shows the tool's own message.
func Run(ctx context.Context, argv []string) (string, error) {
	cmd := exec.CommandContext(ctx, "sudo", append([]string{"-n"}, argv...)...)
	out, err := cmd.CombinedOutput()
	text := sudo.Clean(out) // drop sudo's own warnings (see lib/sudo)
	if err != nil {
		return text, fmt.Errorf("%s: %w", strings.Join(argv, " "), err)
	}
	return text, nil
}

// Fstab edits are file writes, not commands; the path is a var for tests.
var fstabPath = "/etc/fstab"

// AddFstab appends the pool's line unless its UUID is already listed.
func AddFstab(uuid, mount string) error {
	b, err := os.ReadFile(fstabPath)
	if err != nil {
		return err
	}
	if bytes.Contains(b, []byte("UUID="+uuid)) {
		return nil
	}
	if len(b) > 0 && b[len(b)-1] != '\n' {
		b = append(b, '\n')
	}
	b = append(b, []byte(FstabLine(uuid, mount)+"\n")...)
	return writeAtomic(fstabPath, b)
}

// FstabMount returns the mount point fstab gives UUID=uuid, "" when none.
func FstabMount(uuid string) string {
	b, err := os.ReadFile(fstabPath)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) > 1 && f[0] == "UUID="+uuid {
			return f[1]
		}
	}
	return ""
}

// FstabOptionsOf returns the options field of the active fstab line mounting
// UUID=uuid, "" when there is none.
func FstabOptionsOf(uuid string) string {
	b, err := os.ReadFile(fstabPath)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) > 3 && f[0] == "UUID="+uuid {
			return f[3]
		}
	}
	return ""
}

// SetFstabOptions rewrites the options of the active line mounting
// UUID=uuid to FstabOptions, keeping its other fields and every other line.
// It fails when no such line exists.
func SetFstabOptions(uuid string) error {
	b, err := os.ReadFile(fstabPath)
	if err != nil {
		return err
	}
	lines := strings.SplitAfter(string(b), "\n")
	found := false
	for i, line := range lines {
		f := strings.Fields(line)
		if len(f) < 4 || f[0] != "UUID="+uuid {
			continue
		}
		f[3] = FstabOptions
		for len(f) < 6 {
			f = append(f, "0")
		}
		nl := ""
		if strings.HasSuffix(line, "\n") {
			nl = "\n"
		}
		lines[i] = strings.Join(f, "  ") + nl
		found = true
	}
	if !found {
		return fmt.Errorf("no /etc/fstab line mounts UUID=%s", uuid)
	}
	return writeAtomic(fstabPath, []byte(strings.Join(lines, "")))
}

// AddFstabFS appends a line mounting any filesystem by UUID (nofail, so a
// missing disk never blocks boot) unless that mount point is already listed.
func AddFstabFS(uuid, mount, fstype string) error {
	b, err := os.ReadFile(fstabPath)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) > 1 && !strings.HasPrefix(f[0], "#") && f[1] == mount {
			return nil
		}
	}
	if len(b) > 0 && b[len(b)-1] != '\n' {
		b = append(b, '\n')
	}
	b = append(b, FstabLineFS(uuid, mount, fstype)+"\n"...)
	return writeAtomic(fstabPath, b)
}

// RemoveFstabMount drops every active line mounting at mount.
func RemoveFstabMount(mount string) error {
	b, err := os.ReadFile(fstabPath)
	if err != nil {
		return err
	}
	var keep []string
	for _, line := range strings.SplitAfter(string(b), "\n") {
		if f := strings.Fields(line); len(f) > 1 && !strings.HasPrefix(f[0], "#") && f[1] == mount {
			continue
		}
		keep = append(keep, line)
	}
	return writeAtomic(fstabPath, []byte(strings.Join(keep, "")))
}

// FstabSource returns the source field (e.g. "UUID=...") of the active fstab
// line mounting at mount, "" when there is none.
func FstabSource(mount string) string {
	b, err := os.ReadFile(fstabPath)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) > 1 && !strings.HasPrefix(f[0], "#") && f[1] == mount {
			return f[0]
		}
	}
	return ""
}

// RemoveFstab drops every line mounting UUID=uuid; other lines are untouched.
func RemoveFstab(uuid string) error {
	b, err := os.ReadFile(fstabPath)
	if err != nil {
		return err
	}
	var keep []string
	for _, line := range strings.SplitAfter(string(b), "\n") {
		if f := strings.Fields(line); len(f) > 0 && f[0] == "UUID="+uuid {
			continue
		}
		keep = append(keep, line)
	}
	return writeAtomic(fstabPath, []byte(strings.Join(keep, "")))
}

func writeAtomic(path string, b []byte) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	// fstab keeps its mode; through sudo when Cortex is not root.
	return privfs.WriteFileAtomic(path, b, info.Mode().Perm())
}

// ParseBalance reads `btrfs balance status`: running or not, and the progress
// line ("3 out of about 10 chunks balanced (4 considered),  70% left").
func ParseBalance(text string) (running bool, detail string) {
	for _, line := range strings.Split(text, "\n") {
		l := strings.TrimSpace(line)
		switch {
		case strings.Contains(l, "is running"), strings.Contains(l, "is paused"):
			running = true
		case strings.Contains(l, "chunks balanced"):
			detail = l
		}
	}
	return running, detail
}
