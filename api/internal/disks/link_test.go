// internal/disks/link_test.go - link facts from sysfs fixture trees shaped
// like the NAS (probed 2026-11-14), plus an eMMC tree the NAS does not have.
package disks

import (
	"os"
	"path/filepath"
	"testing"

	"cortex/api/internal/types"
)

// fixture writes files (path -> content) under root and links
// root/class/block/<kernel> to root/<devPath>, like /sys/class/block.
func fixture(t *testing.T, kernel, devPath string, files map[string]string, links map[string]string) {
	t.Helper()
	root := t.TempDir()
	for p, c := range files {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, devPath), 0o755); err != nil {
		t.Fatal(err)
	}
	for l, target := range links {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, l)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(root, target), filepath.Join(root, l)); err != nil {
			t.Fatal(err)
		}
	}
	cb := filepath.Join(root, "class", "block")
	os.MkdirAll(cb, 0o755)
	if err := os.Symlink(filepath.Join(root, devPath), filepath.Join(cb, kernel)); err != nil {
		t.Fatal(err)
	}
	oldC, oldD := sysClassBlock, debugfsRoot
	sysClassBlock, debugfsRoot = cb, filepath.Join(root, "debug")
	t.Cleanup(func() { sysClassBlock, debugfsRoot = oldC, oldD })
}

func TestReadLinkPCIe(t *testing.T) {
	fn := "devices/platform/fe190000.pcie/pci0004:40/0004:40:00.0/0004:41:00.0"
	fixture(t, "nvme0n1", fn+"/nvme/nvme0/nvme0n1", map[string]string{
		fn + "/current_link_speed": "5.0 GT/s PCIe\n",
		fn + "/current_link_width": "1\n",
		fn + "/max_link_speed":     "8.0 GT/s PCIe\n",
		fn + "/max_link_width":     "4\n",
	}, nil)
	want := types.DiskLink{Transport: "PCIe", Driver: "nvme", Standard: "PCIe 2.0 x1",
		Speed: "5.0 GT/s x1", MaxSpeed: "PCIe 3.0 x4 (8.0 GT/s)"}
	if got := readLink("nvme0n1"); got != want {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestReadLinkUSB(t *testing.T) {
	usb := "devices/platform/usbdrd3_0/fc000000.usb/xhci-hcd.11.auto/usb8/8-1/8-1.1"
	iface := usb + "/8-1.1:1.0"
	fixture(t, "sdb", iface+"/host1/target1:0:0/1:0:0:0/block/sdb", map[string]string{
		usb + "/idVendor":     "2109\n",
		usb + "/idProduct":    "0715\n",
		usb + "/manufacturer": "VIA Labs,Inc.\n",
		usb + "/product":      "USB3.1 SATA Bridge\n",
		usb + "/speed":        "5000\n",
		usb + "/version":      " 3.10\n",
		// the hub above also has idVendor/speed; the walk must stop at the bridge
		"devices/platform/usbdrd3_0/fc000000.usb/xhci-hcd.11.auto/usb8/8-1/idVendor": "2109\n",
		"devices/platform/usbdrd3_0/fc000000.usb/xhci-hcd.11.auto/usb8/8-1/speed":    "5000\n",
		"bus/usb/drivers/usb-storage/.keep":                                          "",
	}, map[string]string{iface + "/driver": "bus/usb/drivers/usb-storage"})
	want := types.DiskLink{Transport: "USB", Bridge: "VIA Labs,Inc. USB3.1 SATA Bridge", BridgeID: "2109:0715", USBPort: "8-1.1",
		USBVersion: "3.10", Standard: "USB 3.2 Gen 1", Speed: "5000 Mbps", Driver: "usb-storage"}
	if got := readLink("sdb"); got != want {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestReadLinkMMC(t *testing.T) {
	card := "devices/platform/fe2e0000.mmc/mmc_host/mmc0/mmc0:0001"
	fixture(t, "mmcblk0", card+"/block/mmcblk0", map[string]string{
		card + "/type":   "MMC\n",
		card + "/rev":    "0x8\n",
		"debug/mmc0/ios": "clock:\t\t200000000 Hz\nactual clock:\t200000000 Hz\ntiming spec:\t10 (mmc HS400 enhanced strobe)\n",
	}, nil)
	want := types.DiskLink{Transport: "eMMC", Driver: "mmcblk", Standard: "eMMC 5.1", Mode: "HS400 enhanced strobe", Speed: "200 MHz"}
	if got := readLink("mmcblk0"); got != want {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestMMCIOS(t *testing.T) {
	cases := []struct{ in, mode, clock string }{
		{"timing spec:\t9 (mmc HS200)\nactual clock:\t200000000 Hz\n", "HS200", "200 MHz"},
		{"timing spec:\t2 (sd high-speed)\nactual clock:\t50000000 Hz\n", "high-speed", "50 MHz"},
		{"", "", ""},
	}
	for _, c := range cases {
		if m, cl := mmcIOS(c.in); m != c.mode || cl != c.clock {
			t.Errorf("mmcIOS(%q) = %q,%q want %q,%q", c.in, m, cl, c.mode, c.clock)
		}
	}
}

func TestReadLinkMissing(t *testing.T) {
	old := sysClassBlock
	sysClassBlock = t.TempDir()
	t.Cleanup(func() { sysClassBlock = old })
	if got := readLink("sdz"); got != (types.DiskLink{}) {
		t.Fatalf("unknown device must give an empty link, got %+v", got)
	}
}
