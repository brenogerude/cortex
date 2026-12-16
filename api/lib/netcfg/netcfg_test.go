package netcfg

import (
	"net/netip"
	"strings"
	"testing"
)

// Real `ip -j -d addr show end1` from the NAS (trimmed).
const nasEnd1 = `[{"ifindex":2,"ifname":"end1","flags":["BROADCAST","MULTICAST","UP","LOWER_UP"],"operstate":"UP","link_type":"ether","address":"02:00:00:00:00:01","parentbus":"platform","parentdev":"fe1c0000.ethernet","addr_info":[{"family":"inet","local":"192.168.1.100","prefixlen":24},{"family":"inet6","local":"fe80::207e:c5ff:feb9:47ab","prefixlen":64}]},
{"ifindex":5,"ifname":"docker0","flags":["BROADCAST","MULTICAST","UP","LOWER_UP"],"operstate":"UP","link_type":"ether","address":"02:00:00:00:00:02","linkinfo":{"info_kind":"bridge"},"addr_info":[{"family":"inet","local":"172.17.0.1","prefixlen":16}]}]`

const key = "yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk="
const key2 = "xTIBA5rboUvnH4htodjb6e697QjLERt1NAB4mZqp8Dg="

func TestParseAddrs(t *testing.T) {
	ls, err := ParseAddrs("warning: something\n" + nasEnd1)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		given, when, then string
		got, want         any
	}{
		{"the NAS's end1", "parsed", "it is up with carrier on the platform bus", [3]any{ls[0].Up, ls[0].Carrier, ls[0].Bus}, [3]any{true, true, "platform"}},
		{"the NAS's end1", "parsed", "only the IPv4 address is kept", len(ls[0].Addrs), 1},
		{"the NAS's end1", "parsed", "the address keeps its host bits", ls[0].Addrs[0].String(), "192.168.1.100/24"},
		{"docker0", "parsed", "its kind is bridge", ls[1].Kind, "bridge"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			if c.got != c.want {
				t.Fatalf("got %v want %v", c.got, c.want)
			}
		})
	}
}

func TestParseLinkStatus(t *testing.T) {
	cases := []struct {
		given, then string
		in          string
		file        string
		leases      []Lease
	}{
		{"the NAS's netplan link", "the network file is read and there are no leases",
			`{"Name":"end1","NetworkFile":"/run/systemd/network/10-netplan-end1.network"}`,
			"/run/systemd/network/10-netplan-end1.network", nil},
		{"a LAN with two leases", "byte-array addresses and client ids become an IP and a MAC",
			`{"NetworkFile":"/etc/systemd/network/70-cortex-lan.network","DHCPServer":{"Leases":[{"ClientId":[1,2,0,0,0,0,7],"Address":[10,42,0,101],"Hostname":"pixel","ExpirationUSec":5},{"ClientId":[255,1],"Address":[10,42,0,102]}]}}`,
			"/etc/systemd/network/70-cortex-lan.network",
			[]Lease{{IP: "10.42.0.101", MAC: "02:00:00:00:00:07", Hostname: "pixel", ExpiresUSec: 5}, {IP: "10.42.0.102"}}},
		{"garbage", "the zero value comes back", "nope", "", nil},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN parsed -> THEN "+c.then, func(t *testing.T) {
			st := ParseLinkStatus(c.in)
			if st.NetworkFile != c.file || len(st.Leases) != len(c.leases) {
				t.Fatalf("got %+v", st)
			}
			for i := range c.leases {
				if st.Leases[i] != c.leases[i] {
					t.Fatalf("lease %d: got %+v want %+v", i, st.Leases[i], c.leases[i])
				}
			}
		})
	}
}

