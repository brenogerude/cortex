// internal/provider/cards_test.go
package provider

import (
	"testing"

	"cortex/api/internal/types"
)

func TestCardsCoverAllFive(t *testing.T) {
	got := map[types.CardId]bool{}
	for _, p := range Cards() {
		got[p.ID()] = true
	}
	for _, want := range CardIDs {
		if !got[want] {
			t.Errorf("missing provider for %s", want)
		}
	}
}

func TestMountStatus(t *testing.T) {
	fstab := "# comment\n" +
		"UUID=a /                ext4  defaults 0 1\n" +
		"UUID=b /mnt/NAS_SEAG_001 btrfs defaults,nofail 0 0\n" +
		"UUID=c /mnt/NAS_TOSH_RD1 btrfs defaults,nofail 0 0\n" +
		"UUID=d none swap sw 0 0\n" +
		"tmpfs /tmp tmpfs defaults 0 0\n"
	live := "/dev/sda1 /mnt/NAS_TOSH_RD1 btrfs rw 0 0\n" +
		"/dev/sda1 /mnt/NAS_TOSH_RD1/sub btrfs rw 0 0\n" +
		"/dev/sdz1 /mnt/added ext4 rw 0 0\n" +
		"/dev/nvme0n1p2 / ext4 rw 0 0\n" +
		"/dev/nvme0n1p1 /boot/firmware vfat rw 0 0\n" +
		"/dev/loop3 /snap/core24/2125 squashfs ro 0 0\n" +
		"tmpfs /run tmpfs rw 0 0\n" +
		"/dev/sdb1 /mnt/BACKUP btrfs ro 0 0\n" +
		"/dev/sdb1 /mnt/BACKUP-snap btrfs ro 0 0\n"

	cases := []struct {
		path string
		want types.MountStatus
	}{
		{"/mnt/BACKUP", types.MountStatus{Path: "/mnt/BACKUP", Mounted: true, Device: "/dev/sdb1", Fstype: "btrfs"}},
		{"/mnt/NAS_SEAG_001", types.MountStatus{Path: "/mnt/NAS_SEAG_001", Expected: true, UUID: "b"}},
		{"/mnt/NAS_TOSH_RD1", types.MountStatus{Path: "/mnt/NAS_TOSH_RD1", Expected: true, Mounted: true, Device: "/dev/sda1", Fstype: "btrfs", UUID: "c"}},
		{"/mnt/added", types.MountStatus{Path: "/mnt/added", Mounted: true, Device: "/dev/sdz1", Fstype: "ext4"}},
	}
	got := mountStatus(fstab, live)
	if len(got) != len(cases) {
		t.Fatalf("got %d mounts %+v, want %d (root, boot, snap, swap, tmpfs excluded; manual mount listed once)", len(got), got, len(cases))
	}
	for i, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			if got[i] != tc.want {
				t.Fatalf("got %+v, want %+v", got[i], tc.want)
			}
		})
	}
}

func TestLinkLabel(t *testing.T) {
	cases := []struct {
		bus  string
		mbps int
		want string
	}{
		{"usb", 5000, "USB 3.2 Gen 1 (5 Gbps)"},
		{"usb", 480, "USB 2.0 (480 Mbps)"},
		{"usb", 0, "USB"},
		{"nvme", 0, "NVMe"},
		{"scsi", 0, "SCSI"},
		{"", 0, ""},
	}
	for _, tc := range cases {
		if got := linkLabel(tc.bus, tc.mbps); got != tc.want {
			t.Errorf("linkLabel(%q,%d) = %q, want %q", tc.bus, tc.mbps, got, tc.want)
		}
	}
}

func TestIsVirtual(t *testing.T) {
	for name, want := range map[string]bool{"sda": false, "nvme0n1": false, "loop3": true, "ram0": true, "mtdblock0": true, "dm-0": true} {
		if got := isVirtual(name); got != want {
			t.Errorf("isVirtual(%q) = %v, want %v", name, got, want)
		}
	}
}
