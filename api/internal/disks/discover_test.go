// internal/disks/discover_test.go
package disks

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/lsblk"
	"cortex/api/lib/smart"
)

func TestParentDisk(t *testing.T) {
	cases := map[string]string{
		"sda1": "sda", "sda": "sda", "sdab12": "sdab",
		"nvme0n1p2": "nvme0n1", "nvme0n1": "nvme0n1", "mmcblk0p1": "mmcblk0",
	}
	for in, want := range cases {
		if got := parentDisk(in); got != want {
			t.Errorf("parentDisk(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestByPathIndex(t *testing.T) {
	links := map[string]string{
		"platform-xhci-usb-0:1:1.0-scsi-0:0:0:0":       "sda",
		"platform-xhci-usb-0:1:1.0-scsi-0:0:0:0-part1": "sda1",
		"platform-xhci-usbv3-0:1:1.0-scsi-0:0:0:0":     "sda",
		"platform-nvme-pci-0000:01:00.0-nvme-1":        "nvme0n1",
	}
	want := map[string]string{
		"sda":     "platform-xhci-usb-0:1:1.0-scsi-0:0:0:0",
		"nvme0n1": "platform-nvme-pci-0000:01:00.0-nvme-1",
	}
	if got := byPathIndex(links); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestMountsByDisk(t *testing.T) {
	text := "/dev/sda1 /mnt/a btrfs rw 0 0\n" +
		"/dev/sda1 /mnt/a/sub btrfs rw 0 0\n" +
		"/dev/sda2 /mnt/b ext4 rw 0 0\n" +
		"/dev/nvme0n1p2 / ext4 rw 0 0\n" +
		"proc /proc proc rw 0 0\n"
	want := map[string][]string{"sda": {"/mnt/a", "/mnt/b"}, "nvme0n1": {"/"}}
	if got := mountsByDisk(text); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestDiscoverSkipsVirtualAndJoins(t *testing.T) {
	dir := t.TempDir()
	byPath := filepath.Join(dir, "by-path")
	if err := os.Mkdir(byPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../sda", filepath.Join(byPath, "usb-port1")); err != nil {
		t.Fatal(err)
	}
	mounts := filepath.Join(dir, "mounts")
	os.WriteFile(mounts, []byte("/dev/sda1 /mnt/a btrfs rw 0 0\n"), 0o600)

	oldBP, oldM, oldL, oldT := byPathDir, mountsFile, listDisks, topology
	byPathDir, mountsFile = byPath, mounts
	listDisks = func(context.Context) ([]lsblk.Device, error) {
		return []lsblk.Device{
			{Name: "sda", Type: "disk", Tran: "usb", Model: "M", Serial: "A1", SizeBytes: 10},
			{Name: "loop0", Type: "loop"},
			{Name: "mtdblock0", Type: "disk", SizeBytes: 16},
			{Name: "ram0", Type: "disk", SizeBytes: 16},
			{Name: "mmcblk0boot0", Type: "disk", SizeBytes: 4},
			{Name: "mmcblk0rpmb", Type: "disk", SizeBytes: 4},
			{Name: "sde", Type: "disk", Tran: "usb", Model: "VirtualDisk", Serial: "4", SizeBytes: 0},
			{Name: "sda1", Type: "part", SizeBytes: 9},
		}, nil
	}
	topology = func(name string) (types.Disk, bool) {
		return types.Disk{Bus: "usb", LinkMbps: 5000}, name == "sda"
	}
	oldLink, oldS, oldID := linkOf, smarts, byIDDir
	linkOf = func(string) types.DiskLink { return types.DiskLink{Transport: "USB"} }
	smarts = newSmartCache(time.Minute, func(context.Context, string) (smart.Report, error) {
		ok := true
		return smart.Report{Model: "M", Healthy: &ok, TempC: 30, SataVersion: "SATA 3.3", SataSpeedCur: "6.0 Gb/s"}, nil
	})
	byIDDir = filepath.Join(dir, "none")
	t.Cleanup(func() {
		byPathDir, mountsFile, listDisks, topology = oldBP, oldM, oldL, oldT
		linkOf, smarts, byIDDir = oldLink, oldS, oldID
	})

	got, err := Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("only sda is a physical disk with media, got %+v", got)
	}
	h := got[0].Health
	if h.Status != "PASSED" || h.TempC != 30 || got[0].Link.Interface != "SATA 3.3" || got[0].Link.IfSpeed != "6.0 Gb/s" {
		t.Fatalf("health/link not joined: %+v %+v", h, got[0].Link)
	}
	got[0].Health, got[0].Link = types.DiskHealth{}, types.DiskLink{}
	want := []Live{{Kernel: "sda", Model: "M", SmartModel: "M", Serial: "A1", SizeBytes: 10, Bus: "usb", LinkMbps: 5000,
		ByPath: "usb-port1", Mounts: []string{"/mnt/a"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestByIDIndex(t *testing.T) {
	links := map[string]string{
		"wwn-0x5000039b58d231e4":         "sdb",
		"ata-TOSHIBA_HDWG460_Z1E0":       "sdb",
		"ata-TOSHIBA_HDWG460_Z1E0-part1": "sdb1",
	}
	want := map[string][]string{"sdb": {"ata-TOSHIBA_HDWG460_Z1E0", "wwn-0x5000039b58d231e4"}}
	if got := byIDIndex(links); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestSmartCacheTTL(t *testing.T) {
	calls := 0
	c := newSmartCache(time.Minute, func(context.Context, string) (smart.Report, error) {
		calls++
		return smart.Report{Model: "M"}, nil
	})
	now := time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	ctx := context.Background()
	c.get(ctx, "/dev/sda", "A", false)
	now = now.Add(30 * time.Second)
	c.get(ctx, "/dev/sda", "A", false)
	if calls != 1 {
		t.Fatalf("within TTL: calls = %d, want 1", calls)
	}
	c.get(ctx, "/dev/sda", "B", false) // same node, different disk
	if calls != 2 {
		t.Fatalf("new serial must not reuse the old report: calls = %d", calls)
	}
	now = now.Add(31 * time.Second)
	c.get(ctx, "/dev/sda", "A", false)
	if calls != 3 {
		t.Fatalf("after TTL: calls = %d, want 3", calls)
	}
}

func TestHealthFrom(t *testing.T) {
	pass, fail, used := true, false, 36
	at := time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		rep  smart.Report
		err  error
		want types.DiskHealth
	}{
		{"read failure", smart.Report{}, os.ErrNotExist, types.DiskHealth{Status: "UNKNOWN",
			Error: "smartctl could not read this device (no SMART pass-through, or no medium)", CheckedAt: "2026-11-14T00:00:00Z"}},
		{"ata pass", smart.Report{Healthy: &pass, TempC: 38, PowerOnHours: 10, Reallocated: 1, Pending: 2, Protocol: "ATA", RotationRPM: 7200},
			nil, types.DiskHealth{Status: "PASSED", TempC: 38, PowerOnHours: 10, Reallocated: 1, Pending: 2, RotationRPM: 7200, CheckedAt: "2026-11-14T00:00:00Z"}},
		{"nvme fail shows media errors once", smart.Report{Healthy: &fail, Reallocated: 3, MediaErrors: 3, Protocol: "NVMe", PercentUsed: &used},
			nil, types.DiskHealth{Status: "FAILED", MediaErrors: 3, PercentUsed: &used, CheckedAt: "2026-11-14T00:00:00Z"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := healthFrom(tc.rep, tc.err, at); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestDriveIdentityPrefersTheDriveOverTheBridge(t *testing.T) {
	cases := []struct {
		name              string
		lsModel, lsSerial string
		rep               smart.Report
		smartOK           bool
		bridge            string
		wantModel, wantSN string
	}{
		{"udev fell back to the bay serial: SMART restores the drive",
			"HDWG460", "0000000000000003", smart.Report{Model: "TOSHIBA HDWG460", Serial: "Z1E0A046FR1H", WWN: "0x5000039b58d2330e"}, true, "0000000000000003",
			"TOSHIBA HDWG460", "Z1E0A046FR1H"},
		{"udev read the drive: nothing changes",
			"TOSHIBA HDWG460", "Z1E0A02CFR1H", smart.Report{Model: "TOSHIBA HDWG460", Serial: "Z1E0A02CFR1H"}, true, "0000000000000001",
			"TOSHIBA HDWG460", "Z1E0A02CFR1H"},
		{"no SMART and a bay serial: unidentified, not a new disk",
			"HDWG460", "0000000000000003", smart.Report{}, false, "0000000000000003",
			"HDWG460", ""},
		{"no SMART, drive serial from udev: kept",
			"M", "A1", smart.Report{}, false, "0000000000000001",
			"M", "A1"},
		{"SMART without a serial: lsblk kept",
			"M", "A1", smart.Report{Model: "X"}, true, "",
			"M", "A1"},
	}
	for _, c := range cases {
		l := Live{Model: c.lsModel, Serial: c.lsSerial}
		driveIdentity(&l, c.rep, c.smartOK, c.bridge)
		if l.Model != c.wantModel || l.Serial != c.wantSN {
			t.Errorf("%s: model %q serial %q, want %q %q", c.name, l.Model, l.Serial, c.wantModel, c.wantSN)
		}
	}
	// The NAS case: D3 is registered by WWN, which udev also lost.
	l := Live{Model: "HDWG460", Serial: "0000000000000003"}
	driveIdentity(&l, smart.Report{Model: "TOSHIBA HDWG460", Serial: "Z1E0A046FR1H", WWN: "0x5000039b58d2330e"}, true, "0000000000000003")
	if Identity(l.Model, l.Serial, l.WWN) != "wwn:0x5000039b58d2330e" {
		t.Fatalf("the corrected disk must map back to its registered identity, got %q", Identity(l.Model, l.Serial, l.WWN))
	}
	// A drive udev read properly keeps udev's WWN.
	l = Live{Model: "M", Serial: "A1", WWN: "0xaaa"}
	driveIdentity(&l, smart.Report{Model: "M", Serial: "A1", WWN: "0xbbb"}, true, "")
	if l.WWN != "0xaaa" {
		t.Fatalf("wwn = %q", l.WWN)
	}
}

// TestBusyDiskGetsNoPassThrough: while a disk has I/O in flight Cortex sends
// it no hdparm -C and no smartctl (once a report is cached), since a USB
// bridge can time those out and reset the disk mid-write.
func TestBusyDiskGetsNoPassThrough(t *testing.T) {
	oldL, oldT, oldLink, oldS, oldP, oldI, oldID, oldBP := listDisks, topology, linkOf, smarts, drivePower, inflight, byIDDir, byPathDir
	t.Cleanup(func() {
		listDisks, topology, linkOf, smarts, drivePower, inflight, byIDDir, byPathDir = oldL, oldT, oldLink, oldS, oldP, oldI, oldID, oldBP
	})
	listDisks = func(context.Context) ([]lsblk.Device, error) {
		return []lsblk.Device{{Name: "sda", Type: "disk", Tran: "usb", Model: "M", Serial: "A1", SizeBytes: 10, Rotational: true}}, nil
	}
	topology = func(string) (types.Disk, bool) { return types.Disk{}, false }
	linkOf = func(string) types.DiskLink { return types.DiskLink{Transport: "USB"} }
	byIDDir, byPathDir = t.TempDir(), t.TempDir()
	clock := time.Unix(0, 0)
	reads, hdparms := 0, 0
	smarts = newSmartCache(time.Minute, func(context.Context, string) (smart.Report, error) {
		reads++
		ok := true
		return smart.Report{Model: "M", Serial: "A1", Healthy: &ok, TempC: 40}, nil
	})
	smarts.now = func() time.Time { return clock }
	drivePower = func(context.Context, string) string { hdparms++; return "active/idle" }
	busy := true
	inflight = func(string) bool { return busy }

	cases := []struct {
		name           string
		busy           bool
		advance        time.Duration
		reads, hdparms int
		wantTemp       int
	}{
		{"busy, nothing cached: SMART is read once anyway", true, 0, 1, 0, 40},
		{"busy, cache stale: served from cache, no commands", true, 2 * time.Minute, 1, 0, 40},
		{"idle again: both are asked", false, 0, 2, 1, 40},
	}
	for _, c := range cases {
		busy = c.busy
		clock = clock.Add(c.advance)
		got, err := Discover(context.Background())
		if err != nil || len(got) != 1 {
			t.Fatalf("%s: %v %+v", c.name, err, got)
		}
		if reads != c.reads || hdparms != c.hdparms || got[0].Health.TempC != c.wantTemp || got[0].PowerState != "active/idle" {
			t.Fatalf("%s: reads %d hdparms %d health %+v state %q", c.name, reads, hdparms, got[0].Health, got[0].PowerState)
		}
	}
}
