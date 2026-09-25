// api/lib/btrfs/btrfs_test.go
package btrfs

import "testing"

// sample mirrors the batched command output: leading @@MOUNTS, @@SHOW, then a
// per-mount @@USAGE/@@STATS pair.
const sample = mMounts + "\n" +
	"/dev/sda /mnt/NAS_TOSH_RD1 btrfs rw,relatime 0 0\n" +
	"proc /proc proc rw 0 0\n" +
	mShow + "\n" +
	"Label: 'NAS'  uuid: 3f2b1a90-1111-2222-3333-abcabcabcabc\n" +
	"\tTotal devices 2 FS bytes used 4508876738560\n" +
	"\tdevid    1 size 6001175126016 used 2254438369280 path /dev/sda\n" +
	"\tdevid    2 size 6001175126016 used 2254438369280 path /dev/sdb\n" +
	mUsage + "/mnt/NAS_TOSH_RD1\n" +
	"Overall:\n" +
	"    Device size:\t\t  12002350252032\n" +
	"    Used:\t\t\t   4508876738560\n" +
	"    Free (estimated):\t\t   7493473513472\t(min: 3746736756736)\n" +
	"Data,RAID1: Size:2250000000000, Used:2254438369280\n" +
	mStats + "/mnt/NAS_TOSH_RD1\n" +
	"[/dev/sda].corruption_errs  1\n" +
	"[/dev/sdb].corruption_errs  0\n"

func TestAssembleEndToEnd(t *testing.T) {
	fss := assemble(split(sample))
	if len(fss) != 1 {
		t.Fatalf("want 1 filesystem, got %d: %+v", len(fss), fss)
	}
	fs := fss[0]
	if fs.Mount != "/mnt/NAS_TOSH_RD1" {
		t.Fatalf("mount = %q (matched via device intersection)", fs.Mount)
	}
	if fs.UUID != "3f2b1a90-1111-2222-3333-abcabcabcabc" {
		t.Fatalf("uuid = %q", fs.UUID)
	}
	if fs.RaidProfile != "RAID1" {
		t.Fatalf("raid = %q", fs.RaidProfile)
	}
	// Usable capacity: logical block-group used + free (estimated), not the
	// raw device size (parseUsage).
	if fs.TotalBytes != 2254438369280+7493473513472 || fs.UsedBytes != 2254438369280 {
		t.Fatalf("capacity wrong: total %d used %d", fs.TotalBytes, fs.UsedBytes)
	}
	if len(fs.Devices) != 2 {
		t.Fatalf("devices = %v", fs.Devices)
	}
	if fs.DevErrors.Corruption != 1 {
		t.Fatalf("corruption = %d, want 1", fs.DevErrors.Corruption)
	}
}

// An unmounted pool (device not in the mount table) still lists identity and
// devices, just with no mount and zero capacity - never a panic.
func TestAssembleUnmountedPool(t *testing.T) {
	text := mMounts + "\nproc /proc proc rw 0 0\n" +
		mShow + "\n" +
		"Label: none  uuid: aaaa-bbbb\n" +
		"\tdevid    1 size 100 used 0 path /dev/sdz\n"
	fss := assemble(split(text))
	if len(fss) != 1 {
		t.Fatalf("want 1 fs, got %d", len(fss))
	}
	if fss[0].Mount != "" || fss[0].TotalBytes != 0 {
		t.Fatalf("unmounted pool should have empty mount + zero cap: %+v", fss[0])
	}
}
