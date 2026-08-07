// internal/provider/filesystems.go
package provider

import (
	"context"

	"cortex/api/internal/types"
	"cortex/api/lib/btrfs"
)

// collectFilesystems is the real, read-only Filesystems collector. It reads the
// btrfs pool inventory (show + usage + device stats) through lib/btrfs, which
// runs the commands on this host.
//
// collectFilesystems reads the live btrfs filesystems. Errors
// (btrfs missing, no permission) surface through the card's LastErr; the data is
// an empty filesystem list rather than fabricated numbers.
func collectFilesystems(ctx context.Context) (any, error) {
	fss, err := btrfs.List(ctx)
	if err != nil {
		return types.FilesystemsData{Filesystems: []types.Filesystem{}}, err
	}
	if fss == nil {
		fss = []types.Filesystem{}
	}
	// Enrich each pool with its backing-disk topology (bus, link speed, HDD/SSD)
	// from sysfs. Read-only and best-effort: an unresolved device yields no Disk
	// rather than failing the frame.
	for i := range fss {
		fss[i].Disks = disksFor(fss[i].Devices)
		fss[i].BootMount, fss[i].BootMountStale = bootMount(fss[i].UUID)
	}
	return types.FilesystemsData{Filesystems: fss}, nil
}

// bootMount reads the pool's /etc/fstab options and whether they differ from
// Cortex's standard. A pool without an fstab line is not stale: it was
// mounted by hand and Cortex does not mount it at boot.
func bootMount(uuid string) (string, bool) {
	opts := btrfs.FstabOptionsOf(uuid)
	return opts, opts != "" && opts != btrfs.FstabOptions
}

// CollectFilesystems re-reads the pool inventory now; the pool write path calls
// it after a change so the card does not wait for the next tick.
func CollectFilesystems(ctx context.Context) (any, error) { return collectFilesystems(ctx) }
