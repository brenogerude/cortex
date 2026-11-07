package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"cortex/api/internal/types"
	"cortex/api/lib/netcfg"
)

// withLanKept sets up the LAN on the USB NIC and keeps it.
func withLanKept(t *testing.T) *rig {
	t.Helper()
	r := newRig(t, true)
	ctx := context.Background()
	if _, err := r.s.SetLan(ctx, lan(FakeUsbNIC), mgmt); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.Confirm(ctx, mgmt); err != nil {
		t.Fatal(err)
	}
	return r
}

func mutating(calls [][]string) []string {
	var out []string
	for _, c := range calls {
		line := strings.Join(c, " ")
		if strings.Contains(line, netcfg.FwChain) || strings.Contains(line, "proto "+netcfg.RouteProto) && !strings.HasPrefix(line, "ip -j") {
			if !strings.Contains(line, " -S ") {
				out = append(out, line)
			}
		}
	}
	return out
}

var sample = types.FirewallConfig{
	Aliases: []types.FwAlias{{Name: "kids", Members: []string{"10.42.0.20", "10.42.0.21"}}},
	Rules: []types.FwRule{
		{Name: "kids web only", Enabled: true, Action: "allow", From: "kids", To: "any", Proto: "tcp", Ports: "80,443"},
		{Name: "kids nothing else", Enabled: true, Action: "block", From: "kids", To: "any"},
		{Name: "isolate the tv", Enabled: true, Action: "block", From: "10.42.0.30", To: "any"},
		{Name: "off for now", Enabled: false, Action: "block", From: "lan", To: "any"},
	},
	Routes: []types.StaticRoute{{Dst: "10.9.0.0/24", Via: "192.168.1.5", Note: "lab"}},
}

// No firewall config: the pass only reads; nothing is created or deleted.
func TestFirewallEmptyWritesNothing(t *testing.T) {
	r := withLanKept(t)
	r.host.Calls = nil
	if err := r.s.EnsureForward(context.Background()); err != nil {
		t.Fatal(err)
	}
	if m := mutating(r.host.Calls); len(m) != 0 {
		t.Fatalf("an empty firewall wrote: %v", m)
	}
}

func TestFirewallApplyKeepRevert(t *testing.T) {
	r := withLanKept(t)
	ctx := context.Background()
	d, err := r.s.SetFirewall(ctx, sample, mgmt)
	if err != nil {
		t.Fatal(err)
	}
	if d.Pending == nil || !d.Applied || len(d.Rules) != 4 || d.Rules[0].ID != "r1" || d.Rules[3].ID != "r4" {
		t.Fatalf("after set: %+v", d)
	}
	chain := r.host.Chain("filter", netcfg.FwChain)
	want := []string{
		"-m conntrack --ctstate RELATED,ESTABLISHED -m comment --comment cortex-fw:established -j RETURN",
		"-s 10.42.0.20/32 -p tcp -m multiport --dports 80,443 -m comment --comment cortex-fw:r1 -j RETURN",
		"-s 10.42.0.21/32 -p tcp -m multiport --dports 80,443 -m comment --comment cortex-fw:r1 -j RETURN",
		"-s 10.42.0.20/32 -m comment --comment cortex-fw:r2 -j DROP",
		"-s 10.42.0.21/32 -m comment --comment cortex-fw:r2 -j DROP",
		"-s 10.42.0.30/32 -m comment --comment cortex-fw:r3 -j DROP",
	}
	if strings.Join(chain, "\n") != strings.Join(want, "\n") {
		t.Fatalf("chain\n%s", strings.Join(chain, "\n"))
	}
	if parent := r.host.Chain("filter", "DOCKER-USER"); len(parent) == 0 || parent[0] != strings.Join(netcfg.FwJump(), " ") {
		t.Fatalf("the jump is not first: %v", parent)
	}
	if !d.Routes[0].Active {
		t.Fatalf("route not active: %+v", d.Routes)
	}
	// Counters come back per rule; blocks add up to Dropped.
	r.host.Hits["r2"], r.host.Hits["r3"], r.host.Hits["r1"] = 7, 5, 40
	if d, _ = r.s.Firewall(ctx); d.Rules[1].Hits != 7 || d.Rules[0].Hits != 40 || d.Dropped != 12 {
		t.Fatalf("hits: %+v dropped %d", d.Rules, d.Dropped)
	}
	// Not kept: the timer undoes all of it.
	r.fire()
	if len(r.host.Chain("filter", netcfg.FwChain)) != 0 || len(r.host.Chain("filter", "DOCKER-USER")) != 0 {
		t.Fatal("revert left the chain or the jump")
	}
	if d, _ = r.s.Firewall(ctx); len(d.Rules) != 0 || len(d.Routes) != 0 || d.Pending != nil {
		t.Fatalf("after revert: %+v", d)
	}
	if out, _ := r.host.Run(ctx, []string{"ip", "-j", "route", "show", "proto", netcfg.RouteProto}); out != "[]" {
		t.Fatalf("route left: %s", out)
	}
}

