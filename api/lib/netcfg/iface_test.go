package netcfg

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"
)

func TestRenderIface(t *testing.T) {
	dns := []netip.Addr{netip.MustParseAddr("192.168.1.100")}
	cases := []struct {
		given, then string
		c           Iface
		has, hasNot []string
	}{
		{"the WAN on DHCP", "it releases on reconfigure, uses its MAC as client id and keeps the router's gateway",
			Iface{Name: "end1", DHCP: true, Uplink: true},
			[]string{"[Match]\nName=end1", "DHCP=ipv4", "SendRelease=yes", "ClientIdentifier=mac"}, []string{"UseGateway=no", "UseDNS=no", "Address="}},
		{"a second port on DHCP", "it never takes the default route",
			Iface{Name: "enx1", DHCP: true}, []string{"UseGateway=no"}, nil},
		{"DHCP with own DNS", "the router's DNS is ignored",
			Iface{Name: "end1", DHCP: true, Uplink: true, DNS: dns}, []string{"DNS=192.168.1.100", "UseDNS=no"}, nil},
		{"a static WAN", "address, DNS and the default route are written",
			Iface{Name: "end1", Address: netip.MustParsePrefix("192.168.1.100/24"), Gateway: netip.MustParseAddr("192.168.1.1"), DNS: dns, Uplink: true},
			[]string{"Address=192.168.1.100/24", "DNS=192.168.1.100", "[Route]\nGateway=192.168.1.1"}, []string{"DHCP=", "[DHCPv4]"}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN rendered -> THEN "+c.then, func(t *testing.T) {
			got := RenderIface(c.c)
			if !strings.HasPrefix(got, Marker) {
				t.Fatalf("no marker:\n%s", got)
			}
			for _, h := range c.has {
				if !strings.Contains(got, h) {
					t.Errorf("missing %q in:\n%s", h, got)
				}
			}
			for _, h := range c.hasNot {
				if strings.Contains(got, h) {
					t.Errorf("unexpected %q in:\n%s", h, got)
				}
			}
		})
	}
	if IfaceFile("end1") != "/etc/systemd/network/05-cortex-if-end1.network" || !(IfacePrefix < "10-netplan-") {
		t.Fatalf("the port file must sort before netplan's: %s", IfaceFile("end1"))
	}
}

const avahiStock = "[server]\n#host-name=foo\n#domain-name=local\nuse-ipv4=yes\n\n[publish]\n#host-name=x\n"

func TestSetIniKey(t *testing.T) {
	cases := []struct {
		given, when, then string
		text, value, want string
	}{
		{"the stock file", "a name is set", "the commented line becomes active, [publish] is untouched",
			avahiStock, "cortex", "[server]\nhost-name=cortex\n#domain-name=local\nuse-ipv4=yes\n\n[publish]\n#host-name=x\n"},
		{"a name set", "it is cleared", "the line is commented out",
			"[server]\nhost-name=cortex\n", "", "[server]\n#host-name=\n"},
		{"the stock file", "it is cleared", "nothing changes",
			avahiStock, "", avahiStock},
		{"no [server] section", "a name is set", "the section is added",
			"[publish]\nx=1", "cortex", "[publish]\nx=1\n[server]\nhost-name=cortex\n"},
		{"[server] without the key", "a name is set", "the key goes after the header",
			"[server]\nuse-ipv4=yes\n", "nas", "[server]\nhost-name=nas\nuse-ipv4=yes\n"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			got := SetIniKey(c.text, "server", "host-name", c.value)
			if got != c.want {
				t.Fatalf("got\n%q\nwant\n%q", got, c.want)
			}
			if c.value != "" && IniValue(got, "server", "host-name") != c.value {
				t.Fatalf("IniValue does not read it back")
			}
		})
	}
}

// nasEnd1Status is `networkctl status end1 --json=short` from the NAS
// (systemd 255), cut to the fields the parser reads.
const nasEnd1Status = `{"Name":"end1","NetworkFile":"/run/systemd/network/10-netplan-end1.network","DNS":[{"Family":2,"Address":[8,8,8,8],"ConfigSource":"static"},{"Family":2,"Address":[8,8,4,4],"ConfigSource":"static"}],"Addresses":[{"Family":2,"Address":[192,168,1,100],"PrefixLength":24,"ConfigSource":"static"},{"Family":10,"Address":[254,128,0,0,0,0,0,0,32,126,197,255,254,185,71,171],"PrefixLength":64,"ConfigSource":"foreign"}],"Routes":[{"Family":2,"Destination":[0,0,0,0],"DestinationPrefixLength":0,"Gateway":[192,168,1,1],"Table":254,"ConfigSource":"static"},{"Family":2,"Destination":[192,168,1,100],"DestinationPrefixLength":32,"Table":255}],"DHCPv4Client":null}`

const dhcpStatus = `{"Name":"end1","NetworkFile":"/etc/systemd/network/05-cortex-if-end1.network","Addresses":[{"Family":2,"Address":[192,168,1,57],"PrefixLength":24,"ConfigSource":"DHCPv4","ConfigProvider":[192,168,1,1],"ValidLifetimeUsec":90000000000}],"DNS":[{"Family":2,"Address":[192,168,1,1],"ConfigSource":"DHCPv4"}],"DHCPv4Client":{"Lease":{"LeaseTimestampUSec":3600000000,"Timeout1USec":46800000000}}}`

func TestParseLinkStatusClient(t *testing.T) {
	type view struct {
		Mode, Gateway, Addr, Provider string
		DNS                           []string
		Valid, Renew                  uint64
	}
	read := func(out string) view {
		st := ParseLinkStatus(out)
		v := view{Mode: st.Mode(), Gateway: st.Gateway, DNS: st.DNS, Renew: st.LeaseRenewUSec}
		if len(st.Addrs) > 0 {
			v.Addr, v.Provider, v.Valid = st.Addrs[0].Prefix.String(), st.Addrs[0].Provider, st.Addrs[0].ValidUSec
		}
		return v
	}
	cases := []struct {
		given, then string
		out         string
		want        view
	}{
		{"the NAS's netplan WAN", "static, its gateway and DNS; IPv6 link-local is skipped", nasEnd1Status,
			view{Mode: "static", Gateway: "192.168.1.1", Addr: "192.168.1.100/24", DNS: []string{"8.8.8.8", "8.8.4.4"}}},
		{"a DHCP lease", "the server, lifetime (either spelling) and renew timer are read", dhcpStatus,
			view{Mode: "dhcp", Addr: "192.168.1.57/24", Provider: "192.168.1.1", DNS: []string{"192.168.1.1"}, Valid: 90000000000, Renew: 46800000000}},
		{"garbage", "nothing", "Failed to query link", view{}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN parsed -> THEN "+c.then, func(t *testing.T) {
			got := read(c.out)
			if c.want.DNS == nil {
				c.want.DNS = got.DNS
				if len(got.DNS) != 0 {
					t.Fatalf("dns %v", got.DNS)
				}
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %+v want %+v", got, c.want)
			}
		})
	}
}
