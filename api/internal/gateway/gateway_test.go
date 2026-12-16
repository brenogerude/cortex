package gateway

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/netcfg"
)

const mgmt = "192.168.1.100"

// test-only keypair, generated for this test
const wgConf = "[Interface]\nPrivateKey = 0NfxBhR0F0XKfDQNJWCpZfAt0QQYe8azBIvoU1u2AEg=\nAddress = 10.64.1.2/32\n[Peer]\nPublicKey = T3wstyALUeWYrwxIXjIevfA7jMMc2lFlAeDhZq0iT0M=\nEndpoint = vpn.example.net:51820\n"

type rig struct {
	s     *Service
	host  *FakeHost
	dir   string
	fire  func() // fires the pending revert timer
	state string
	etc   string // where the dnsmasq files go
	avahi bool   // avahi-daemon is installed
	udp   string // stands in for /proc/net/udp
}

func newRig(t *testing.T, withNIC bool) *rig { return newRigWith(t, withNIC, false) }

// newRigWith can give the host dnsmasq; its files go under the temp dir.
func newRigWith(t *testing.T, withNIC, dnsmasq bool) *rig {
	t.Helper()
	dir := t.TempDir()
	r := &rig{dir: filepath.Join(dir, "net"), state: filepath.Join(dir, "gateway.json"), etc: dir}
	r.host = NewFakeHost(r.dir, filepath.Join(dir, "usb"), filepath.Join(dir, "sys"), withNIC)
	r.host.Fwd = filepath.Join(dir, "ip_forward")
	_ = os.WriteFile(r.host.Fwd, []byte("1\n"), 0o644)
	r.s = New(Deps{Run: r.host.Run, LookupDNS: r.host.LookupDNS, ReadFile: r.read, NetDir: r.dir, SysNet: filepath.Join(dir, "sys"), Devfreq: filepath.Join(dir, "devfreq"), SysUSB: filepath.Join(dir, "usb"), StateFile: r.state,
		DnsmasqConf: filepath.Join(dir, "cortex-dnsmasq.conf"), DnsmasqUnit: filepath.Join(dir, "cortex-dnsmasq.service"),
		LeaseFile: filepath.Join(dir, "leases"), HasDnsmasq: func() bool { return dnsmasq },
		SysctlConf: filepath.Join(dir, "90-cortex-forward.conf"), ForwardProc: r.host.Fwd, HostsFile: r.hosts(dir),
		AvahiConf: SeedAvahiConf(dir), HasAvahi: func() bool { return r.avahi }, Uptime: r.host.Uptime, Sleep: func(time.Duration) {},
		Hostname:  func() (string, error) { return "nas", nil },
		WriteFile: func(p string, b []byte, m os.FileMode) error { return os.WriteFile(p, b, m) },
		AfterFunc: func(_ time.Duration, f func()) func() bool {
			r.fire = f
			return func() bool { r.fire = nil; return true }
		},
		Now: func() time.Time { return time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC) }})
	return r
}

func (r *rig) read(p string) ([]byte, error) {
	if p == "/proc/net/udp" {
		return []byte(r.udp), nil
	}
	return os.ReadFile(p)
}

// hosts seeds a hosts file that already names the fake's host.
func (r *rig) hosts(dir string) string {
	p := filepath.Join(dir, "hosts")
	_ = os.WriteFile(p, []byte("127.0.0.1 localhost\n127.0.1.1 nas\n"), 0o644)
	return p
}

func (r *rig) file(name string) string {
	b, _ := os.ReadFile(filepath.Join(r.dir, filepath.Base(name)))
	return string(b)
}

func lan(iface string) *types.LanConfig {
	return &types.LanConfig{Iface: iface, Address: "10.42.0.1/24", Dhcp: true, DNS: []string{"192.168.1.100"}}
}

