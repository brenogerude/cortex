// lib/buslink - pure helpers that name a device's bus link from the values
// sysfs exposes: PCIe transfer rates and widths, USB speeds and bcdUSB. The
// Disks page and the Network page both use them. No I/O here.
package buslink

import (
	"fmt"
	"strconv"
	"strings"
)

// GTs takes the number off a sysfs PCIe link speed ("5.0 GT/s PCIe" -> "5.0").
func GTs(s string) string {
	f := strings.Fields(s)
	if len(f) == 0 {
		return ""
	}
	if _, err := strconv.ParseFloat(f[0], 64); err != nil {
		return ""
	}
	return f[0]
}

// PCIeGen maps a per-lane transfer rate in GT/s to its PCIe generation.
func PCIeGen(rate string) string {
	switch rate {
	case "2.5":
		return "1.0"
	case "5.0", "5":
		return "2.0"
	case "8.0", "8":
		return "3.0"
	case "16.0", "16":
		return "4.0"
	case "32.0", "32":
		return "5.0"
	case "64.0", "64":
		return "6.0"
	}
	return ""
}

// PCIe is a PCIe link as sysfs reports it: the raw current_link_speed,
// current_link_width, max_link_speed and max_link_width values.
type PCIe struct{ Cur, CurWidth, Max, MaxWidth string }

// Standard names the negotiated link ("PCIe 3.0 x1"), "" when unknown.
func (p PCIe) Standard() string {
	if g := PCIeGen(GTs(p.Cur)); g != "" && p.CurWidth != "" {
		return fmt.Sprintf("PCIe %s x%s", g, p.CurWidth)
	}
	return ""
}

// Speed is the negotiated rate per lane and the width ("8.0 GT/s x1").
func (p PCIe) Speed() string {
	if c := GTs(p.Cur); c != "" && p.CurWidth != "" {
		return fmt.Sprintf("%s GT/s x%s", c, p.CurWidth)
	}
	return ""
}

// MaxStandard is what the device itself supports ("PCIe 3.0 x4 (8.0 GT/s)").
func (p PCIe) MaxStandard() string {
	m := GTs(p.Max)
	if g := PCIeGen(m); g != "" && p.MaxWidth != "" {
		return fmt.Sprintf("PCIe %s x%s (%s GT/s)", g, p.MaxWidth, m)
	}
	return ""
}

// Slower says whether the link trained below what the device supports, in
// rate or in width (a x4 card in a x1 slot, a 3.0 card on a 2.0 port).
func (p PCIe) Slower() bool {
	c, m := num(GTs(p.Cur)), num(GTs(p.Max))
	cw, mw := num(p.CurWidth), num(p.MaxWidth)
	return (c > 0 && m > 0 && c < m) || (cw > 0 && mw > 0 && cw < mw)
}

// USBStandard names the USB signalling mode for a sysfs speed in Mbps.
func USBStandard(mbps string) string {
	switch mbps {
	case "1.5":
		return "USB 1.0 Low Speed"
	case "12":
		return "USB 1.1 Full Speed"
	case "480":
		return "USB 2.0 High Speed"
	case "5000":
		return "USB 3.2 Gen 1"
	case "10000":
		return "USB 3.2 Gen 2"
	case "20000":
		return "USB 3.2 Gen 2x2"
	}
	if mbps != "" {
		return "USB"
	}
	return ""
}

// USBSlower says whether a USB 3 device (bcdUSB 3.00 or later) runs at a
// USB 2 speed or lower: a USB 2 port, hub or cable in the way.
func USBSlower(version, mbps string) bool {
	v, s := num(strings.TrimSpace(version)), num(mbps)
	return v >= 3 && s > 0 && s <= 480
}

func num(s string) float64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return f
}
