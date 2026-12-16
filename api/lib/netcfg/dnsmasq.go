// lib/netcfg/dnsmasq.go - the dnsmasq DHCP/DNS server Cortex runs on the LAN
// as its own systemd unit, the NAT rules for the WAN, and the rules that let
// a VPN container route LAN clients into its tunnel.
package netcfg

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

// DnsmasqUnitName is Cortex's dnsmasq service. The distribution's dnsmasq
// package (and its system-wide service) is never used.
const DnsmasqUnitName = "cortex-dnsmasq.service"

// DnsmasqPidFile is where Cortex's dnsmasq writes its pid (Type=forking).
const DnsmasqPidFile = "/run/cortex-dnsmasq.pid"

// LoopZone holds names only Cortex's dnsmasq answers, all with LoopAnswer (an
// address reserved for documentation). A DNS server that knows them asks
// this router, so it cannot be the one this router asks.
const LoopZone = "loop-check.cortex.internal"

var LoopAnswer = netip.MustParseAddr("192.0.2.53")

// RenderSysctlForward keeps IPv4 forwarding on across reboots while the LAN
// shares the internet (Docker turns it on too, so it is never turned off).
func RenderSysctlForward() string { return Marker + "\nnet.ipv4.ip_forward=1\n" }

// Dnsmasq is the rendered server. LocalDNS answers DNS on the router address
// (forwarding to Upstream); off, DNS is port 0 and clients get Upstream
// directly. VPNClients are reserved clients routed through the VPN: they get
// VPNDNS instead, so their lookups leave through the tunnel too.
type Dnsmasq struct {
	LAN        LAN
	LocalDNS   bool
	Upstream   []netip.Addr
	LeaseFile  string
	VPNClients []netip.Addr
	VPNDNS     []netip.Addr
}

// RenderDnsmasq is the config file. bind-dynamic keeps dnsmasq to the LAN's
// addresses only, so it never takes port 53 from the DNS container on the
// WAN address or from systemd-resolved on 127.0.0.53, and it copes with the
// adapter appearing after it started.
func RenderDnsmasq(d Dnsmasq) string {
	var b strings.Builder
	w := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	l := d.LAN
	router := l.Address.Addr()
	w("%s", Marker)
	w("interface=%s", l.Iface)
	w("bind-dynamic")
	w("except-interface=lo")
	w("no-hosts")
	if d.LocalDNS {
		w("listen-address=%s", router)
		w("no-resolv")
		for _, u := range d.Upstream {
			w("server=%s", u)
		}
		w("domain-needed")
		w("bogus-priv")
		w("domain=lan")
		w("local=/lan/")
		w("expand-hosts")
		w("cache-size=1000")
		w("address=/%s/%s", LoopZone, LoopAnswer)
	} else {
		w("port=0")
	}
	if l.DHCP {
		pfx := l.Address.Masked()
		first := NthHost(pfx, l.PoolOffset)
		last := NthHost(pfx, l.PoolOffset+l.PoolSize-1)
		mask := netip.MustParseAddr(maskOf(pfx.Bits()))
		w("dhcp-authoritative")
		w("dhcp-leasefile=%s", d.LeaseFile)
		w("dhcp-range=%s,%s,%s,%s", first, last, mask, leaseSpan(l.Lease()))
		w("dhcp-option=option:router,%s", router)
		dns := []string{router.String()}
		if !d.LocalDNS {
			dns = addrs(d.Upstream)
		}
		w("dhcp-option=option:dns-server,%s", strings.Join(dns, ","))
		vpn := map[netip.Addr]bool{}
		for _, a := range d.VPNClients {
			vpn[a] = true
		}
		for _, r := range l.Reservations {
			tag := ""
			if vpn[r.IP] && len(d.VPNDNS) > 0 {
				tag = ",set:vpn"
			}
			if name := hostLabel(r.Name); name != "" {
				w("dhcp-host=%s,%s,%s%s", r.MAC, r.IP, name, tag)
			} else {
				w("dhcp-host=%s,%s%s", r.MAC, r.IP, tag)
			}
		}
		if len(d.VPNClients) > 0 && len(d.VPNDNS) > 0 {
			w("dhcp-option=tag:vpn,option:dns-server,%s", strings.Join(addrs(d.VPNDNS), ","))
		}
	}
	return b.String()
}

// RenderDnsmasqUnit is the service that runs dnsmasq with Cortex's file.
//
// Type=forking: dnsmasq forks only once its sockets are bound, so a port held
// by another server (the dnsmasq package's dnsmasq.service, systemd-resolved)
// fails `systemctl restart` instead of passing and dying a moment later.
func RenderDnsmasqUnit(conf string) string {
	return Marker + "\n" + `[Unit]
Description=Cortex LAN DHCP and DNS (dnsmasq)
After=network.target systemd-networkd.service
Wants=network.target

[Service]
Type=forking
PIDFile=` + DnsmasqPidFile + `
ExecStartPre=/usr/sbin/dnsmasq --test --conf-file=` + conf + `
ExecStart=/usr/sbin/dnsmasq --conf-file=` + conf + ` --pid-file=` + DnsmasqPidFile + `
ExecReload=/bin/kill -HUP $MAINPID
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
`
}

