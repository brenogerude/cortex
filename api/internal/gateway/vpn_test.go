package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cortex/api/internal/types"
	"cortex/api/lib/netcfg"
)

// vpnRig is a router with a LAN, so VPNs have devices to carry.
func vpnRig(t *testing.T) *rig {
	t.Helper()
	r := newRigWith(t, true, true)
	if _, err := r.s.SetLan(context.Background(), dnsmasqLan(), mgmt); err != nil {
		t.Fatal(err)
	}
	r.keep(t)
	return r
}

func (r *rig) keep(t *testing.T) {
	t.Helper()
	if _, err := r.s.Confirm(context.Background(), mgmt); err != nil {
		t.Fatal(err)
	}
}

// vpn applies and keeps one VPN request.
func (r *rig) vpn(t *testing.T, q types.VpnRequest) types.GatewayData {
	t.Helper()
	d, err := r.s.SetVpn(context.Background(), q, mgmt)
	if err != nil {
		t.Fatal(err)
	}
	r.keep(t)
	return d
}

func (r *rig) routes(t *testing.T, q types.PoliciesRequest) types.GatewayData {
	t.Helper()
	d, err := r.s.SetPolicies(context.Background(), q, mgmt)
	if err != nil {
		t.Fatal(err)
	}
	r.keep(t)
	return d
}

func box(name string, on bool) types.VpnRequest {
	return types.VpnRequest{Backend: "container", Container: name, Enabled: on, KillSwitch: true}
}

func change(q types.VpnRequest, id string, on bool) types.VpnRequest {
	q.ID, q.Enabled = id, on
	return q
}

func (r *rig) ran(prefix string) []string {
	var out []string
	for _, c := range r.host.Calls {
		if s := strings.Join(c, " "); strings.HasPrefix(s, prefix) {
			out = append(out, s)
		}
	}
	return out
}

func on(d types.GatewayData) string {
	var out []string
	for _, v := range d.Vpns {
		if v.Enabled {
			out = append(out, v.Name)
		}
	}
	return strings.Join(out, ",")
}

