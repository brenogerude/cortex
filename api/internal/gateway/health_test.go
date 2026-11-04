package gateway

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"cortex/api/internal/types"
	"cortex/api/lib/netcfg"
)

// keptDnsmasqLan is a rig whose dnsmasq LAN was applied and kept.
func keptDnsmasqLan(t *testing.T) *rig {
	t.Helper()
	r := newRigWith(t, true, true)
	ctx := context.Background()
	if _, err := r.s.SetLan(ctx, dnsmasqLan(), mgmt); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.Confirm(ctx, mgmt); err != nil {
		t.Fatal(err)
	}
	return r
}

func countCalls(h *FakeHost, cmd string) int { return strings.Count(callsOf(h), cmd+"\n") }

// TestDistroDnsmasqConflict replays the NAS: the dnsmasq package was
// installed, Cortex's dnsmasq was killed, and the package's dnsmasq.service
// took port 53.
func TestDistroDnsmasqConflict(t *testing.T) {
	ctx := context.Background()
	r := keptDnsmasqLan(t)
	r.host.RunDistroDnsmasq()

	d, _ := r.s.Get(ctx, mgmt)
	if d.DhcpServer == nil || d.DhcpServer.State != "inactive" || !strings.Contains(d.DhcpServer.Conflict, "dnsmasq.service (from the dnsmasq package) is running") {
		t.Fatalf("GIVEN the package's dnsmasq on port 53: WHEN the page loads -> THEN the conflict is named; got %+v", d.DhcpServer)
	}
	_, err := r.s.DnsmasqAction(ctx, "restart", mgmt)
	if err == nil || !strings.Contains(err.Error(), "Address already in use") {
		t.Fatalf("GIVEN the port taken: WHEN Restart is pressed -> THEN the real reason comes back; got %v", err)
	}
	d, err = r.s.DnsmasqAction(ctx, "take-over", mgmt)
	if err != nil {
		t.Fatal(err)
	}
	calls := callsOf(r.host)
	for _, want := range []string{"systemctl disable --now dnsmasq.service", "systemctl mask dnsmasq.service"} {
		if !strings.Contains(calls, want) {
			t.Fatalf("take-over did not run %q", want)
		}
	}
	if d.DhcpServer.State != "active" || d.DhcpServer.Conflict != "" || r.host.UnitActive("dnsmasq.service") {
		t.Fatalf("GIVEN take-over: WHEN done -> THEN only Cortex's dnsmasq runs; got %+v", d.DhcpServer)
	}
}

func TestStartDnsmasqUpgradesOldUnit(t *testing.T) {
	ctx := context.Background()
	r := keptDnsmasqLan(t)
	old := strings.Replace(netcfg.RenderDnsmasqUnit(r.s.d.DnsmasqConf), "Type=forking\n", "", 1)
	if err := os.WriteFile(r.s.d.DnsmasqUnit, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	r.s.Heal(ctx)
	b, _ := os.ReadFile(r.s.d.DnsmasqUnit)
	if !strings.Contains(string(b), "Type=forking") || !strings.Contains(callsOf(r.host), "systemctl daemon-reload") {
		t.Fatalf("GIVEN the unit an older Cortex wrote: WHEN auto-heal runs -> THEN it is rewritten and systemd reloaded:\n%s", b)
	}
}

func TestLanDnsLoopRefused(t *testing.T) {
	ctx := context.Background()
	r := newRigWith(t, true, true)
	l := dnsmasqLan()
	l.DNS = []string{"10.42.0.1"}
	_, err := r.s.SetLan(ctx, l, mgmt)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "cannot be the router address 10.42.0.1") {
		t.Fatalf("GIVEN the router as its own upstream DNS: WHEN applied -> THEN refused; got %v", err)
	}
	// A config saved before the check (the NAS has one) is flagged.
	r.s.cfg.Lan = l
	d, _ := r.s.Get(ctx, mgmt)
	if !strings.Contains(strings.Join(d.Warnings, "\n"), "LAN clients cannot look up names") {
		t.Fatalf("GIVEN a stored DNS loop: WHEN the page loads -> THEN it is flagged; got %v", d.Warnings)
	}
}