// leaseSpan is a lease time as dnsmasq writes it: whole hours as "12h",
// anything else in minutes ("15m").
func leaseSpan(min int) string {
	if min%60 == 0 {
		return strconv.Itoa(min/60) + "h"
	}
	return strconv.Itoa(min) + "m"
}

// ParseDnsmasqLeases reads dnsmasq's lease file: one lease per line,
// "expiry mac ip hostname client-id", with "*" for an unknown hostname.
func ParseDnsmasqLeases(text string) []Lease {
	var out []Lease
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		if _, err := netip.ParseAddr(f[2]); err != nil {
			continue
		}
		mac, ok := NormalizeMAC(f[1])
		if !ok {
			continue
		}
		host := f[3]
		if host == "*" {
			host = ""
		}
		exp, _ := strconv.ParseInt(f[0], 10, 64)
		out = append(out, Lease{IP: f[2], MAC: mac, Hostname: host, Expires: exp})
	}
	return out
}

// hostLabel turns a reservation name into a DNS label, or "".
func hostLabel(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == ' ' || r == '_' || r == '.':
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 63 {
		out = out[:63]
	}
	return out
}

func addrs(a []netip.Addr) []string {
	out := make([]string, len(a))
	for i, x := range a {
		out[i] = x.String()
	}
	return out
}

func maskOf(bits int) string {
	m := uint32(0xffffffff) << (32 - bits)
	return fmt.Sprintf("%d.%d.%d.%d", m>>24, m>>16&0xff, m>>8&0xff, m&0xff)
}

// NatRules are the nat POSTROUTING rules: LAN traffic leaving through each
// interface in outs (the WAN, and each VPN) takes that interface's
// address.
func NatRules(subnet netip.Prefix, outs ...string) [][]string {
	var r [][]string
	for _, o := range outs {
		if o == "" {
			continue
		}
		r = append(r, []string{"-s", subnet.Masked().String(), "-o", o, "-m", "comment", "--comment", FwComment, "-j", "MASQUERADE"})
	}
	return r
}

// StaleChainRules turns the `iptables -S` lines of chain tagged FwComment that are not in keep, as delete argv tails.
func StaleChainRules(listing, chain string, keep [][]string) [][]string {
	want := map[string]bool{}
	for _, k := range keep {
		want[strings.Join(k, " ")] = true
	}
	var del [][]string
	for _, line := range strings.Split(listing, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || f[0] != "-A" || f[1] != chain || !strings.Contains(line, FwComment) {
			continue
		}
		spec := unquote(f[2:])
		if want[strings.Join(spec, " ")] {
			continue
		}
		del = append(del, spec)
	}
	return del
}

// TunnelRule is one rule inside a VPN container: table, chain, spec. First
// puts it at the top of its chain.
type TunnelRule struct {
	Table, Chain string
	Spec         []string
	First        bool
}

// TunnelRules let a VPN container route what the host sends it (masqueraded
// to the host's address on that bridge, hostAddr) into its tunnel, and the
// replies back. Gluetun's FORWARD policy is DROP and it masquerades nothing
// by default. A container that forwards everything would send the same
// traffic out of its own network while the tunnel is down, so anything but
// the tunnel is dropped.
func TunnelRules(hostAddr netip.Addr, tunnel string) []TunnelRule {
	h := hostAddr.String() + "/32"
	return []TunnelRule{
		{"filter", "FORWARD", []string{"-s", h, "!", "-o", tunnel, "-j", "DROP"}, true},
		{"filter", "FORWARD", []string{"-s", h, "-o", tunnel, "-j", "ACCEPT"}, false},
		{"filter", "FORWARD", []string{"-d", h, "-i", tunnel, "-m", "conntrack", "--ctstate", "RELATED,ESTABLISHED", "-j", "ACCEPT"}, false},
		{"nat", "POSTROUTING", []string{"-s", h, "-o", tunnel, "-j", "MASQUERADE"}, false},
	}
}

// GluetunPostRules is the same as Gluetun's post-rules file, which Gluetun
// replays after every firewall rebuild when it is mounted at
// /iptables/post-rules.txt.
func GluetunPostRules(hostAddr netip.Addr, tunnel string) string {
	var b strings.Builder
	for _, r := range TunnelRules(hostAddr, tunnel) {
		t, op := "", "-A"
		if r.Table != "filter" {
			t = "-t " + r.Table + " "
		}
		if r.First {
			op = "-I"
		}
		fmt.Fprintf(&b, "iptables %s%s %s %s\n", t, op, r.Chain, strings.Join(r.Spec, " "))
	}
	return b.String()
}
