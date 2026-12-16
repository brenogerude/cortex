package gateway

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"cortex/api/internal/types"
)

func upstream(r *rig) string {
	b, _ := os.ReadFile(r.s.d.DnsmasqConf)
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "server="); ok {
			out = append(out, v)
		}
	}
	return strings.Join(out, ",")
}

func containerLan(backup ...string) *types.LanConfig {
	l := dnsmasqLan()
	l.DNS, l.DNSContainer, l.DNSBackup = nil, "adguard", backup
	return l
}

// onAdguard is a kept LAN whose DNS is the AdGuard container.
func onAdguard(t *testing.T, backup ...string) *rig {
	t.Helper()
	r := newRigWith(t, true, true)
	ctx := context.Background()
	if _, err := r.s.SetLan(ctx, containerLan(backup...), mgmt); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.Confirm(ctx, mgmt); err != nil {
		t.Fatal(err)
	}
	if got := upstream(r); got != "172.18.0.53" {
		t.Fatalf("GIVEN AdGuard chosen: WHEN saved -> THEN dnsmasq asks its address; got %q", got)
	}
	return r
}

func TestFollowDNS(t *testing.T) {
	ok := FakeDNS{Running: true, IP: "172.18.0.53"}
	down, mute, loops, moved := ok, ok, ok, ok
	down.Running, mute.Mute, loops.Loops, moved.IP = false, true, true, "172.18.0.99"
	cases := []struct {
		given, then string
		backup      []string
		states      []FakeDNS // one pass each
		want        string
		warn, event string
	}{
		{"a working container", "nothing changes", []string{"8.8.8.8"}, []FakeDNS{ok}, "172.18.0.53", "", ""},
		{"a new address", "it is followed", nil, []FakeDNS{moved}, "172.18.0.99", "", "adguard has a new address"},
		{"a stopped container and a backup", "only the backup is asked", []string{"8.8.8.8", "1.1.1.1"}, []FakeDNS{down}, "8.8.8.8,1.1.1.1", "nothing is filtered", "adguard is not running: the LAN's DNS is now its backup"},
		{"a silent container and a backup", "the backup is asked", []string{"8.8.8.8"}, []FakeDNS{mute}, "8.8.8.8", "does not answer DNS", "its backup"},
		{"a container that asks this router", "the backup is asked", []string{"8.8.8.8"}, []FakeDNS{loops, loops}, "8.8.8.8", "around in circles", "its backup"},
		{"a container back at another address", "the LAN is back on it", []string{"8.8.8.8"}, []FakeDNS{down, moved}, "172.18.0.99", "", "adguard answers DNS again"},
		{"a silent container and no backup", "it stays and the page warns", nil, []FakeDNS{mute}, "172.18.0.53", "no backup DNS", ""},
		{"a stopped container and no backup", "it stays and the page warns", nil, []FakeDNS{down}, "172.18.0.53", "no backup DNS", ""},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN the minute passes -> THEN "+c.then, func(t *testing.T) {
			r, ctx := onAdguard(t, c.backup...), context.Background()
			restarts := countCalls(r.host, "systemctl restart cortex-dnsmasq.service")
			for _, d := range c.states {
				r.host.SetDNS(d)
				r.s.FollowDNS(ctx)
			}
			d, _ := r.s.Get(ctx, mgmt)
			warns := strings.Join(d.Warnings, "\n")
			if got := upstream(r); got != c.want || strings.Join(d.Lan.DNS, ",") != c.want {
				t.Errorf("dnsmasq asks %q, the page says %v, want %s", got, d.Lan.DNS, c.want)
			}
			if (c.warn == "") != (warns == "") || !strings.Contains(warns, c.warn) {
				t.Errorf("warnings %q, want %q", warns, c.warn)
			}
			if ev := healed(r); (c.event == "") != (ev == "") || !strings.Contains(ev, c.event) {
				t.Errorf("events %q, want %q", ev, c.event)
			}
			if c.event == "" && countCalls(r.host, "systemctl restart cortex-dnsmasq.service") != restarts {
				t.Error("dnsmasq was restarted for nothing")
			}
			r.s.Heal(ctx)
			if got := upstream(r); got != c.want {
				t.Errorf("auto-heal undid it: %q", got)
			}
		})
	}
}

