package provider

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBusFromPath(t *testing.T) {
	cases := map[string]string{
		"/sys/devices/platform/fc800000.usb/usb3/3-1/3-1:1.0/host0/target0:0:0/0:0:0:0/block/sda": "usb",
		"/sys/devices/platform/fe190000.pcie/pci0004:40/0004:41:00.0/nvme/nvme0/nvme0n1":          "nvme",
		"/sys/devices/pci0000:00/0000:00:1f.2/ata1/host0/target0:0:0/0:0:0:0/block/sdb":           "sata",
		"/sys/devices/platform/scsi/host0/block/sdc":                                              "scsi",
		"": "",
	}
	for in, want := range cases {
		if got := busFromPath(in); got != want {
			t.Errorf("busFromPath(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestReadDiskUSB builds a fake sysfs tree for a USB-attached partition and
// checks the whole Disk is assembled: parent, bus, rotational, size, and the
// USB link speed/version walked out of the ancestry.
func TestReadDiskUSB(t *testing.T) {
	root := t.TempDir()
	// Real device tree: .../usb3/3-1 holds speed+version; the disk hangs deeper.
	usbNode := filepath.Join(root, "devices", "usb3", "3-1")
	diskReal := filepath.Join(usbNode, "3-1:1.0", "host0", "block", "sda")
	partReal := filepath.Join(diskReal, "sda1")
	mustMkdir(t, partReal)
	mustWrite(t, filepath.Join(usbNode, "speed"), "480\n")
	mustWrite(t, filepath.Join(usbNode, "version"), " 2.10\n")
	mustWrite(t, filepath.Join(diskReal, "queue", "rotational"), "1\n")
	mustWrite(t, filepath.Join(diskReal, "size"), "9767541168\n")

	// /sys/class/block/{sda,sda1} symlink into the device tree; sda1 has the
	// `partition` marker that flags it as a partition.
	class := filepath.Join(root, "class", "block")
	mustMkdir(t, class)
	mustSymlink(t, diskReal, filepath.Join(class, "sda"))
	mustSymlink(t, partReal, filepath.Join(class, "sda1"))
	mustWrite(t, filepath.Join(partReal, "partition"), "1\n")

	old := sysBlock
	sysBlock = class
	defer func() { sysBlock = old }()

	d, ok := readDisk("sda1")
	if !ok {
		t.Fatal("readDisk returned ok=false")
	}
	if d.Device != "sda1" || d.Parent != "sda" {
		t.Errorf("device/parent = %q/%q", d.Device, d.Parent)
	}
	if d.Bus != "usb" {
		t.Errorf("bus = %q, want usb", d.Bus)
	}
	if d.LinkMbps != 480 || d.USBVersion != "2.10" {
		t.Errorf("link = %d/%q, want 480/2.10", d.LinkMbps, d.USBVersion)
	}
	if !d.Rotational {
		t.Error("rotational = false, want true")
	}
	if d.SizeBytes != 9767541168*512 {
		t.Errorf("size = %d", d.SizeBytes)
	}
}

func mustMkdir(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
}

func mustWrite(t *testing.T, p, s string) {
	t.Helper()
	mustMkdir(t, filepath.Dir(p))
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}