func TestVpns(t *testing.T) {
	ctx := context.Background()
	wg := types.VpnRequest{Backend: "wireguard", Name: "Home", Enabled: true, KillSwitch: true, WireGuard: wgConf}
	cases := []struct {
		given, when, then string
		run               func(t *testing.T, r *rig) string // what went wrong, "" when right
	}{
		{"a pasted config", "it is added", "the tunnel has a table, is masqueraded and keeps its key to itself", func(t *testing.T, r *rig) string {
			d := r.vpn(t, wg)
			nat := strings.Join(r.host.Chain("nat", "POSTROUTING"), "|")
			if v := d.Vpns[0]; !v.LinkUp || v.Address != "10.64.1.2/32" || strings.Contains(fmt.Sprintf("%+v", d), "0NfxB") ||
				!strings.Contains(r.file(netcfg.VPNNetdevFile()), "RouteTable=51820") || !strings.Contains(nat, "-o cortex-vpn") {
				return fmt.Sprintf("%+v nat %s", v, nat)
			}
			return ""
		}},
		{"two containers on Docker networks", "both are on", "each has its own route and each device its own VPN", func(t *testing.T, r *rig) string {
			r.vpn(t, box("gluetun", true))
			r.vpn(t, box("wg-office", true))
			d := r.routes(t, types.PoliciesRequest{Policies: []types.VpnPolicy{
				{Name: "phone", Address: "10.42.0.20", Vpn: "vpn0"}, {Address: "10.42.0.150", Vpn: "vpn1"}}})
			f := r.file(netcfg.LANFile())
			via := map[string]string{}
			for _, c := range d.Clients {
				via[c.IP] = c.Via + c.Vpn
			}
			if on(d) != "gluetun,wg-office" || r.host.Route("51820") != "default via 172.20.0.2 dev br-000000000002" ||
				r.host.Route("51821") != "default via 172.20.0.4 dev br-000000000002" ||
				!strings.Contains(f, "From=10.42.0.20/32\nTable=51820") || !strings.Contains(f, "From=10.42.0.150/32\nTable=51821") ||
				via["10.42.0.20"] != "wan" || via["10.42.0.150"] != "vpnvpn1" || len(d.Warnings) != 0 {
				return fmt.Sprintf("on %s via %v warnings %v\n%s", on(d), via, d.Warnings, f)
			}
			conf, _ := os.ReadFile(filepath.Join(r.etc, "cortex-dnsmasq.conf"))
			if !strings.Contains(string(conf), "10.42.0.20,phone,set:vpn") {
				return "the phone keeps the LAN's DNS:\n" + string(conf)
			}
			return ""
		}},
		{"a container that ships no iptables", "it is on", "the host's iptables sets its rules, inside its network", func(t *testing.T, r *rig) string {
			r.vpn(t, box("wg-office", true))
			got := r.host.Chain("wg-office-filter", "FORWARD")
			if len(got) != 3 || got[0] != "-s 172.20.0.1/32 ! -o wg0 -j DROP" || len(r.ran("nsenter -t 104 -n iptables -I")) != 1 {
				return fmt.Sprint(got)
			}
			return ""
		}},
		{"a stopped container", "its VPN is turned on", "the container starts", func(t *testing.T, r *rig) string {
			r.vpn(t, box("wg-office", false))
			if r.host.Boxes["wg-office"].Running {
				return "started while off"
			}
			if r.vpn(t, change(box("wg-office", true), "vpn0", true)); !r.host.Boxes["wg-office"].Running {
				return "still stopped"
			}
			return ""
		}},
		{"a running container with another on its network", "its VPN is turned off and on", "both stop, then both start", func(t *testing.T, r *rig) string {
			r.vpn(t, box("gluetun", true))
			r.vpn(t, change(box("gluetun", true), "vpn0", false))
			g, f := r.host.Boxes["gluetun"], r.host.Boxes["transmission"]
			if g.Running || f.Running || r.host.Route("51820") != "" {
				return "not stopped"
			}
			r.vpn(t, change(box("gluetun", true), "vpn0", true))
			if !g.Running || !f.Running || r.host.Route("51820") == "" {
				return "not started"
			}
			return ""
		}},
		{"two container VPNs on", "a WireGuard config is turned on", "it is the only one on and the containers stop", func(t *testing.T, r *rig) string {
			r.vpn(t, box("gluetun", true))
			r.vpn(t, box("wg-office", true))
			d := r.vpn(t, wg)
			if on(d) != "Home" || r.host.Boxes["gluetun"].Running || r.host.Boxes["wg-office"].Running ||
				!strings.Contains(r.file(netcfg.VPNNetdevFile()), "RouteTable=51822") {
				return on(d)
			}
			d = r.vpn(t, change(box("gluetun", true), "vpn0", true))
			if on(d) != "gluetun" || r.file(netcfg.VPNNetdevFile()) != "" {
				return "back: " + on(d)
			}
			return ""
		}},
		{"a container VPN on", "one on the host's network is turned on", "it is alone and the LAN leaves by its interface", func(t *testing.T, r *rig) string {
			r.vpn(t, box("gluetun", true))
			d := r.vpn(t, box("vpn-host", true))
			nat := strings.Join(r.host.Chain("nat", "POSTROUTING"), "|")
			if on(d) != "vpn-host" || !d.Vpns[1].Exclusive || r.host.Route("51821") != "default dev tun9" || !strings.Contains(nat, "-o tun9") {
				return fmt.Sprintf("on %s route %q nat %s", on(d), r.host.Route("51821"), nat)
			}
			return ""
		}},
		{"the whole LAN through a VPN", "one device is kept on the WAN", "only that one is", func(t *testing.T, r *rig) string {
			r.vpn(t, box("gluetun", true))
			d := r.routes(t, types.PoliciesRequest{LanVpn: "vpn0", Policies: []types.VpnPolicy{{Address: "10.42.0.150", Vpn: "wan"}}})
			for _, c := range d.Clients {
				if (c.Via == "wan") != (c.IP == "10.42.0.150") {
					return fmt.Sprintf("%+v", c)
				}
			}
			if d.LanVpn != "vpn0" || !strings.Contains(r.file(netcfg.LANFile()), "IncomingInterface="+FakeUsbNIC) {
				return r.file(netcfg.LANFile())
			}
			return ""
		}},
		{"a VPN with devices and the LAN", "it is removed", "they go back to the WAN and its container is left alone", func(t *testing.T, r *rig) string {
			r.vpn(t, box("gluetun", true))
			r.routes(t, types.PoliciesRequest{LanVpn: "vpn0", Policies: []types.VpnPolicy{{Address: "10.42.0.20", Vpn: "vpn0"}}})
			d := r.vpn(t, types.VpnRequest{ID: "vpn0", Remove: true})
			if len(d.Vpns)+len(d.Policies) != 0 || d.LanVpn != "" || !r.host.Boxes["gluetun"].Running || r.host.Route("51820") != "" ||
				len(r.host.Chain("gluetun-filter", "FORWARD")) != 0 || strings.Contains(r.file(netcfg.LANFile()), "RoutingPolicyRule") {
				return fmt.Sprintf("%+v", d.Vpns)
			}
			return ""
		}},
		{"a container that restarted without its rules", "the timer runs", "they are put back", func(t *testing.T, r *rig) string {
			r.vpn(t, box("gluetun", true))
			for _, x := range netcfg.TunnelRules(netip.MustParseAddr("172.20.0.1"), "tun0") {
				_, _ = r.host.Run(ctx, tunnelRule([]string{"docker", "exec", "-u", "0", "gluetun", "iptables"}, x, "-D"))
			}
			if err := r.s.EnsureForward(ctx); err != nil || len(r.host.Chain("gluetun-filter", "FORWARD")) != 3 {
				return fmt.Sprint(err, r.host.Chain("gluetun-filter", "FORWARD"))
			}
			return ""
		}},
		{"a VPN whose tunnel went down", "the timer runs", "its route goes, so the kill switch holds, and the page says so", func(t *testing.T, r *rig) string {
			r.vpn(t, box("gluetun", true))
			r.host.Boxes["gluetun"].Tunnel = ""
			_ = r.s.EnsureForward(ctx)
			d, _ := r.s.Get(ctx, mgmt)
			if r.host.Route("51820") != "" || len(d.Warnings) != 1 || !strings.Contains(d.Warnings[0], "kill switch") || r.s.settled(ctx) {
				return fmt.Sprint(r.host.Route("51820"), d.Warnings)
			}
			return ""
		}},
		{"rules of an older setup", "a VPN changes", "only the ones no longer wanted go", func(t *testing.T, r *rig) string {
			r.vpn(t, box("gluetun", true))
			r.host.Rules = []string{`{"priority":10000,"src":"all","table":"main","suppress_prefixlen":0}`,
				`{"priority":10001,"src":"10.42.0.20","table":"51820"}`, `{"priority":10001,"src":"10.42.0.20","table":"51821"}`,
				`{"priority":10002,"src":"10.42.0.0","srclen":24,"iif":"` + FakeUsbNIC + `","table":"51820"}`}
			r.routes(t, types.PoliciesRequest{LanVpn: "vpn0", Policies: []types.VpnPolicy{{Address: "10.42.0.20", Vpn: "vpn0"}}})
			got := r.ran("ip rule del")
			if !slices.Equal(got, []string{"ip rule del priority 10001 from 10.42.0.20/32 table 51821"}) {
				return fmt.Sprint(got)
			}
			return ""
		}},
		{"a VPN on", "the page goes away while it is turned off", "the change is still finished", func(t *testing.T, r *rig) string {
			r.vpn(t, box("gluetun", true))
			run := r.s.d.Run
			r.s.d.Run = func(ctx context.Context, argv []string) (string, error) {
				if err := ctx.Err(); err != nil {
					return "", err
				}
				return run(ctx, argv)
			}
			gone, cancel := context.WithCancel(ctx)
			cancel()
			if _, err := r.s.SetVpn(gone, change(box("gluetun", true), "vpn0", false), mgmt); err != nil || r.host.Boxes["gluetun"].Running {
				return fmt.Sprint(err)
			}
			return ""
		}},
		{"VPNs saved", "the service restarts", "they are loaded", func(t *testing.T, r *rig) string {
			r.vpn(t, box("gluetun", true))
			r.routes(t, types.PoliciesRequest{LanVpn: "vpn0", Policies: []types.VpnPolicy{{Address: "10.42.0.20", Vpn: "wan"}}})
			s2 := New(Deps{Run: r.host.Run, NetDir: r.dir, SysUSB: filepath.Join(filepath.Dir(r.dir), "usb"), StateFile: r.state})
			if d, _ := s2.Get(ctx, mgmt); len(d.Vpns) != 1 || d.LanVpn != "vpn0" || len(d.Policies) != 1 {
				return fmt.Sprintf("%+v", d)
			}
			return ""
		}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			if bad := c.run(t, vpnRig(t)); bad != "" {
				t.Fatal(bad)
			}
		})
	}
}

