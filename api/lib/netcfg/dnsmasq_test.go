package netcfg

import (
	"net/netip"
	"strings"
	"testing"
)

func TestRenderDnsmasq(t *testing.T) {
	lan := LAN{Iface: "enx1", Address: netip.MustParsePrefix("10.42.0.1/24"), DHCP: true, PoolOffset: 100, PoolSize: 50,
		DNS: []netip.Addr{netip.MustParseAddr("192.168.1.100")},
		Reservations: []Reservation{
			{Name: "Pixel 8", MAC: "02:00:00:00:00:07", IP: netip.MustParseAddr("10.42.0.20")},
			{MAC: "02:00:00:00:00:0a", IP: netip.MustParseAddr("10.42.0.21")},
		}}
	phone := []netip.Addr{netip.MustParseAddr("10.42.0.20")}
	pub := []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("9.9.9.9")}
	cases := []struct {
		given, then string
		d           Dnsmasq
		has, hasNot []string
	}{
		{"local DNS on", "dnsmasq answers on the router address only and forwards to AdGuard",
			Dnsmasq{LAN: lan, LocalDNS: true, Upstream: lan.DNS, LeaseFile: "/var/lib/misc/x.leases"},
			[]string{"interface=enx1\nbind-dynamic", "listen-address=10.42.0.1", "no-resolv", "server=192.168.1.100", "address=/loop-check.cortex.internal/192.0.2.53",
				"dhcp-range=10.42.0.100,10.42.0.149,255.255.255.0,12h", "dhcp-option=option:router,10.42.0.1",
				"dhcp-option=option:dns-server,10.42.0.1", "dhcp-leasefile=/var/lib/misc/x.leases",
				"dhcp-host=02:00:00:00:00:07,10.42.0.20,pixel-8", "dhcp-host=02:00:00:00:00:0a,10.42.0.21\n"},
			[]string{"port=0", "tag:vpn"}},
		{"local DNS off", "DNS is disabled and clients get the upstream server",
			Dnsmasq{LAN: lan, Upstream: lan.DNS, LeaseFile: "/l"},
			[]string{"port=0", "dhcp-option=option:dns-server,192.168.1.100"}, []string{"listen-address", "server="}},
		{"the phone routed through the VPN", "it is tagged and gets public DNS reached through the tunnel",
			Dnsmasq{LAN: lan, LocalDNS: true, Upstream: lan.DNS, LeaseFile: "/l", VPNClients: phone, VPNDNS: pub},
			[]string{"dhcp-host=02:00:00:00:00:07,10.42.0.20,pixel-8,set:vpn", "dhcp-option=tag:vpn,option:dns-server,1.1.1.1,9.9.9.9"},
			[]string{"10.42.0.21,set:vpn"}},
		{"a /29 LAN", "the mask matches",
			Dnsmasq{LAN: LAN{Iface: "enx1", Address: netip.MustParsePrefix("192.168.50.1/29"), DHCP: true, PoolOffset: 2, PoolSize: 4}, LeaseFile: "/l"},
			[]string{"dhcp-range=192.168.50.2,192.168.50.5,255.255.255.248,12h"}, nil},
		{"a one-hour lease", "the range says 1h",
			Dnsmasq{LAN: LAN{Iface: "enx1", Address: netip.MustParsePrefix("10.42.0.1/24"), DHCP: true, PoolOffset: 10, PoolSize: 100, LeaseMinutes: 60}, LeaseFile: "/l"},
			[]string{"dhcp-range=10.42.0.10,10.42.0.109,255.255.255.0,1h"}, nil},
		{"a 15-minute lease", "the range says 15m",
			Dnsmasq{LAN: LAN{Iface: "enx1", Address: netip.MustParsePrefix("10.42.0.1/24"), DHCP: true, PoolOffset: 10, PoolSize: 100, LeaseMinutes: 15}, LeaseFile: "/l"},
			[]string{"dhcp-range=10.42.0.10,10.42.0.109,255.255.255.0,15m"}, nil},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN rendered -> THEN "+c.then, func(t *testing.T) {
			out := RenderDnsmasq(c.d)
			for _, h := range c.has {
				if !strings.Contains(out, h) {
					t.Errorf("missing %q in\n%s", h, out)
				}
			}
			for _, h := range c.hasNot {
				if strings.Contains(out, h) {
					t.Errorf("unexpected %q in\n%s", h, out)
				}
			}
		})
	}
}