func TestGet(t *testing.T) {
	r := newRig(t, false)
	d, err := r.s.Get(context.Background(), mgmt)
	if err != nil {
		t.Fatal(err)
	}
	end1 := d.Links[0]
	cases := []struct {
		given, then string
		got, want   any
	}{
		{"the NAS with Docker", "veth, docker bridges and lo are hidden", d.HiddenLinks, 5},
		{"the NAS", "end1 is the WAN and the management link", [2]any{end1.Role, end1.Management}, [2]any{"wan", true}},
		{"the NAS", "end1 cannot become the LAN", end1.LanBlocked != "", true},
		{"the NAS", "the default gateway is read", d.DefaultGateway, "192.168.1.1"},
		{"a Realtek adapter in CD mode", "it is reported", len(d.UsbIssues), 1},
		{"no LAN", "forwarding needs no rule", d.ForwardRules, true},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN the page loads -> THEN "+c.then, func(t *testing.T) {
			if c.got != c.want {
				t.Fatalf("got %v want %v", c.got, c.want)
			}
		})
	}
}

func TestSwitchUsb(t *testing.T) {
	r := newRig(t, false)
	d, err := r.s.SwitchUsb(context.Background(), "2-1", mgmt)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("GIVEN the adapter in CD mode: WHEN switched -> THEN it shows up as a USB Ethernet link", func(t *testing.T) {
		if len(d.UsbIssues) != 0 || d.Links[len(d.Links)-1].Name != FakeUsbNIC || d.Links[len(d.Links)-1].Kind != "usb-ethernet" {
			t.Fatalf("got %+v", d)
		}
	})
	t.Run("GIVEN no adapter at that path: WHEN switched -> THEN not found", func(t *testing.T) {
		if _, err := r.s.SwitchUsb(context.Background(), "9-9", mgmt); !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestSetLanRefusals(t *testing.T) {
	cases := []struct {
		given, then string
		lan         types.LanConfig
		msg         string
	}{
		{"the WAN interface", "the default route link is refused", types.LanConfig{Iface: "end1", Address: "10.42.0.1/24"}, "default route"},
		{"a Docker bridge", "only physical ports qualify", types.LanConfig{Iface: "docker0", Address: "10.42.0.1/24"}, "physical Ethernet"},
		{"a missing interface", "it is refused", types.LanConfig{Iface: "eth7", Address: "10.42.0.1/24"}, "does not exist"},
		{"the WAN subnet", "the overlap is named", types.LanConfig{Iface: FakeUsbNIC, Address: "192.168.1.1/24"}, "overlaps"},
		{"a Docker subnet", "the overlap is named", types.LanConfig{Iface: FakeUsbNIC, Address: "172.17.5.1/24"}, "overlaps 172.17.0.0/16"},
		{"a public address", "it is refused", types.LanConfig{Iface: FakeUsbNIC, Address: "8.8.8.1/24"}, "not a private"},
		{"the network address", "it is refused", types.LanConfig{Iface: FakeUsbNIC, Address: "10.42.0.0/24"}, "network or broadcast"},
		{"a /8", "too big a subnet is refused", types.LanConfig{Iface: FakeUsbNIC, Address: "10.0.0.1/8"}, "/16 and /29"},
		{"DHCP with no DNS", "clients need a resolver", types.LanConfig{Iface: FakeUsbNIC, Address: "10.42.0.1/24", Dhcp: true}, "DNS server"},
		{"a pool past the subnet", "it is refused", types.LanConfig{Iface: FakeUsbNIC, Address: "10.42.0.1/24", Dhcp: true, DNS: []string{"1.1.1.1"}, PoolOffset: 200, PoolSize: 100}, "must fit"},
		{"a reservation outside the LAN", "it is refused", types.LanConfig{Iface: FakeUsbNIC, Address: "10.42.0.1/24", Reservations: []types.DhcpReservation{{MAC: "02:00:00:00:00:07", IP: "10.43.0.5"}}}, "must be a client address"},
		{"a bad MAC", "it is refused", types.LanConfig{Iface: FakeUsbNIC, Address: "10.42.0.1/24", Reservations: []types.DhcpReservation{{MAC: "zz", IP: "10.42.0.5"}}}, "not a MAC"},
		{"a 2-minute DHCP lease", "too short a lease is refused", types.LanConfig{Iface: FakeUsbNIC, Address: "10.42.0.1/24", Dhcp: true, DNS: []string{"1.1.1.1"}, LeaseMinutes: 2}, "lease time"},
		{"a 30-day DHCP lease", "too long a lease is refused", types.LanConfig{Iface: FakeUsbNIC, Address: "10.42.0.1/24", Dhcp: true, DNS: []string{"1.1.1.1"}, LeaseMinutes: 30 * 1440}, "lease time"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN set as the LAN -> THEN "+c.then, func(t *testing.T) {
			r := newRig(t, true)
			l := c.lan
			_, err := r.s.SetLan(context.Background(), &l, mgmt)
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.msg) {
				t.Fatalf("err = %v, want %q", err, c.msg)
			}
			if r.file(netcfg.LANFile()) != "" {
				t.Fatal("a file was written")
			}
		})
	}
}

func TestSetLanApplyConfirmRevert(t *testing.T) {
	ctx := context.Background()
	t.Run("GIVEN the USB NIC: WHEN set as the LAN -> THEN the file, forward rules and a pending confirm exist", func(t *testing.T) {
		r := newRig(t, true)
		d, err := r.s.SetLan(ctx, lan(FakeUsbNIC), mgmt)
		if err != nil {
			t.Fatal(err)
		}
		f := r.file(netcfg.LANFile())
		if !strings.Contains(f, "Address=10.42.0.1/24") || !strings.Contains(f, "PoolOffset=100") || !strings.Contains(f, "PoolSize=100") {
			t.Fatalf("file:\n%s", f)
		}
		if d.Pending == nil || d.Pending.Deadline != "2026-11-15T12:01:30Z" || len(r.host.ForwardRules()) != 2 || !d.ForwardRules {
			t.Fatalf("pending %+v rules %v", d.Pending, r.host.ForwardRules())
		}
		if len(d.Clients) != 3 || d.Clients[0].Hostname != "pixel-8" || !d.Clients[0].Reachable {
			t.Fatalf("clients %+v", d.Clients)
		}
		if _, err := r.s.SetLan(ctx, lan(FakeUsbNIC), mgmt); !errors.Is(err, ErrPending) {
			t.Fatalf("second change while pending: %v", err)
		}
		if d, _ = r.s.Confirm(ctx, mgmt); d.Pending != nil || r.fire != nil {
			t.Fatal("confirm left the change pending")
		}
	})
	t.Run("GIVEN an applied LAN: WHEN the confirm window passes -> THEN the file and rules are gone again", func(t *testing.T) {
		r := newRig(t, true)
		if _, err := r.s.SetLan(ctx, lan(FakeUsbNIC), mgmt); err != nil {
			t.Fatal(err)
		}
		r.fire()
		d, _ := r.s.Get(ctx, mgmt)
		if r.file(netcfg.LANFile()) != "" || d.Lan != nil || d.Pending != nil || len(r.host.ForwardRules()) != 0 {
			t.Fatalf("not reverted: lan=%v rules=%v", d.Lan, r.host.ForwardRules())
		}
	})
	t.Run("GIVEN networkd refuses the reload: WHEN set -> THEN the error is returned and nothing stays", func(t *testing.T) {
		r := newRig(t, true)
		r.host.Fail["networkctl reconfigure"] = errors.New("exit status 1")
		if _, err := r.s.SetLan(ctx, lan(FakeUsbNIC), mgmt); err == nil {
			t.Fatal("no error")
		}
		d, _ := r.s.Get(ctx, mgmt)
		if r.file(netcfg.LANFile()) != "" || d.Lan != nil || d.Pending != nil {
			t.Fatal("left a half-applied LAN")
		}
	})
}

func TestVpnAndPolicies(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, true)
	confirm := func() {
		t.Helper()
		if _, err := r.s.Confirm(ctx, mgmt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.s.SetPolicies(ctx, []types.VpnPolicy{{Address: "10.42.0.101", Enabled: true}}, mgmt); !errors.Is(err, ErrInvalid) {
		t.Fatalf("policies before LAN: %v", err)
	}
	if _, err := r.s.SetLan(ctx, lan(FakeUsbNIC), mgmt); err != nil {
		t.Fatal(err)
	}
	confirm()
	d, err := r.s.SetVpn(ctx, types.VpnRequest{Enabled: true, KillSwitch: true, WireGuard: wgConf}, mgmt)
	if err != nil {
		t.Fatal(err)
	}
	confirm()
	cases := []struct {
		given, then string
		ok          bool
	}{
		{"a pasted config", "the netdev routes into the tunnel table", strings.Contains(r.file(netcfg.VPNNetdevFile()), "RouteTable=51820")},
		{"a pasted config", "the page never sees the private key", !strings.Contains(strings.Join([]string{d.Vpn.PublicKey, d.Vpn.Endpoint, d.Vpn.Address}, " "), "yAnz5")},
		{"a pasted config", "the tunnel is up with its address", d.Vpn.LinkUp && d.Vpn.Address == "10.64.1.2/32"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN the VPN is set -> THEN "+c.then, func(t *testing.T) {
			if !c.ok {
				t.Fail()
			}
		})
	}
	refusals := []struct {
		given string
		ps    []types.VpnPolicy
		msg   string
	}{
		{"an address off the LAN", []types.VpnPolicy{{Address: "192.168.1.50", Enabled: true}}, "not a client address"},
		{"the router itself", []types.VpnPolicy{{Address: "10.42.0.1", Enabled: true}}, "not a client address"},
		{"a duplicate", []types.VpnPolicy{{Address: "10.42.0.9"}, {Address: "10.42.0.9"}}, "twice"},
	}
	for _, c := range refusals {
		t.Run("GIVEN "+c.given+": WHEN saved as a VPN rule -> THEN it is refused", func(t *testing.T) {
			if _, err := r.s.SetPolicies(ctx, c.ps, mgmt); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.msg) {
				t.Fatalf("err = %v", err)
			}
		})
	}
	d, err = r.s.SetPolicies(ctx, []types.VpnPolicy{{Name: "phone", Address: "10.42.0.101", Enabled: true}, {Name: "tv", Address: "10.42.0.102"}}, mgmt)
	if err != nil {
		t.Fatal(err)
	}
	confirm()
	f := r.file(netcfg.LANFile())
	t.Run("GIVEN the phone on and the tv off: WHEN saved -> THEN only the phone gets a rule, behind the kill switch", func(t *testing.T) {
		if !strings.Contains(f, "From=10.42.0.101/32") || strings.Contains(f, "10.42.0.102/32") || !strings.Contains(f, "Type=unreachable") {
			t.Fatalf("file:\n%s", f)
		}
		via := map[string]string{}
		for _, c := range d.Clients {
			via[c.IP] = c.Via
		}
		if via["10.42.0.101"] != "vpn" || via["10.42.0.102"] != "wan" {
			t.Fatalf("via %v", via)
		}
	})
	if _, err := r.s.SetVpn(ctx, types.VpnRequest{Enabled: false}, mgmt); err != nil {
		t.Fatal(err)
	}
	t.Run("GIVEN rules for the phone: WHEN the VPN is turned off -> THEN the tunnel files and rules go, the stored config stays", func(t *testing.T) {
		if r.file(netcfg.VPNNetdevFile()) != "" || strings.Contains(r.file(netcfg.LANFile()), "RoutingPolicyRule") {
			t.Fatal("tunnel still rendered")
		}
		d, _ := r.s.Get(ctx, mgmt)
		if !d.Vpn.Configured || d.Vpn.Enabled || len(d.Policies) != 2 {
			t.Fatalf("vpn %+v policies %v", d.Vpn, d.Policies)
		}
	})
	t.Run("GIVEN a saved config: WHEN the service restarts -> THEN it is loaded from the state file", func(t *testing.T) {
		s2 := New(Deps{Run: r.host.Run, NetDir: r.dir, SysUSB: filepath.Join(filepath.Dir(r.dir), "usb"), StateFile: r.state})
		d, _ := s2.Get(ctx, mgmt)
		if d.Lan == nil || !d.Vpn.Configured || len(d.Policies) != 2 {
			t.Fatalf("got %+v", d)
		}
	})
}