// Someone flushes the chain or a reboot drops it: the next pass rebuilds it.
func TestFirewallSurvivesDrift(t *testing.T) {
	r := withLanKept(t)
	ctx := context.Background()
	if _, err := r.s.SetFirewall(ctx, sample, mgmt); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.Confirm(ctx, mgmt); err != nil {
		t.Fatal(err)
	}
	_, _ = r.host.Run(ctx, []string{"iptables", "-t", "filter", "-F", netcfg.FwChain})
	_, _ = r.host.Run(ctx, []string{"ip", "route", "del", "10.9.0.0/24", "proto", netcfg.RouteProto})
	if err := r.s.EnsureForward(ctx); err != nil {
		t.Fatal(err)
	}
	if d, _ := r.s.Firewall(ctx); !d.Applied || !d.Routes[0].Active {
		t.Fatalf("not restored: applied=%v routes=%+v", d.Applied, d.Routes)
	}
}

func TestFirewallValidation(t *testing.T) {
	r := withLanKept(t)
	ctx := context.Background()
	cases := []struct {
		given, when, then string
		f                 types.FirewallConfig
		want              string
	}{
		{"an alias", "named lan", "refused", types.FirewallConfig{Aliases: []types.FwAlias{{Name: "lan", Members: []string{"10.42.0.5"}}}}, "not any or lan"},
		{"an alias", "with a hostname", "refused", types.FirewallConfig{Aliases: []types.FwAlias{{Name: "a", Members: []string{"tv.local"}}}}, "not an IPv4"},
		{"a rule", "naming an unknown alias", "refused", types.FirewallConfig{Rules: []types.FwRule{{Action: "block", From: "ghosts", Enabled: true}}}, "neither an alias"},
		{"a rule", "with ports and no protocol", "refused", types.FirewallConfig{Rules: []types.FwRule{{Action: "block", Ports: "80", Enabled: true}}}, "ports need tcp"},
		{"a rule", "with a shell in its ports", "refused", types.FirewallConfig{Rules: []types.FwRule{{Action: "block", Proto: "tcp", Ports: "80;reboot", Enabled: true}}}, "ports must"},
		{"a rule", "with an odd action", "refused", types.FirewallConfig{Rules: []types.FwRule{{Action: "reject"}}}, "allow or block"},
		{"a route", "for the default", "refused", types.FirewallConfig{Routes: []types.StaticRoute{{Dst: "0.0.0.0/0", Via: "192.168.1.5"}}}, "default route"},
		{"a route", "that would carry the UI's address", "refused", types.FirewallConfig{Routes: []types.StaticRoute{{Dst: "192.168.1.0/25", Via: "192.168.1.5"}}}, "address you reach Cortex"},
		{"a route", "over the LAN", "refused", types.FirewallConfig{Routes: []types.StaticRoute{{Dst: "10.42.0.0/16", Via: "192.168.1.5"}}}, "overlaps the LAN"},
		{"a route", "on an unknown port", "refused", types.FirewallConfig{Routes: []types.StaticRoute{{Dst: "10.9.0.0/24", Via: "192.168.1.5", Dev: "eth9"}}}, "no interface"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			_, err := r.s.SetFirewall(ctx, c.f, mgmt)
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
		})
	}
}

// A router with no firewall yet sends empty lists, never null: the page
// reads their length (a null routes list blanked it).
func TestFirewallEmptySendsLists(t *testing.T) {
	r := withLanKept(t)
	d, err := r.s.Firewall(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(d)
	for _, k := range []string{`"aliases":[]`, `"rules":[]`, `"routes":[]`} {
		if !strings.Contains(string(b), k) {
			t.Fatalf("want %s in %s", k, b)
		}
	}
}

// The master's copy of the router config restores through the same change
// as any edit (pending until Keep) and lands above the copy's version.
func TestRestoreFromTheMastersCopy(t *testing.T) {
	r := withLanKept(t)
	ctx := context.Background()
	sync := r.s.Sync()
	copyStamp, copyData, err := sync.Export()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.SetFirewall(ctx, sample, mgmt); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.Confirm(ctx, mgmt); err != nil {
		t.Fatal(err)
	}
	from := copyStamp
	from.Version = 40
	if err := sync.Import(ctx, from, copyData); err != nil {
		t.Fatal(err)
	}
	d, _ := r.s.Get(ctx, mgmt)
	if d.Pending == nil {
		t.Fatal("a restore must wait for Keep like any network change")
	}
	if r.s.cfg.Firewall != nil || r.s.Stamp().Version <= 40 {
		t.Fatalf("after restore: firewall %+v, version %d", r.s.cfg.Firewall, r.s.Stamp().Version)
	}
	if err := sync.Import(ctx, from, json.RawMessage(`{not json`)); err == nil {
		t.Fatal("an unreadable copy must be refused")
	}
}