func TestParseDnsmasqLeases(t *testing.T) {
	text := "1794800000 02:00:00:00:00:07 10.42.0.101 pixel-8 01:02:00:00:00:00:07\n" +
		"1794800000 02:00:00:00:00:0A 10.42.0.102 * *\n" +
		"duid 00:01:00:01:2c:aa\n"
	got := ParseDnsmasqLeases(text)
	cases := []struct {
		given, then string
		ok          bool
	}{
		{"a lease with a hostname", "it is read", len(got) == 2 && got[0] == Lease{IP: "10.42.0.101", MAC: "02:00:00:00:00:07", Hostname: "pixel-8", Expires: 1794800000}},
		{"a lease without a hostname and an upper-case MAC", "the name is empty and the MAC lowercased", len(got) == 2 && got[1] == Lease{IP: "10.42.0.102", MAC: "02:00:00:00:00:0a", Expires: 1794800000}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN parsed -> THEN "+c.then, func(t *testing.T) {
			if !c.ok {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestNatAndTunnelRules(t *testing.T) {
	gw := netip.MustParseAddr("172.20.0.1")
	nat := NatRules(netip.MustParsePrefix("10.42.0.1/24"), "end1", "", "br-000000000002")
	listing := "-P POSTROUTING ACCEPT\n" +
		`-A POSTROUTING -s 10.42.0.0/24 -o end1 -m comment --comment "cortex-gateway" -j MASQUERADE` + "\n" +
		`-A POSTROUTING -s 10.9.0.0/24 -o end1 -m comment --comment "cortex-gateway" -j MASQUERADE` + "\n" +
		"-A POSTROUTING -s 172.17.0.0/16 ! -o docker0 -j MASQUERADE\n"
	stale := StaleChainRules(listing, "POSTROUTING", nat)
	cases := []struct {
		given, then string
		got, want   string
	}{
		{"the WAN and the Gluetun bridge", "the LAN subnet is masqueraded out of each; an empty name is skipped",
			strings.Join([]string{strings.Join(nat[0], " "), strings.Join(nat[1], " ")}, " | "),
			"-s 10.42.0.0/24 -o end1 -m comment --comment cortex-gateway -j MASQUERADE | -s 10.42.0.0/24 -o br-000000000002 -m comment --comment cortex-gateway -j MASQUERADE"},
		{"an old subnet's rule and Docker's own", "only Cortex's stale rule is removed",
			strings.Join(stale[0], " ") + " #" + string(rune('0'+len(stale))), "-s 10.9.0.0/24 -o end1 -m comment --comment cortex-gateway -j MASQUERADE #1"},
		{"the host's bridge address", "Gluetun forwards it into tun0 and nowhere else, lets replies back and masquerades it",
			GluetunPostRules(gw, "tun0"),
			"iptables -I FORWARD -s 172.20.0.1/32 ! -o tun0 -j DROP\n" +
				"iptables -A FORWARD -s 172.20.0.1/32 -o tun0 -j ACCEPT\n" +
				"iptables -A FORWARD -d 172.20.0.1/32 -i tun0 -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT\n" +
				"iptables -t nat -A POSTROUTING -s 172.20.0.1/32 -o tun0 -j MASQUERADE\n"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN built -> THEN "+c.then, func(t *testing.T) {
			if c.got != c.want {
				t.Fatalf("got\n%s\nwant\n%s", c.got, c.want)
			}
		})
	}
}