func dnsmasqLan() *types.LanConfig {
	l := lan(FakeUsbNIC)
	l.DhcpServer, l.LocalDNS = "dnsmasq", true
	l.Reservations = []types.DhcpReservation{{Name: "phone", MAC: "02-00-00-00-00-07", IP: "10.42.0.20"}}
	return l
}

func TestSetLanDnsmasqAndNat(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name  string
		check func(t *testing.T, r *rig, d types.GatewayData)
	}{
		{"GIVEN dnsmasq installed: WHEN the LAN is applied with dnsmasq -> THEN networkd only addresses it and Cortex's dnsmasq runs",
			func(t *testing.T, r *rig, d types.GatewayData) {
				lanFile := r.file(netcfg.LANFile())
				conf, _ := os.ReadFile(filepath.Join(r.etc, "cortex-dnsmasq.conf"))
				unit, _ := os.ReadFile(filepath.Join(r.etc, "cortex-dnsmasq.service"))
				if strings.Contains(lanFile, "DHCPServer") || !strings.Contains(string(conf), "dhcp-host=02:00:00:00:00:07,10.42.0.20,phone") ||
					!strings.Contains(string(unit), "--conf-file="+filepath.Join(r.etc, "cortex-dnsmasq.conf")) {
					t.Fatalf("lan:\n%s\nconf:\n%s\nunit:\n%s", lanFile, conf, unit)
				}
				if !r.host.UnitActive(netcfg.DnsmasqUnitName) || d.Lan.Wan != "end1" || d.Lan.DhcpServer != "dnsmasq" {
					t.Fatalf("unit %v lan %+v", r.host.UnitActive(netcfg.DnsmasqUnitName), d.Lan)
				}
			}},
		{"GIVEN the LAN applied: WHEN rules are read -> THEN the subnet is masqueraded out of the WAN only",
			func(t *testing.T, r *rig, d types.GatewayData) {
				nat := r.host.Chain("nat", "POSTROUTING")
				if len(nat) != 1 || nat[0] != "-s 10.42.0.0/24 -o end1 -m comment --comment cortex-gateway -j MASQUERADE" || !d.ForwardRules {
					t.Fatalf("nat %v forward %v", nat, d.ForwardRules)
				}
			}},
		{"GIVEN dnsmasq leases: WHEN the page loads -> THEN devices come from the lease file",
			func(t *testing.T, r *rig, d types.GatewayData) {
				_ = os.WriteFile(filepath.Join(r.etc, "leases"), []byte("1794800000 aa:bb:cc:dd:ee:01 10.42.0.123 laptop *\n"), 0o644)
				d, _ = r.s.Get(ctx, mgmt)
				found := false
				for _, c := range d.Clients {
					found = found || (c.IP == "10.42.0.123" && c.Hostname == "laptop" && c.Lease)
				}
				if !found {
					t.Fatalf("clients %+v", d.Clients)
				}
			}},
		{"GIVEN the LAN not kept: WHEN the confirm window ends -> THEN dnsmasq is stopped and its files and NAT rule go",
			func(t *testing.T, r *rig, d types.GatewayData) {
				r.fire()
				if r.host.UnitActive(netcfg.DnsmasqUnitName) || len(r.host.Chain("nat", "POSTROUTING")) != 0 {
					t.Fatalf("unit %v nat %v", r.host.UnitActive(netcfg.DnsmasqUnitName), r.host.Chain("nat", "POSTROUTING"))
				}
				if _, err := os.Stat(filepath.Join(r.etc, "cortex-dnsmasq.conf")); !os.IsNotExist(err) {
					t.Fatalf("conf left behind: %v", err)
				}
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRigWith(t, true, true)
			d, err := r.s.SetLan(ctx, dnsmasqLan(), mgmt)
			if err != nil {
				t.Fatal(err)
			}
			c.check(t, r, d)
		})
	}
}