// An unconfirmed change takes the containers back to how it found them.
func TestVpnUndone(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		given, when, then string
		before            []types.VpnRequest
		q                 types.VpnRequest
		setup             func(r *rig)
		fails             string
		running           string // after it is undone
		on                string
	}{
		{"a stopped container", "turning it on is not kept", "it stops again", nil, box("wg-office", true), nil, "", "gluetun,nginx,transmission", ""},
		{"a running container", "turning it on is not kept", "it keeps running", nil, box("gluetun", true), nil, "", "gluetun,nginx,transmission", ""},
		{"a VPN on with a container on its network", "turning it off is not kept", "both run again",
			[]types.VpnRequest{box("gluetun", true)}, change(box("gluetun", true), "vpn0", false), nil, "", "gluetun,nginx,transmission", "gluetun"},
		{"a VPN on and a container that does not stay up", "that one is turned on alone", "the change is refused and the first runs again",
			[]types.VpnRequest{box("gluetun", true)}, box("vpn-host", true), func(r *rig) { r.host.Boxes["vpn-host"].Breaks = true },
			"started and stopped again", "gluetun,nginx,transmission", "gluetun"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			r := vpnRig(t)
			for _, q := range c.before {
				r.vpn(t, q)
			}
			if c.setup != nil {
				c.setup(r)
			}
			_, err := r.s.SetVpn(ctx, c.q, mgmt)
			if c.fails != "" {
				if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.fails) {
					t.Fatalf("err %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			} else {
				r.fire()
			}
			var up []string
			for _, n := range r.host.boxNames() {
				if r.host.Boxes[n].Running {
					up = append(up, n)
				}
			}
			d, _ := r.s.Get(ctx, mgmt)
			if strings.Join(up, ",") != c.running || on(d) != c.on || (r.host.Route("51820") != "") != (c.on != "") {
				t.Fatalf("running %v on %q route %q", up, on(d), r.host.Route("51820"))
			}
		})
	}
}

