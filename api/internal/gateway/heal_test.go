package gateway

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/netcfg"
)

func healed(r *rig) string {
	var b strings.Builder
	for _, e := range r.s.autoHeal().Events {
		b.WriteString(e.Action + "\n")
	}
	return b.String()
}

// TestHealTheNASEvening replays the whole evening at once: package dnsmasq
// on port 53, Cortex's killed, its config file deleted, the LAN DNS
// pointing at the router, the LAN address flushed and the hostname missing
// from /etc/hosts. One pass puts it all back.
func TestHealTheNASEvening(t *testing.T) {
	ctx := context.Background()
	r := keptDnsmasqLan(t)
	r.s.cfg.Lan.DNS = []string{"10.42.0.1"} // saved before the loop check existed
	r.host.RunDistroDnsmasq()
	_ = os.Remove(r.s.d.DnsmasqConf)
	r.host.mu.Lock()
	r.host.Flushed[FakeUsbNIC] = true
	r.host.mu.Unlock()
	_ = os.WriteFile(r.s.d.HostsFile, []byte("127.0.0.1 localhost\n"), 0o644)

	if n := r.s.Heal(ctx); n < 4 {
		t.Fatalf("GIVEN everything broken: WHEN auto-heal runs -> THEN it repairs each piece; %d repairs:\n%s", n, healed(r))
	}
	d, _ := r.s.Get(ctx, mgmt)
	conf, _ := os.ReadFile(r.s.d.DnsmasqConf)
	hosts, _ := os.ReadFile(r.s.d.HostsFile)
	steps := []struct {
		then string
		ok   bool
	}{
		{"the package's dnsmasq is stopped and masked", !r.host.UnitActive("dnsmasq.service") && strings.Contains(callsOf(r.host), "systemctl mask dnsmasq.service")},
		{"Cortex's DHCP server runs", d.DhcpServer.State == "active" && d.DhcpServer.Conflict == ""},
		{"the LAN DNS is the WAN's, not the router", strings.Join(d.Lan.DNS, ",") == "8.8.8.8,8.8.4.4" && strings.Contains(string(conf), "server=8.8.8.8")},
		{"the LAN port has its router address", strings.Contains(strings.Join(link(d, FakeUsbNIC).Addresses, ","), "10.42.0.1/24")},
		{"the hostname resolves for sudo", strings.Contains(string(hosts), "127.0.1.1\tnas")},
		{"the page has no warnings left", len(d.Warnings) == 0},
		{"the stored DNS survives a restart", func() bool { b, _ := os.ReadFile(r.state); return strings.Contains(string(b), "8.8.8.8") }()},
	}
	for _, c := range steps {
		t.Run("GIVEN the NAS evening: WHEN auto-heal runs -> THEN "+c.then, func(t *testing.T) {
			if !c.ok {
				t.Fatalf("not healed; events:\n%s\nwarnings: %v", healed(r), d.Warnings)
			}
		})
	}
	if n := r.s.Heal(ctx); n != 0 {
		t.Fatalf("GIVEN everything healed: WHEN it runs again -> THEN it does nothing; got:\n%s", healed(r))
	}
}

func TestHealRestartsDnsmasqWithBackoff(t *testing.T) {
	ctx := context.Background()
	r := keptDnsmasqLan(t)
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	r.s.d.Now = func() time.Time { return now }
	restart := "systemctl restart " + netcfg.DnsmasqUnitName
	kill := func() {
		r.host.mu.Lock()
		delete(r.host.units, netcfg.DnsmasqUnitName) // killall dnsmasq
		r.host.mu.Unlock()
	}
	kill()
	before := countCalls(r.host, restart)
	r.s.Heal(ctx)
	if countCalls(r.host, restart) != before+1 || !r.host.UnitActive(netcfg.DnsmasqUnitName) {
		t.Fatalf("GIVEN Cortex's dnsmasq killed: WHEN auto-heal runs -> THEN it is started again")
	}
	kill()
	now = now.Add(time.Minute)
	r.s.Heal(ctx)
	if countCalls(r.host, restart) != before+1 {
		t.Fatalf("GIVEN a restart a minute ago: WHEN it dies again -> THEN auto-heal waits %s", healRetry)
	}
	now = now.Add(healRetry)
	r.s.Heal(ctx)
	if !r.host.UnitActive(netcfg.DnsmasqUnitName) {
		t.Fatalf("GIVEN the wait over: WHEN auto-heal runs -> THEN it starts it again")
	}
}

func TestHealStandsDown(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		given string
		setup func(*rig)
	}{
		{"auto-heal switched off", func(r *rig) {
			if _, err := r.s.SetAutoHeal(ctx, false, mgmt); err != nil {
				t.Fatal(err)
			}
		}},
		{"a change waiting for confirmation", func(r *rig) {
			l := dnsmasqLan()
			l.PoolSize = 50
			if _, err := r.s.SetLan(ctx, l, mgmt); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN the package's dnsmasq takes port 53 -> THEN auto-heal leaves it alone", func(t *testing.T) {
			r := keptDnsmasqLan(t)
			c.setup(r)
			r.host.RunDistroDnsmasq()
			if n := r.s.Heal(ctx); n != 0 || !r.host.UnitActive("dnsmasq.service") {
				t.Fatalf("healed %d:\n%s", n, healed(r))
			}
		})
	}
	r := keptDnsmasqLan(t)
	d, _ := r.s.SetAutoHeal(ctx, false, mgmt)
	b, _ := os.ReadFile(r.state)
	if d.AutoHeal.Enabled || !strings.Contains(string(b), `"noAutoHeal": true`) {
		t.Fatalf("GIVEN auto-heal off: WHEN saved -> THEN it stays off after a restart")
	}
}

func TestHealEventsAreCapped(t *testing.T) {
	r := newRig(t, false)
	for i := 0; i < maxHealEvents+5; i++ {
		r.s.healEvent(true, "repair %d", i)
	}
	ev := r.s.autoHeal().Events
	if len(ev) != maxHealEvents || ev[0].Action != "repair 24" || ev[0] == (types.HealEvent{}) {
		t.Fatalf("GIVEN many repairs: WHEN listed -> THEN the newest %d come first; got %d, first %+v", maxHealEvents, len(ev), ev[0])
	}
}

func TestHealLanAddress(t *testing.T) {
	ctx := context.Background()
	r := keptDnsmasqLan(t)
	r.host.mu.Lock()
	r.host.Flushed[FakeUsbNIC] = true // ip addr flush dev <lan>
	r.host.mu.Unlock()
	r.s.Heal(ctx)
	d, _ := r.s.Get(ctx, mgmt)
	if !strings.Contains(strings.Join(link(d, FakeUsbNIC).Addresses, ","), "10.42.0.1/24") || !strings.Contains(healed(r), "had lost 10.42.0.1/24") {
		t.Fatalf("GIVEN the LAN address flushed: WHEN auto-heal runs -> THEN networkd puts it back; events:\n%s", healed(r))
	}
}