func TestSetLanWanAndEngineRefusals(t *testing.T) {
	cases := []struct {
		name    string
		dnsmasq bool
		edit    func(l *types.LanConfig)
		want    string
	}{
		{"GIVEN end1 holds the default route: WHEN the USB port is picked as WAN -> THEN refused", true,
			func(l *types.LanConfig) { l.Wan = "enx-other" }, "cannot be the WAN"},
		{"GIVEN dnsmasq not installed: WHEN dnsmasq is picked -> THEN refused with where to get it", false,
			func(l *types.LanConfig) {}, "Dependencies page"},
		{"GIVEN local DNS: WHEN no upstream is given -> THEN refused", true,
			func(l *types.LanConfig) { l.Dhcp, l.DNS = false, nil }, "at least one DNS server"},
		{"GIVEN an unknown engine: WHEN applied -> THEN refused", true,
			func(l *types.LanConfig) { l.DhcpServer = "isc" }, "unknown DHCP server"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRigWith(t, true, c.dnsmasq)
			l := dnsmasqLan()
			c.edit(l)
			_, err := r.s.SetLan(context.Background(), l, mgmt)
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err %v", err)
			}
		})
	}
}

func TestGluetunBackend(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) *rig {
		r := newRigWith(t, true, true)
		if _, err := r.s.SetLan(ctx, dnsmasqLan(), mgmt); err != nil {
			t.Fatal(err)
		}
		if _, err := r.s.Confirm(ctx, mgmt); err != nil {
			t.Fatal(err)
		}
		if _, err := r.s.SetVpn(ctx, types.VpnRequest{Backend: "gluetun", Container: "gluetun", Network: "vpn", Enabled: true, KillSwitch: true}, mgmt); err != nil {
			t.Fatal(err)
		}
		if _, err := r.s.Confirm(ctx, mgmt); err != nil {
			t.Fatal(err)
		}
		if _, err := r.s.SetPolicies(ctx, []types.VpnPolicy{{Name: "phone", Address: "10.42.0.20", Enabled: true}}, mgmt); err != nil {
			t.Fatal(err)
		}
		return r
	}
	cases := []struct {
		name  string
		check func(t *testing.T, r *rig)
	}{
		{"GIVEN Gluetun on the vpn network: WHEN the phone is routed -> THEN table 51820 points at the container and the policy rule exists",
			func(t *testing.T, r *rig) {
				lanFile := r.file(netcfg.LANFile())
				if r.host.Route("51820") != "default via 172.20.0.2 dev br-000000000002" || !strings.Contains(lanFile, "From=10.42.0.20/32") ||
					!strings.Contains(lanFile, "Type=unreachable") {
					t.Fatalf("route %q lan\n%s", r.host.Route("51820"), lanFile)
				}
				if r.file(netcfg.VPNNetdevFile()) != "" {
					t.Fatal("a WireGuard netdev was written for Gluetun")
				}
			}},
		{"GIVEN Gluetun: WHEN rules are read -> THEN the LAN is masqueraded to the bridge and Gluetun forwards the host into tun0",
			func(t *testing.T, r *rig) {
				nat := strings.Join(r.host.Chain("nat", "POSTROUTING"), "|")
				fwd := strings.Join(r.host.Chain("gluetun-filter", "FORWARD"), "|")
				gnat := strings.Join(r.host.Chain("gluetun-nat", "POSTROUTING"), "|")
				if !strings.Contains(nat, "-o br-000000000002") || !strings.Contains(nat, "-o end1") ||
					!strings.Contains(fwd, "-s 172.20.0.1/32 -o tun0 -j ACCEPT") || gnat != "-s 172.20.0.1/32 -o tun0 -j MASQUERADE" {
					t.Fatalf("nat %s\nfwd %s\ngnat %s", nat, fwd, gnat)
				}
			}},
		{"GIVEN Gluetun: WHEN the page loads -> THEN it shows the container ready, the tunnel up and the phone via the VPN, and dnsmasq gives the phone public DNS",
			func(t *testing.T, r *rig) {
				d, _ := r.s.Get(ctx, mgmt)
				g := d.Vpn.Gluetun
				if g == nil || !g.ForwardReady || !g.TunnelUp || g.Address != "172.20.0.2" || !d.Vpn.LinkUp || len(d.Warnings) != 0 ||
					!strings.Contains(g.PostRules, "iptables -t nat -A POSTROUTING -s 172.20.0.1/32 -o tun0 -j MASQUERADE") {
					t.Fatalf("vpn %+v gluetun %+v warnings %v", d.Vpn, g, d.Warnings)
				}
				conf, _ := os.ReadFile(filepath.Join(r.etc, "cortex-dnsmasq.conf"))
				if !strings.Contains(string(conf), "10.42.0.20,phone,set:vpn") {
					t.Fatalf("conf\n%s", conf)
				}
			}},
		{"GIVEN Gluetun restarted and dropped its rules: WHEN the timer runs -> THEN they are put back",
			func(t *testing.T, r *rig) {
				_, _ = r.s.Confirm(ctx, mgmt)
				for _, rule := range netcfg.GluetunRules(netip.MustParseAddr("172.20.0.1")) {
					_, _ = r.host.Run(ctx, gluetunIptables("gluetun", rule, "-D"))
				}
				if err := r.s.EnsureForward(ctx); err != nil {
					t.Fatal(err)
				}
				if len(r.host.Chain("gluetun-filter", "FORWARD")) != 2 {
					t.Fatalf("fwd %v", r.host.Chain("gluetun-filter", "FORWARD"))
				}
			}},
		{"GIVEN the container stopped: WHEN the page loads -> THEN a warning says so",
			func(t *testing.T, r *rig) {
				r.host.Gluetun = false
				d, _ := r.s.Get(ctx, mgmt)
				if len(d.Warnings) == 0 || !strings.Contains(d.Warnings[0], "not running") {
					t.Fatalf("warnings %v", d.Warnings)
				}
			}},
		{"GIVEN Gluetun on: WHEN the VPN is removed -> THEN the route, the bridge NAT and the container rules go",
			func(t *testing.T, r *rig) {
				_, _ = r.s.Confirm(ctx, mgmt)
				if _, err := r.s.SetVpn(ctx, types.VpnRequest{Remove: true}, mgmt); err != nil {
					t.Fatal(err)
				}
				if r.host.Route("51820") != "" || strings.Contains(strings.Join(r.host.Chain("nat", "POSTROUTING"), "|"), "br-000000000002") ||
					len(r.host.Chain("gluetun-filter", "FORWARD")) != 0 {
					t.Fatalf("route %q nat %v fwd %v", r.host.Route("51820"), r.host.Chain("nat", "POSTROUTING"), r.host.Chain("gluetun-filter", "FORWARD"))
				}
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.check(t, setup(t)) })
	}
}