func TestParseWireGuard(t *testing.T) {
	good := "[Interface]\nPrivateKey = " + key + "\nAddress = 10.64.1.2/32, fc00:bbbb::2/128\nDNS = 10.64.0.1\n\n[Peer]\nPublicKey = " + key2 + "\nAllowedIPs = 0.0.0.0/0, ::/0\nEndpoint = vpn.example.net:51820\n"
	cases := []struct {
		given, then string
		in          string
		err         string
		check       func(VPN) bool
	}{
		{"a provider config", "the IPv4 address, peer and default keepalive are kept", good, "",
			func(v VPN) bool {
				return v.Address.String() == "10.64.1.2/32" && v.Endpoint == "vpn.example.net:51820" && v.Keepalive == 25 && v.PublicKey == key2
			}},
		{"a bare address", "it becomes a /32", strings.Replace(good, "10.64.1.2/32, fc00:bbbb::2/128", "10.64.1.2", 1), "",
			func(v VPN) bool { return v.Address.String() == "10.64.1.2/32" }},
		{"no peer", "it is refused", "[Interface]\nPrivateKey = " + key + "\nAddress = 10.64.1.2/32\n", "no [Peer]", nil},
		{"two peers", "it is refused", good + "[Peer]\nPublicKey = " + key2 + "\nEndpoint = a:1\n", "only one", nil},
		{"a short private key", "the field is named, the key is not echoed", strings.Replace(good, key, "abc", 1), "PrivateKey is missing", nil},
		{"no IPv4 address", "it is refused", strings.Replace(good, "10.64.1.2/32, ", "", 1), "needs an IPv4", nil},
		{"an endpoint without a port", "it is refused", strings.Replace(good, ":51820", "", 1), "host:port", nil},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN parsed -> THEN "+c.then, func(t *testing.T) {
			v, err := ParseWireGuard(c.in)
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) || strings.Contains(err.Error(), key) {
					t.Fatalf("err = %v, want %q", err, c.err)
				}
				return
			}
			if err != nil || !c.check(v) {
				t.Fatalf("got %+v, %v", v, err)
			}
		})
	}
}