func TestVpnRefusals(t *testing.T) {
	ctx := context.Background()
	two := []types.VpnPolicy{{Address: "10.42.0.9", Vpn: "wan"}, {Address: "10.42.0.9", Vpn: "wan"}}
	set := func(q types.VpnRequest) func(r *rig) error {
		return func(r *rig) error { _, err := r.s.SetVpn(ctx, q, mgmt); return err }
	}
	route := func(lan string, ps ...types.VpnPolicy) func(r *rig) error {
		return func(r *rig) error {
			_, err := r.s.SetPolicies(ctx, types.PoliciesRequest{LanVpn: lan, Policies: ps}, mgmt)
			return err
		}
	}
	net := box("gluetun", true)
	net.ID, net.Network = "vpn0", "dmz"
	kind := types.VpnRequest{ID: "vpn0", Backend: "wireguard", WireGuard: wgConf}
	named := box("wg-office", true)
	named.Name = "Gluetun"
	cases := []struct {
		given, want string
		is          error
		do          func(r *rig) error
	}{
		{"a container that does not exist", "no container ghost", ErrInvalid, set(box("ghost", true))},
		{"a container on another's network", "pick that container", ErrInvalid, set(box("transmission", true))},
		{"a container that is a VPN already", "already the VPN", ErrInvalid, set(box("gluetun", true))},
		{"a network the container is not on", "not on the network", ErrInvalid, set(net)},
		{"a name in use", "already a VPN named", ErrInvalid, set(named)},
		{"another type for a VPN", "keeps its type", ErrInvalid, set(kind)},
		{"an unknown type", "unknown VPN type", ErrInvalid, set(types.VpnRequest{Backend: "openvpn"})},
		{"no config", "paste a WireGuard config", ErrInvalid, set(types.VpnRequest{Backend: "wireguard"})},
		{"an unknown VPN", "no VPN", ErrNotFound, set(types.VpnRequest{ID: "vpn7", Remove: true})},
		{"a device off the LAN", "not a client address", ErrInvalid, route("", types.VpnPolicy{Address: "192.168.1.50", Vpn: "vpn0"})},
		{"the router itself", "not a client address", ErrInvalid, route("", types.VpnPolicy{Address: "10.42.0.1", Vpn: "vpn0"})},
		{"a device twice", "twice", ErrInvalid, route("", two...)},
		{"a device on a VPN that does not exist", "no VPN", ErrInvalid, route("", types.VpnPolicy{Address: "10.42.0.9", Vpn: "vpn5"})},
		{"the LAN on a VPN that does not exist", "no VPN", ErrInvalid, route("vpn5")},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN saved -> THEN refused", func(t *testing.T) {
			r := vpnRig(t)
			r.vpn(t, box("gluetun", true))
			if err := c.do(r); !errors.Is(err, c.is) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err %v", err)
			}
		})
	}
	t.Run("GIVEN no LAN: WHEN a device is routed -> THEN refused", func(t *testing.T) {
		if err := route("")(newRig(t, true)); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	})
}