func TestGluetunRefusals(t *testing.T) {
	cases := []struct {
		name string
		req  types.VpnRequest
		want string
	}{
		{"GIVEN no such container: WHEN picked -> THEN refused", types.VpnRequest{Backend: "gluetun", Container: "nginx", Enabled: true}, "no running Gluetun container"},
		{"GIVEN gluetun: WHEN a network it is not on is picked -> THEN refused", types.VpnRequest{Backend: "gluetun", Container: "gluetun", Network: "host", Enabled: true}, "no address on network"},
		{"GIVEN an unknown backend: WHEN applied -> THEN refused", types.VpnRequest{Backend: "openvpn", Enabled: true}, "unknown VPN backend"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRigWith(t, true, true)
			_, err := r.s.SetVpn(context.Background(), c.req, mgmt)
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err %v", err)
			}
		})
	}
}

func TestLegacyLanReadsAsNetworkd(t *testing.T) {
	r := newRigWith(t, true, true)
	// GIVEN a LAN saved before dnsmasq support (no engine, no WAN):
	// WHEN the page loads -> THEN it reads as the built-in server on end1, so
	// a resend does not silently switch engines.
	_ = os.WriteFile(r.state, []byte(`{"lan":{"iface":"`+FakeUsbNIC+`","address":"10.42.0.1/24","dhcp":true,"dns":["192.168.1.100"]}}`), 0o600)
	s := New(Deps{Run: r.host.Run, NetDir: r.dir, SysUSB: filepath.Join(r.etc, "usb"), StateFile: r.state, HasDnsmasq: func() bool { return true },
		DnsmasqConf: filepath.Join(r.etc, "c"), DnsmasqUnit: filepath.Join(r.etc, "u"), LeaseFile: filepath.Join(r.etc, "l")})
	d, err := s.Get(context.Background(), mgmt)
	if err != nil || d.Lan.DhcpServer != "networkd" || d.Lan.Wan != "end1" {
		t.Fatalf("lan %+v err %v", d.Lan, err)
	}
}