func TestRoutingStatusAndRepair(t *testing.T) {
	ctx := context.Background()
	r := keptDnsmasqLan(t)
	d, _ := r.s.Get(ctx, mgmt)
	if *d.Routing != (types.GatewayRouting{IPForward: true, Persisted: true, Nat: true, Forward: true, Sharing: true}) {
		t.Fatalf("GIVEN a kept LAN: WHEN the page loads -> THEN forwarding (persisted), NAT and forward rules are on; got %+v", *d.Routing)
	}
	if b, _ := os.ReadFile(r.s.d.SysctlConf); !strings.Contains(string(b), "net.ipv4.ip_forward=1") {
		t.Fatalf("forwarding is not persisted in sysctl.d")
	}

	_ = os.WriteFile(r.host.Fwd, []byte("0\n"), 0o644)
	r.host.mu.Lock()
	r.host.chains = map[string][]string{} // NAT flushed
	r.host.mu.Unlock()
	d, _ = r.s.Get(ctx, mgmt)
	if d.Routing.IPForward || d.Routing.Nat || d.ForwardRules {
		t.Fatalf("GIVEN forwarding off and NAT gone: WHEN the page loads -> THEN both show as missing; got %+v", *d.Routing)
	}
	d, err := r.s.RepairRouting(ctx, mgmt)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Routing.IPForward || !d.Routing.Nat || !d.ForwardRules || !strings.Contains(callsOf(r.host), "sysctl -w net.ipv4.ip_forward=1") {
		t.Fatalf("GIVEN them missing: WHEN Repair is pressed -> THEN they are back; got %+v", *d.Routing)
	}
}

func TestIsolatedLan(t *testing.T) {
	ctx := context.Background()
	r := keptDnsmasqLan(t)
	l := dnsmasqLan()
	l.Isolated = true
	d, err := r.s.SetLan(ctx, l, mgmt)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.host.ForwardRules()) != 0 || len(r.host.Chain("nat", "POSTROUTING")) != 0 {
		t.Fatalf("GIVEN sharing off: WHEN applied -> THEN no NAT and no forward accept; got %v %v", r.host.ForwardRules(), r.host.Chain("nat", "POSTROUTING"))
	}
	if d.Routing.Sharing || !d.ForwardRules || d.DhcpServer.State != "active" {
		t.Fatalf("GIVEN sharing off: WHEN the page loads -> THEN it reads as isolated, not broken, and DHCP keeps running; got %+v", *d.Routing)
	}
	if _, err := os.Stat(r.s.d.SysctlConf); !os.IsNotExist(err) {
		t.Fatalf("an isolated LAN does not need forwarding persisted")
	}
	r.fire() // not kept: sharing comes back
	if len(r.host.Chain("nat", "POSTROUTING")) != 1 {
		t.Fatalf("GIVEN isolation not kept: WHEN reverted -> THEN NAT is back")
	}
}

func TestForwardWarning(t *testing.T) {
	testCases := []struct {
		name     string
		dropNat  bool
		noIpt    bool
		want     string
		wantNone bool
	}{
		{name: "GIVEN the rules in place: WHEN the page loads -> THEN no forward warning", wantNone: true},
		{name: "GIVEN the NAT rule deleted: WHEN the page loads -> THEN the rules are missing", dropNat: true, want: "The forward or NAT rules are missing"},
		{name: "GIVEN no iptables on the host: WHEN the page loads -> THEN it says to install iptables", noIpt: true, want: "iptables is not installed"},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			r := keptDnsmasqLan(t)
			if tc.dropNat {
				r.host.Fail["iptables -t nat -C POSTROUTING"] = errors.New("exit status 1")
			}
			if tc.noIpt {
				r.host.Fail["iptables"] = errors.New("sudo: iptables: command not found")
			}
			d, _ := r.s.Get(ctx, mgmt)
			all := strings.Join(d.Warnings, "\n")
			if tc.wantNone {
				if strings.Contains(all, "NAT rules") || strings.Contains(all, "iptables") {
					t.Fatalf("warnings %v", d.Warnings)
				}
				return
			}
			if !strings.Contains(all, tc.want) {
				t.Fatalf("want %q in %v", tc.want, d.Warnings)
			}
		})
	}
}