func TestRenderLAN(t *testing.T) {
	lan := LAN{Iface: "enx1", Address: netip.MustParsePrefix("10.42.0.1/24"), DHCP: true, PoolOffset: 100, PoolSize: 50,
		DNS:          []netip.Addr{netip.MustParseAddr("192.168.1.100")},
		Reservations: []Reservation{{MAC: "02:00:00:00:00:07", IP: netip.MustParseAddr("10.42.0.20")}}}
	phone := []ClientRoute{{Addr: netip.MustParseAddr("10.42.0.20"), Table: 51820}}
	tv := ClientRoute{Addr: netip.MustParseAddr("10.42.0.21"), Table: 51822}
	wan := ClientRoute{Addr: netip.MustParseAddr("10.42.0.22"), Table: MainTable}
	cases := []struct {
		given, then string
		lan         LAN
		r           Routing
		has, hasNot []string
	}{
		{"a LAN with DHCP and no VPN", "it forwards and serves the pool with the reservation; NAT is left to iptables",
			lan, Routing{},
			[]string{"Name=enx1", "Address=10.42.0.1/24", "IPForward=ipv4", "DHCPServer=yes", "PoolOffset=100", "PoolSize=50", "DNS=192.168.1.100", "MACAddress=02:00:00:00:00:07", "Address=10.42.0.20", "DefaultLeaseTimeSec=43200"},
			[]string{"RoutingPolicyRule", "Type=unreachable", "IPMasquerade"}},
		{"a one-hour DHCP lease", "networkd hands out one-hour leases",
			LAN{Iface: "enx1", Address: lan.Address, DHCP: true, PoolOffset: 100, PoolSize: 50, LeaseMinutes: 60}, Routing{},
			[]string{"DefaultLeaseTimeSec=3600", "MaxLeaseTimeSec=3600"}, nil},
		{"DHCP handed to dnsmasq", "networkd only addresses and forwards",
			LAN{Iface: "enx1", Address: lan.Address, DHCP: true, ExternalDHCP: true, PoolOffset: 100, PoolSize: 50}, Routing{},
			[]string{"Address=10.42.0.1/24", "IPForward=ipv4"}, []string{"DHCPServer"}},
		{"the VPN on with one client", "main is consulted without its default, then the client goes to the tunnel table",
			lan, Routing{Tables: []VPNRoute{{Table: 51820}}, Clients: phone},
			[]string{"Table=main\nSuppressPrefixLength=0\nPriority=10000", "From=10.42.0.20/32\nTable=51820\nPriority=10001"},
			[]string{"Type=unreachable"}},
		{"the kill switch on", "an unreachable default backs the tunnel table",
			lan, Routing{Tables: []VPNRoute{{Table: 51820, KillSwitch: true}}, Clients: phone},
			[]string{"Type=unreachable\nDestination=0.0.0.0/0\nTable=51820\nMetric=65535"}, nil},
		{"the VPN on but no clients", "no rule is written",
			lan, Routing{Tables: []VPNRoute{{Table: 51820, KillSwitch: true}}}, nil, []string{"RoutingPolicyRule", "Type=unreachable"}},
		{"two VPNs with a device each", "each device goes to its own table",
			lan, Routing{Tables: []VPNRoute{{Table: 51820}, {Table: 51822, KillSwitch: true}}, Clients: append(phone[:1:1], tv)},
			[]string{"From=10.42.0.20/32\nTable=51820\nPriority=10001", "From=10.42.0.21/32\nTable=51822\nPriority=10002", "Type=unreachable\nDestination=0.0.0.0/0\nTable=51822"},
			[]string{"Destination=0.0.0.0/0\nTable=51820"}},
		{"the whole LAN through a VPN and one device kept on the WAN", "the device is matched first, then what comes in from the LAN",
			lan, Routing{Tables: []VPNRoute{{Table: 51820, KillSwitch: true}}, Clients: []ClientRoute{wan}, LANTable: 51820},
			[]string{"From=10.42.0.22/32\nTable=main\nPriority=10001", "From=10.42.0.0/24\nIncomingInterface=enx1\nTable=51820\nPriority=10002", "Type=unreachable"}, nil},
		{"a device kept on the WAN while the LAN uses it too", "no rule is written",
			lan, Routing{Tables: []VPNRoute{{Table: 51820}}, Clients: []ClientRoute{wan}}, nil, []string{"RoutingPolicyRule"}},
		{"DHCP off", "no server section is written",
			LAN{Iface: "enx1", Address: lan.Address}, Routing{}, []string{"Address=10.42.0.1/24"}, []string{"DHCPServer"}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN rendered -> THEN "+c.then, func(t *testing.T) {
			out := RenderLAN(c.lan, c.r)
			if !strings.HasPrefix(out, Marker) {
				t.Fatal("missing marker")
			}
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

func TestRenderVPN(t *testing.T) {
	v := VPN{PrivateKey: key, Address: netip.MustParsePrefix("10.64.1.2/32"), PublicKey: key2, Endpoint: "vpn.example.net:51820", Keepalive: 25}
	netdev, network := RenderVPNNetdev(v, 51821), RenderVPNNetwork(v)
	cases := []struct {
		given, then, out, want string
	}{
		{"a tunnel", "routes go to the policy table only", netdev, "RouteTable=51821"},
		{"a tunnel", "the peer carries the full tunnel", netdev, "AllowedIPs=0.0.0.0/0"},
		{"a tunnel", "the link is named cortex-vpn", netdev, "Name=cortex-vpn\nKind=wireguard"},
		{"a tunnel", "the network file sets the tunnel address", network, "Address=10.64.1.2/32"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN rendered -> THEN "+c.then, func(t *testing.T) {
			if !strings.Contains(c.out, c.want) {
				t.Fatalf("missing %q in\n%s", c.want, c.out)
			}
		})
	}
}

func TestStaleChainRules(t *testing.T) {
	keep := ForwardRules("enx1")
	listing := "-N DOCKER-USER\n" +
		"-A DOCKER-USER -i enx1 -m comment --comment cortex-gateway -j ACCEPT\n" +
		"-A DOCKER-USER -i eth9 -m comment --comment cortex-gateway -j ACCEPT\n" +
		"-A DOCKER-USER -i eth9 -j ACCEPT\n"
	cases := []struct {
		given, then string
		keep        [][]string
		want        int
	}{
		{"one current and one old Cortex rule plus a foreign one", "only the old Cortex rule is deleted", keep, 1},
		{"the LAN turned off", "both Cortex rules are deleted, the foreign one stays", nil, 2},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN compared -> THEN "+c.then, func(t *testing.T) {
			got := StaleChainRules(listing, "DOCKER-USER", c.keep)
			if len(got) != c.want {
				t.Fatalf("got %v", got)
			}
			for _, g := range got {
				if !strings.Contains(strings.Join(g, " "), FwComment) {
					t.Fatalf("deleted a foreign rule %v", g)
				}
			}
		})
	}
}

func TestHostMath(t *testing.T) {
	p := netip.MustParsePrefix("10.42.0.1/24")
	cases := []struct {
		given, then string
		got, want   any
	}{
		{"a /24", "it has 254 hosts", HostCount(p), 254},
		{"a /24", "host 100 is .100", NthHost(p, 100).String(), "10.42.0.100"},
		{"a /24 router", "it is host 1", HostNumber(p, p.Addr()), 1},
		{"a MAC with dashes", "it is normalized", func() string { m, _ := NormalizeMAC("02-00-00-00-00-07"); return m }(), "02:00:00:00:00:07"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN computed -> THEN "+c.then, func(t *testing.T) {
			if c.got != c.want {
				t.Fatalf("got %v want %v", c.got, c.want)
			}
		})
	}
}