// TestLanEditFromTheLan is the NAS after the fix: the browser is a LAN
// client (it reached Cortex on the router address 10.42.0.1) and changes the
// LAN's own DNS. A port that is not the LAN yet stays refused.
func TestLanEditFromTheLan(t *testing.T) {
	ctx := context.Background()
	r := newRigWith(t, true, true)
	if _, err := r.s.SetLan(ctx, dnsmasqLan(), mgmt); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.Confirm(ctx, mgmt); err != nil {
		t.Fatal(err)
	}
	l := dnsmasqLan()
	l.DNS = []string{"1.1.1.1"}
	d, err := r.s.SetLan(ctx, l, "10.42.0.1")
	if err != nil || strings.Join(d.Lan.DNS, ",") != "1.1.1.1" {
		t.Fatalf("GIVEN the browser on the LAN: WHEN it changes the LAN's DNS -> THEN it is applied; got %v", err)
	}
	if _, err := r.s.Confirm(ctx, "10.42.0.1"); err != nil {
		t.Fatal(err)
	}
	// Turning a different port (the WAN, the browser's port) into the LAN
	// stays refused.
	l.Iface = "end1"
	if _, err := r.s.SetLan(ctx, l, mgmt); !errors.Is(err, ErrInvalid) {
		t.Fatalf("GIVEN the browser on end1: WHEN end1 is made the LAN -> THEN refused; got %v", err)
	}
}

