package gateway

import (
	"os"
	"path/filepath"
	"testing"

	"cortex/api/internal/types"
)

func TestBusOf(t *testing.T) {
	type dev struct {
		path  string // under the fake /sys/devices
		attrs map[string]string
	}
	cases := []struct {
		given, then string
		dev         dev
		usbAt       string // USB device dir above the interface, "" for none
		usb         map[string]string
		want        types.NetBus
	}{
		{"a PCIe 3.0 x1 card at full speed", "it names the link and is not slower",
			dev{"pci0000:00/0000:00:1c.0/0000:01:00.0", map[string]string{"current_link_speed": "8.0 GT/s PCIe", "current_link_width": "1", "max_link_speed": "8.0 GT/s PCIe", "max_link_width": "1"}}, "", nil,
			types.NetBus{Bus: "PCIe", Standard: "PCIe 3.0 x1", Speed: "8.0 GT/s x1", Max: "PCIe 3.0 x1 (8.0 GT/s)", Driver: "igc", Slot: "0000:01:00.0"}},
		{"a PCIe 3.0 x4 card in a 2.0 x1 slot", "it is flagged slower",
			dev{"pci0000:00/0000:00:1c.4/0000:02:00.0", map[string]string{"current_link_speed": "5.0 GT/s PCIe", "current_link_width": "1", "max_link_speed": "8.0 GT/s PCIe", "max_link_width": "4"}}, "", nil,
			types.NetBus{Bus: "PCIe", Standard: "PCIe 2.0 x1", Speed: "5.0 GT/s x1", Max: "PCIe 3.0 x4 (8.0 GT/s)", Driver: "igc", Slot: "0000:02:00.0", Slower: true}},
		{"a port built into the chipset (no link attributes)", "it reads as PCI, built in",
			dev{"pci0000:00/0000:00:1f.6", nil}, "", nil,
			types.NetBus{Bus: "PCI", Standard: "Built into the chipset", Driver: "igc", Slot: "0000:00:1f.6"}},
		{"a USB 3 adapter on a USB 2 port", "it is USB 2.0 speed and flagged slower",
			dev{"pci0000:00/0000:00:14.0/usb2/2-5/2-5:1.0", nil}, "pci0000:00/0000:00:14.0/usb2/2-5", map[string]string{"idVendor": "0bda", "speed": "480", "version": " 3.20"},
			types.NetBus{Bus: "USB", Standard: "USB 2.0 High Speed", Speed: "480 Mbps", Max: "USB 3.20", Driver: "igc", Slot: "2-5", Slower: true}},
		{"a SoC Ethernet port", "it reads as SoC",
			dev{"platform/fe1c0000.ethernet", nil}, "", nil,
			types.NetBus{Bus: "SoC", Standard: "Built into the SoC", Driver: "igc"}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN the page loads -> THEN "+c.then, func(t *testing.T) {
			root := t.TempDir()
			devs, sysNet, drv := filepath.Join(root, "devices"), filepath.Join(root, "class", "net"), filepath.Join(root, "bus", "drivers", "igc")
			d := filepath.Join(devs, c.dev.path)
			for _, dir := range []string{d, sysNet, drv} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for f, v := range c.dev.attrs {
				_ = os.WriteFile(filepath.Join(d, f), []byte(v+"\n"), 0o644)
			}
			for f, v := range c.usb {
				_ = os.WriteFile(filepath.Join(devs, c.usbAt, f), []byte(v+"\n"), 0o644)
			}
			_ = os.Symlink(drv, filepath.Join(d, "driver"))
			_ = os.MkdirAll(filepath.Join(sysNet, "eth0"), 0o755)
			_ = os.Symlink(d, filepath.Join(sysNet, "eth0", "device"))
			s := New(Deps{SysNet: sysNet, NetDir: filepath.Join(root, "net"), StateFile: filepath.Join(root, "gw.json")})
			got := s.busOf("eth0")
			if got == nil || *got != c.want {
				t.Fatalf("got %+v\nwant %+v", got, c.want)
			}
		})
	}
	t.Run("GIVEN a virtual link (no device): WHEN the page loads -> THEN there is no bus", func(t *testing.T) {
		s := New(Deps{SysNet: t.TempDir(), NetDir: t.TempDir(), StateFile: filepath.Join(t.TempDir(), "gw.json")})
		if b := s.busOf("docker0"); b != nil {
			t.Fatalf("got %+v", b)
		}
	})
}
