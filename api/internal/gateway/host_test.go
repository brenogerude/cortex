package gateway

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"cortex/api/internal/types"
)

// A host-only node refuses every router change before touching the host, and
// says so in its page data.
func TestHostOnlyRefusesRouterChanges(t *testing.T) {
	ran := 0
	s := New(Deps{HostOnly: true, StateFile: filepath.Join(t.TempDir(), "gateway.json"),
		Run: func(context.Context, []string) (string, error) { ran++; return "", nil }})
	ctx := context.Background()
	cases := []struct {
		given, when, then string
		call              func() (types.GatewayData, error)
	}{
		{"a host-only node", "the LAN is set", "refused", func() (types.GatewayData, error) { return s.SetLan(ctx, &types.LanConfig{}, "") }},
		{"a host-only node", "the VPN is set", "refused", func() (types.GatewayData, error) { return s.SetVpn(ctx, types.VpnRequest{}, "") }},
		{"a host-only node", "policies are set", "refused", func() (types.GatewayData, error) { return s.SetPolicies(ctx, types.PoliciesRequest{}, "") }},
		{"a host-only node", "dnsmasq is restarted", "refused", func() (types.GatewayData, error) { return s.DnsmasqAction(ctx, "restart", "") }},
		{"a host-only node", "routing is repaired", "refused", func() (types.GatewayData, error) { return s.RepairRouting(ctx, "") }},
		{"a host-only node", "auto-heal is switched", "refused", func() (types.GatewayData, error) { return s.SetAutoHeal(ctx, false, "") }},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			if _, err := c.call(); !errors.Is(err, ErrInvalid) || err.Error() != ErrRouterOnly.Error() {
				t.Fatalf("err = %v", err)
			}
		})
	}
	if ran != 0 {
		t.Fatalf("a refused change ran %d commands", ran)
	}
	if !s.HostOnly() || New(Deps{}).HostOnly() {
		t.Fatal("HostOnly reports the mode")
	}
}

// The page data says whether the node is a router.
func TestPageSaysRouterOrHost(t *testing.T) {
	r := newRig(t, false)
	full := New(Deps{Run: r.host.Run, NetDir: r.dir, SysUSB: filepath.Join(filepath.Dir(r.dir), "usb"), StateFile: r.state})
	host := New(Deps{Run: r.host.Run, NetDir: r.dir, SysUSB: filepath.Join(filepath.Dir(r.dir), "usb"), StateFile: r.state, HostOnly: true})
	for _, c := range []struct {
		s    *Service
		want bool
	}{{full, true}, {host, false}} {
		d, err := c.s.Get(context.Background(), "")
		if err != nil {
			t.Fatal(err)
		}
		if d.Router != c.want || len(d.Links) == 0 {
			t.Fatalf("router = %v (want %v), links %d", d.Router, c.want, len(d.Links))
		}
	}
}

// The master's host-only loop stands back while a network daemon on the same
// host runs the router (which announces the name and heals the NIC itself).
func TestHostLoopYieldsToTheNetworkDaemon(t *testing.T) {
	cases := []struct {
		given, when, then string
		daemonUp          bool
		wantCommands      bool
	}{
		{"a host-only gateway", "no network daemon runs on this host", "it manages the host network", false, true},
		{"a host-only gateway", "the network daemon on this host is online", "it runs nothing", true, false},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			r := newRig(t, true)
			r.avahi = true
			ran := 0
			d := r.s.d
			d.HostOnly = true
			d.Yield = func() bool { return c.daemonUp }
			d.Run = func(ctx context.Context, argv []string) (string, error) { ran++; return r.host.Run(ctx, argv) }
			s := New(d)
			s.cfg.Mdns = &types.MdnsRequest{Enabled: true, Name: "cortex"}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			s.runHost(ctx, time.Hour)
			if (ran > 0) != c.wantCommands {
				t.Fatalf("commands run = %d, want any = %v", ran, c.wantCommands)
			}
		})
	}
}

// The master's host-only gateway and the network daemon share gateway.json:
// a change on one starts from what the other saved last, so the router's
// firewall survives an edit made while the daemon is stopped.
func TestChangeStartsFromTheNewestSharedState(t *testing.T) {
	r := newRig(t, false)
	router := r.s
	d := r.s.d
	d.HostOnly = true
	host := New(d) // loaded before the router's edit below
	ctx := context.Background()
	fw := types.FirewallConfig{Aliases: []types.FwAlias{{Name: "kids", Members: []string{"10.42.0.20"}}}}
	if _, err := router.SetFirewall(ctx, fw, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := router.Confirm(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := host.SetMdns(ctx, types.MdnsRequest{Enabled: false}, ""); err != nil && !errors.Is(err, ErrPending) {
		t.Fatalf("host edit: %v", err)
	}
	reread := New(d)
	if reread.cfg.Firewall == nil || len(reread.cfg.Firewall.Aliases) != 1 {
		t.Fatalf("the router's firewall was lost by the host-only edit: %+v", reread.cfg.Firewall)
	}
}