func TestSetLanStartsNetworkd(t *testing.T) {
	ctx := context.Background()
	testCases := []struct {
		name        string
		ifupdown    bool // Debian: networkd installed but stopped and disabled
		waitOnline  bool // wait-online was enabled before
		wantStart   bool
		wantWaitOff bool
	}{
		{name: "GIVEN networkd running (Ubuntu): WHEN a LAN is set -> THEN networkd is left as is"},
		{name: "GIVEN an ifupdown host with wait-online off: WHEN a LAN is set -> THEN networkd starts and wait-online stays off",
			ifupdown: true, wantStart: true, wantWaitOff: true},
		{name: "GIVEN an ifupdown host with wait-online on: WHEN a LAN is set -> THEN networkd starts and wait-online is kept",
			ifupdown: true, waitOnline: true, wantStart: true},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, true)
			if tc.ifupdown {
				r.host.UseIfupdown(tc.waitOnline)
			}
			if _, err := r.s.SetLan(ctx, lan(FakeUsbNIC), mgmt); err != nil {
				t.Fatal(err)
			}
			var started, waitOff bool
			startAt, reloadAt := -1, -1
			for i, c := range r.host.Calls {
				switch strings.Join(c, " ") {
				case "systemctl enable --now " + networkdUnit:
					started, startAt = true, i
				case "systemctl disable --now " + waitOnlineUnit:
					waitOff = true
				case "networkctl reload":
					if reloadAt < 0 {
						reloadAt = i
					}
				}
			}
			if started != tc.wantStart || waitOff != tc.wantWaitOff {
				t.Fatalf("started=%v waitOff=%v, want %v %v", started, waitOff, tc.wantStart, tc.wantWaitOff)
			}
			if started && startAt > reloadAt {
				t.Fatalf("networkd started at call %d, after the reload at %d", startAt, reloadAt)
			}
		})
	}
}