func TestFollowDNSWaits(t *testing.T) {
	r, ctx := onAdguard(t, "8.8.8.8"), context.Background()
	l := containerLan("8.8.8.8")
	l.LeaseMinutes = 60
	if _, err := r.s.SetLan(ctx, l, mgmt); err != nil {
		t.Fatal(err)
	}
	r.host.SetDNS(FakeDNS{})
	r.s.FollowDNS(ctx)
	if got := upstream(r); got != "172.18.0.53" {
		t.Fatalf("GIVEN a change waiting to be kept: WHEN the minute passes -> THEN nothing is touched; got %q", got)
	}
}

func TestSetLanContainer(t *testing.T) {
	ok := FakeDNS{Running: true, IP: "172.18.0.53"}
	cases := []struct {
		given, then string
		dns         FakeDNS
		edit        func(*types.LanConfig)
		want        string // the refusal
	}{
		{"a container that does not exist", "refused", ok, func(l *types.LanConfig) { l.DNSContainer = "pihole" }, "no container pihole"},
		{"an option for a name", "refused", ok, func(l *types.LanConfig) { l.DNSContainer = "--size" }, "not a container name"},
		{"a stopped container", "refused", FakeDNS{IP: "172.18.0.53"}, nil, "not running"},
		{"a silent container", "refused", FakeDNS{Running: true, Mute: true, IP: "172.18.0.53"}, nil, "does not answer DNS"},
		{"a container that asks this router", "refused", FakeDNS{Running: true, Loops: true, IP: "172.18.0.53"}, nil, "around in circles"},
		{"a container on the host's network", "refused", FakeDNS{Running: true}, nil, "no address of its own"},
		{"a router that answers no DNS", "refused", ok, func(l *types.LanConfig) { l.LocalDNS = false }, "while the router answers DNS"},
		{"the router as its backup", "refused", ok, func(l *types.LanConfig) { l.DNSBackup = []string{"10.42.0.1"} }, "router address"},
		{"a backup that is no address", "refused", ok, func(l *types.LanConfig) { l.DNSBackup = []string{"dns.google"} }, "not an IPv4"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN it is chosen -> THEN "+c.then, func(t *testing.T) {
			r := newRigWith(t, true, true)
			r.host.SetDNS(c.dns)
			l := containerLan("8.8.8.8")
			if c.edit != nil {
				c.edit(l)
			}
			if _, err := r.s.SetLan(context.Background(), l, mgmt); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v", err)
			}
		})
	}
	t.Run("GIVEN the container in use is down: WHEN another LAN setting changes -> THEN it is saved, on the backup", func(t *testing.T) {
		r, ctx := onAdguard(t), context.Background()
		r.host.SetDNS(FakeDNS{})
		l := containerLan("9.9.9.9")
		l.LeaseMinutes = 60
		if d, err := r.s.SetLan(ctx, l, mgmt); err != nil || !d.Lan.DNSOnBackup || upstream(r) != "9.9.9.9" {
			t.Fatalf("%v, asks %s", err, upstream(r))
		}
	})
	t.Run("GIVEN a container: WHEN addresses are typed instead -> THEN nothing of it stays", func(t *testing.T) {
		r := onAdguard(t, "8.8.8.8")
		l := dnsmasqLan()
		l.DNSBackup = []string{"8.8.8.8"}
		if d, err := r.s.SetLan(context.Background(), l, mgmt); err != nil || d.Lan.DNSContainer != "" || d.Lan.DNSBackup != nil || upstream(r) != "192.168.1.100" {
			t.Fatalf("%v %+v", err, d.Lan)
		}
	})
}

func TestDnsServers(t *testing.T) {
	r := onAdguard(t)
	// The router's dnsmasq, AdGuard's published port, systemd-resolved and
	// something on port 5353.
	r.udp = "  sl  local_address rem_address   st\n" +
		"  1: 01002A0A:0035 00000000:0000 07\n  2: 6401A8C0:0035 00000000:0000 07\n" +
		"  3: 3500007F:0035 00000000:0000 07\n  4: 00000000:14E9 00000000:0000 07\n"
	got := r.s.DnsServers(context.Background()).Servers
	want := []types.DnsServer{{Name: "adguard", Container: true, Address: "172.18.0.53"},
		{Name: "systemd-resolved", Address: "127.0.0.53", Problem: "does not answer DNS"}}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("GIVEN two servers besides ours: WHEN listed -> THEN both, with what they answer; got %+v", got)
	}
}
