package buslink

import "testing"

func TestPCIe(t *testing.T) {
	cases := []struct {
		given, then     string
		p               PCIe
		std, speed, max string
		slower          bool
	}{
		{"a 3.0 x1 card at full speed", "it names 3.0 x1 and is not slower", PCIe{"8.0 GT/s PCIe", "1", "8.0 GT/s PCIe", "1"}, "PCIe 3.0 x1", "8.0 GT/s x1", "PCIe 3.0 x1 (8.0 GT/s)", false},
		{"a 3.0 x4 card in a 2.0 x1 slot", "it is slower", PCIe{"5.0 GT/s PCIe", "1", "8.0 GT/s PCIe", "4"}, "PCIe 2.0 x1", "5.0 GT/s x1", "PCIe 3.0 x4 (8.0 GT/s)", true},
		{"a x4 card in a x1 slot at the same rate", "the width alone makes it slower", PCIe{"8.0 GT/s PCIe", "1", "8.0 GT/s PCIe", "4"}, "PCIe 3.0 x1", "8.0 GT/s x1", "PCIe 3.0 x4 (8.0 GT/s)", true},
		{"unknown values", "everything is empty", PCIe{"Unknown", "", "", ""}, "", "", "", false},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN named -> THEN "+c.then, func(t *testing.T) {
			if c.p.Standard() != c.std || c.p.Speed() != c.speed || c.p.MaxStandard() != c.max || c.p.Slower() != c.slower {
				t.Fatalf("got %q %q %q %v", c.p.Standard(), c.p.Speed(), c.p.MaxStandard(), c.p.Slower())
			}
		})
	}
}

func TestUSB(t *testing.T) {
	cases := []struct {
		given, then   string
		version, mbps string
		std           string
		slower        bool
	}{
		{"a USB 3 adapter at 5000 Mbps", "Gen 1, not slower", " 3.20", "5000", "USB 3.2 Gen 1", false},
		{"a USB 3 adapter at 480 Mbps", "USB 2.0 speed, slower", "3.00", "480", "USB 2.0 High Speed", true},
		{"a USB 2 adapter at 480 Mbps", "not slower", "2.00", "480", "USB 2.0 High Speed", false},
		{"no speed", "empty", "3.00", "", "", false},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN named -> THEN "+c.then, func(t *testing.T) {
			if USBStandard(c.mbps) != c.std || USBSlower(c.version, c.mbps) != c.slower {
				t.Fatalf("got %q %v", USBStandard(c.mbps), USBSlower(c.version, c.mbps))
			}
		})
	}
}