// A gateway.json saved when there was one VPN.
func TestVpnMigration(t *testing.T) {
	cases := []struct {
		given, then, file string
		want              string
	}{
		{"Gluetun with a device on and one off", "it is the first VPN and the one that was on goes through it",
			`{"vpn":{"backend":"gluetun","container":"gluetun","network":"vpn","enabled":true,"killSwitch":true,"wireGuard":""},"policies":[{"name":"phone","address":"10.42.0.20","enabled":true},{"name":"tv","address":"10.42.0.21","enabled":false}]}`,
			"vpn0 gluetun container true true [{phone 10.42.0.20 vpn0}]"},
		{"a WireGuard config", "it keeps its config",
			`{"vpn":{"enabled":false,"killSwitch":false,"wireGuard":"` + strings.ReplaceAll(wgConf, "\n", `\n`) + `"}}`,
			"vpn0 WireGuard wireguard false false []"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN loaded -> THEN "+c.then, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "gateway.json")
			_ = os.WriteFile(p, []byte(c.file), 0o600)
			s := New(Deps{StateFile: p})
			v := s.cfg.Vpns[0]
			got := fmt.Sprintf("%s %s %s %v %v %v", v.ID, v.Name, v.Backend, v.Enabled, v.KillSwitch, []types.VpnPolicy(s.cfg.Policies))
			if got != c.want || s.cfg.Legacy != nil || len(s.cfg.Vpns) != 1 || v.Backend == "wireguard" && v.WireGuard == "" {
				t.Fatalf("got %s", got)
			}
		})
	}
}
