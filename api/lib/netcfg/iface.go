// lib/netcfg/iface.go - Cortex's own settings for a physical port that is not
// the LAN (the WAN included): DHCP client or a static address. The file is
// named to sort before netplan's 10-netplan-<port>.network, so networkd
// applies it instead; deleting it hands the port back to netplan (or to
// ifupdown on Debian, see ifupdown.go).
package netcfg

import (
	"fmt"
	"net/netip"
	"strings"
)

// IfacePrefix names a per-port file. It sorts before netplan's files.
const IfacePrefix = "05-cortex-if-"

// IfaceFile is the file holding Cortex's settings for one port.
func IfaceFile(name string) string { return Dir + "/" + IfacePrefix + name + ".network" }

// Iface is a validated port setting. Uplink ports (the one holding the
// default route) take the router's default route; the others never do, so a
// second port cannot steal the internet from the WAN.
type Iface struct {
	Name    string
	DHCP    bool
	Address netip.Prefix // static only
	Gateway netip.Addr   // static only; invalid = none
	DNS     []netip.Addr // dhcp: replaces the router's servers when set
	Uplink  bool
}

// RenderIface is the networkd file for one port.
func RenderIface(c Iface) string {
	var b strings.Builder
	w := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	w("%s", Marker)
	w("[Match]\nName=%s\n", c.Name)
	w("[Network]")
	if c.DHCP {
		w("DHCP=ipv4")
	} else {
		w("Address=%s", c.Address)
	}
	if len(c.DNS) > 0 {
		w("DNS=%s", strings.Join(addrs(c.DNS), " "))
	}
	if c.DHCP {
		w("")
		w("[DHCPv4]")
		// Release tells the router the address is free on reconfigure, and
		// the MAC as client id lets the router keep a reservation for it.
		w("SendRelease=yes")
		w("ClientIdentifier=mac")
		if len(c.DNS) > 0 {
			w("UseDNS=no")
		}
		if !c.Uplink {
			w("UseGateway=no")
		}
	}
	if !c.DHCP && c.Gateway.IsValid() {
		w("")
		w("[Route]")
		w("Gateway=%s", c.Gateway)
	}
	return b.String()
}

// Netmask is the dotted mask of a prefix length.
func Netmask(bits int) string { return maskOf(bits) }

// SetIniKey sets key=value in [section] of an ini-style file (avahi's), or
// comments the key out when value is "". An existing line, commented or not,
// is replaced in place; otherwise the key goes right after the section
// header (which is added at the end when missing). Everything else is kept.
func SetIniKey(text, section, key, value string) string {
	lines := strings.Split(text, "\n")
	want := "#" + key + "="
	if value != "" {
		want = key + "=" + value
	}
	in, head := false, -1
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			in = strings.EqualFold(t, "["+section+"]")
			if in {
				head = i
			}
			continue
		}
		if !in {
			continue
		}
		bare := strings.TrimSpace(strings.TrimLeft(t, "#;"))
		if k, _, ok := strings.Cut(bare, "="); ok && strings.TrimSpace(k) == key {
			if value == "" && strings.HasPrefix(t, "#") {
				return text // already off
			}
			lines[i] = want
			return strings.Join(lines, "\n")
		}
	}
	if value == "" {
		return text
	}
	if head < 0 {
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		return text + "[" + section + "]\n" + want + "\n"
	}
	out := append([]string{}, lines[:head+1]...)
	out = append(out, want)
	return strings.Join(append(out, lines[head+1:]...), "\n")
}

// IniValue reads key in [section]; "" when unset or commented out.
func IniValue(text, section, key string) string {
	in := false
	for _, l := range strings.Split(text, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			in = strings.EqualFold(t, "["+section+"]")
			continue
		}
		if k, v, ok := strings.Cut(t, "="); in && ok && strings.TrimSpace(k) == key {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
