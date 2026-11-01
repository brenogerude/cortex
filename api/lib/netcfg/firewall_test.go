package netcfg

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"
)

func TestFirewallSpecs(t *testing.T) {
	p := netip.MustParsePrefix
	cases := []struct {
		given, when, then string
		rules             []FwRule
		want              []string
	}{
		{"no rule", "compiled", "no chain at all", nil, nil},
		{"a device blocked from anywhere", "compiled", "replies first, then a host drop", []FwRule{{ID: "r1", Block: true, Src: []netip.Prefix{p("10.42.0.20/32")}}},
			[]string{"-m conntrack --ctstate RELATED,ESTABLISHED -m comment --comment cortex-fw:established -j RETURN",
				"-s 10.42.0.20/32 -m comment --comment cortex-fw:r1 -j DROP"}},
		{"an alias of two hosts allowed to a subnet on web ports", "compiled", "one spec per pair, masked, with multiport",
			[]FwRule{{ID: "web", Src: []netip.Prefix{p("10.42.0.5/32"), p("10.42.0.6/32")}, Dst: []netip.Prefix{p("192.168.1.77/24")}, Proto: "tcp", Ports: "80,443"}},
			[]string{"-m conntrack --ctstate RELATED,ESTABLISHED -m comment --comment cortex-fw:established -j RETURN",
				"-s 10.42.0.5/32 -d 192.168.1.0/24 -p tcp -m multiport --dports 80,443 -m comment --comment cortex-fw:web -j RETURN",
				"-s 10.42.0.6/32 -d 192.168.1.0/24 -p tcp -m multiport --dports 80,443 -m comment --comment cortex-fw:web -j RETURN"}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			var got []string
			for _, s := range FirewallSpecs(c.rules) {
				got = append(got, strings.Join(s, " "))
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got\n%s", strings.Join(got, "\n"))
			}
		})
	}
}

func TestFwListing(t *testing.T) {
	listing := `-N CORTEX-FW
-A CORTEX-FW -m conntrack --ctstate RELATED,ESTABLISHED -m comment --comment cortex-fw:established -c 900 1000 -j RETURN
-A CORTEX-FW -s 10.42.0.5/32 -m comment --comment cortex-fw:r1 -c 7 420 -j DROP
-A CORTEX-FW -s 10.42.0.6/32 -m comment --comment "cortex-fw:r1" -c 3 180 -j DROP`
	specs, hits := FwListing(listing, FwChain)
	if len(specs) != 3 || strings.Join(specs[1], " ") != "-s 10.42.0.5/32 -m comment --comment cortex-fw:r1 -j DROP" {
		t.Fatalf("specs %v", specs)
	}
	if hits["r1"] != 10 || hits["established"] != 900 {
		t.Fatalf("hits %v", hits)
	}
}

func TestCheckPorts(t *testing.T) {
	cases := []struct {
		in string
		ok bool
	}{{"80", true}, {"80,443", true}, {"8000:8100", true}, {"0", false}, {"70000", false}, {"90:80", false}, {"80;rm", false},
		{"1,2,3,4,5,6,7,8,9,10,11,12,13,14,15", true}, {"1,2,3,4,5,6,7,8,9,10,11,12,13,14:20", true}, {"1,2,3,4,5,6,7,8,9,10,11,12,13,14,15:20", false}}
	for _, c := range cases {
		t.Run("GIVEN ports "+c.in+": WHEN checked", func(t *testing.T) {
			if err := CheckPorts(c.in); (err == nil) != c.ok {
				t.Fatalf("CheckPorts(%q) = %v", c.in, err)
			}
		})
	}
}

func TestRouteArgs(t *testing.T) {
	got := RouteArgs(StaticRoute{Dst: netip.MustParsePrefix("10.9.0.7/24"), Via: netip.MustParseAddr("192.168.1.5"), Dev: "end1"})
	if strings.Join(got, " ") != "10.9.0.0/24 via 192.168.1.5 dev end1 proto 200" {
		t.Fatalf("%v", got)
	}
}