func TestNormalizeLanMove(t *testing.T) {
	eth := func(name string, addrs ...string) netcfg.Link {
		l := netcfg.Link{Name: name, Bus: "pci", Up: true, Carrier: true}
		for _, a := range addrs {
			l.Addrs = append(l.Addrs, netip.MustParsePrefix(a))
		}
		return l
	}
	v := hostView{
		links: []netcfg.Link{eth("end1", "192.168.1.100/24"), eth("enp1s0", "10.42.0.1/24"), eth("enp2s0")},
		def:   netcfg.DefaultRoute{Gateway: "192.168.1.1", Dev: "end1"},
		files: map[string]string{"enp1s0": netcfg.LANFile()},
	}
	cases := []struct {
		given, when, then string
		cur               string
		wantErr           string
	}{
		{"the LAN on enp1s0", "moved to enp2s0 with the same subnet", "it is accepted", "enp1s0", ""},
		{"no LAN, enp1s0 holding 10.42.0.1 on its own", "enp2s0 asks for the same subnet", "the overlap is named", "", "overlaps 10.42.0.0/24 on enp1s0"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			in := *lan("enp2s0")
			got, err := normalizeLan(in, v, mgmt, t.TempDir(), nil, false, c.cur)
			if c.wantErr == "" {
				if err != nil || got.Iface != "enp2s0" || got.Address != "10.42.0.1/24" {
					t.Fatalf("got %+v err %v", got, err)
				}
				return
			}
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("err = %v, want %q", err, c.wantErr)
			}
		})
	}
}
