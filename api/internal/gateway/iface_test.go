package gateway

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cortex/api/internal/types"
	"cortex/api/lib/netcfg"
)

func link(d types.GatewayData, name string) types.NetLink {
	for _, l := range d.Links {
		if l.Name == name {
			return l
		}
	}
	return types.NetLink{}
}

func TestPortTelemetry(t *testing.T) {
	r := newRig(t, true)
	d, err := r.s.Get(context.Background(), mgmt)
	if err != nil {
		t.Fatal(err)
	}
	end1, usb := link(d, "end1"), link(d, FakeUsbNIC)
	cases := []struct {
		given, then string
		got, want   any
	}{
		{"netplan's static WAN", "mode, mask, gateway and DNS are shown",
			[4]any{end1.Mode, end1.Netmask, end1.Gateway, strings.Join(end1.DNS, " ")}, [4]any{"static", "255.255.255.0", "192.168.1.1", "8.8.8.8 8.8.4.4"}},
		{"netplan's WAN", "it is editable and has no Cortex setting", [2]any{end1.EditBlocked, end1.Config == nil}, [2]any{"", true}},
		{"the USB port without a file", "it is unconfigured but editable", [2]any{usb.Mode, usb.EditBlocked}, [2]any{"", ""}},
		{"a static port", "there is no lease", end1.Lease == nil, true},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN the page loads -> THEN "+c.then, func(t *testing.T) {
			if c.got != c.want {
				t.Fatalf("got %v want %v", c.got, c.want)
			}
		})
	}
}

func TestSetIfaceWanDhcpConfirmRevert(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, true)
	file := netcfg.IfaceFile("end1")
	d, err := r.s.SetIface(ctx, "end1", &types.IfaceConfig{Mode: "dhcp"}, mgmt)
	if err != nil {
		t.Fatal(err)
	}
	end1 := link(d, "end1")
	steps := []struct {
		given, then string
		got, want   any
	}{
		{"the WAN switched to DHCP", "Cortex's file sorts before netplan's and asks for DHCP",
			strings.Contains(r.file(file), "DHCP=ipv4") && strings.Contains(r.file(file), "SendRelease=yes"), true},
		{"the WAN switched to DHCP", "networkd reconfigured end1",
			strings.Contains(callsOf(r.host), "networkctl reconfigure end1"), true},
		{"the WAN switched to DHCP", "the page shows the lease from the router", [3]any{end1.Mode, end1.Addresses[0], end1.Lease != nil}, [3]any{"dhcp", "192.168.1.57/24", true}},
		{"a lease of 24h renewed at 12h", "the timers count down from now",
			[2]any{end1.Lease.RenewIn > 43000 && end1.Lease.RenewIn <= 43200, end1.Lease.Server}, [2]any{true, "192.168.1.1"}},
		{"the change", "it waits for confirmation", d.Pending != nil && d.Pending.Summary == "end1: address from DHCP", true},
		{"the stored setting", "the page shows it", end1.Config != nil && end1.Config.Mode == "dhcp", true},
	}
	for _, c := range steps {
		t.Run("GIVEN "+c.given+": WHEN applied -> THEN "+c.then, func(t *testing.T) {
			if c.got != c.want {
				t.Fatalf("got %v want %v", c.got, c.want)
			}
		})
	}
	r.fire() // not confirmed in time
	d, _ = r.s.Get(ctx, mgmt)
	if _, err := os.Stat(r.dir + "/" + "05-cortex-if-end1.network"); !os.IsNotExist(err) || link(d, "end1").Mode != "static" || link(d, "end1").Config != nil {
		t.Fatalf("GIVEN no confirmation: WHEN the window ends -> THEN netplan's static address is back (err %v, mode %s)", err, link(d, "end1").Mode)
	}
}

func callsOf(h *FakeHost) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var b strings.Builder
	for _, c := range h.Calls {
		b.WriteString(strings.Join(c, " ") + "\n")
	}
	return b.String()
}

func TestSetIfaceStaticAndBack(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, true)
	cfg := &types.IfaceConfig{Mode: "static", Address: "192.168.1.120/24", Gateway: "192.168.1.1", DNS: []string{"192.168.1.100", "1.1.1.1"}}
	if _, err := r.s.SetIface(ctx, "end1", cfg, mgmt); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.Confirm(ctx, mgmt); err != nil {
		t.Fatal(err)
	}
	d, _ := r.s.Get(ctx, mgmt)
	end1 := link(d, "end1")
	if end1.Addresses[0] != "192.168.1.120/24" || strings.Join(end1.DNS, ",") != "192.168.1.100,1.1.1.1" || !strings.Contains(r.file(netcfg.IfaceFile("end1")), "Gateway=192.168.1.1") {
		t.Fatalf("GIVEN a static WAN: WHEN kept -> THEN its address and DNS show; got %v %v", end1.Addresses, end1.DNS)
	}
	d, err := r.s.SetIface(ctx, "end1", nil, mgmt)
	if err != nil || d.Pending.Summary != "end1 back to the system's settings" || r.file(netcfg.IfaceFile("end1")) != "" {
		t.Fatalf("GIVEN Cortex's setting: WHEN reset -> THEN the file is gone and netplan applies again (err %v)", err)
	}
}

func TestSetIfaceRefusals(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		given, when, then string
		setup             func(*rig)
		iface             string
		cfg               *types.IfaceConfig
		want              string
	}{
		{"the WAN", "it gets a static address without a gateway", "refused: the NAS would lose the internet", nil, "end1",
			&types.IfaceConfig{Mode: "static", Address: "192.168.1.100/24", DNS: []string{"1.1.1.1"}}, "give it a gateway"},
		{"the WAN", "it gets a static address without DNS", "refused", nil, "end1",
			&types.IfaceConfig{Mode: "static", Address: "192.168.1.100/24", Gateway: "192.168.1.1"}, "at least one DNS"},
		{"the WAN", "the gateway is outside its subnet", "refused", nil, "end1",
			&types.IfaceConfig{Mode: "static", Address: "192.168.1.100/24", Gateway: "10.0.0.1", DNS: []string{"1.1.1.1"}}, "must be another address in 192.168.1.0/24"},
		{"a second port", "it gets a gateway", "refused: only the WAN takes the default route", nil, FakeUsbNIC,
			&types.IfaceConfig{Mode: "static", Address: "192.168.8.2/24", Gateway: "192.168.8.1"}, "only the WAN (end1) may have a gateway"},
		{"a second port", "its address overlaps the WAN", "refused", nil, FakeUsbNIC,
			&types.IfaceConfig{Mode: "static", Address: "192.168.1.200/24"}, "overlaps 192.168.1.0/24 on end1"},
		{"a second port", "its address overlaps a Docker bridge", "refused", nil, FakeUsbNIC,
			&types.IfaceConfig{Mode: "static", Address: "172.20.5.1/24"}, "on br-000000000002"},
		{"the LAN port", "it is edited here", "refused: the LAN dialog owns it",
			func(r *rig) { _, _ = r.s.SetLan(ctx, lan(FakeUsbNIC), mgmt); _, _ = r.s.Confirm(ctx, mgmt) }, FakeUsbNIC,
			&types.IfaceConfig{Mode: "dhcp"}, "is the LAN"},
		{"a Docker bridge", "it is edited", "refused", nil, "docker0", &types.IfaceConfig{Mode: "dhcp"}, "physical Ethernet"},
		{"no Cortex setting", "it is reset", "refused", nil, "end1", nil, "already uses the system's settings"},
		{"a port", "the mode is unknown", "refused", nil, "end1", &types.IfaceConfig{Mode: "pppoe"}, "dhcp or static"},
		{"a port", "a broadcast address is given", "refused", nil, "end1",
			&types.IfaceConfig{Mode: "static", Address: "192.168.1.255/24", Gateway: "192.168.1.1", DNS: []string{"1.1.1.1"}}, "broadcast"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			r := newRig(t, true)
			if c.setup != nil {
				c.setup(r)
			}
			_, err := r.s.SetIface(ctx, c.iface, c.cfg, mgmt)
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v want %q", err, c.want)
			}
			if r.file(netcfg.IfaceFile(c.iface)) != "" {
				t.Fatalf("a refused change wrote a file")
			}
		})
	}
}

func TestDhcpAction(t *testing.T) {
	ctx := context.Background()
	dhcpWan := func(r *rig) {
		if _, err := r.s.SetIface(ctx, "end1", &types.IfaceConfig{Mode: "dhcp"}, mgmt); err != nil {
			t.Fatal(err)
		}
		if _, err := r.s.Confirm(ctx, mgmt); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		given, when, then string
		setup             func(*rig)
		iface, action     string
		wantErr           string
		wantAddr          string
		wantCmd           string
	}{
		{"a DHCP WAN", "renew is pressed", "the lease is renewed and the address kept", dhcpWan, "end1", "renew", "", "192.168.1.57/24", "networkctl renew end1"},
		{"a DHCP WAN", "release is pressed", "the lease is given back and a new address comes", dhcpWan, "end1", "release", "", "192.168.1.58/24", "networkctl reconfigure end1"},
		{"netplan's static WAN", "renew is pressed", "refused", nil, "end1", "renew", "does not get its address from DHCP", "", ""},
		{"a DHCP WAN", "an unknown action is sent", "refused", dhcpWan, "end1", "rebind", "renew or release", "", ""},
		{"the LAN port", "release is pressed", "refused: Cortex serves DHCP there",
			func(r *rig) { _, _ = r.s.SetLan(ctx, lan(FakeUsbNIC), mgmt); _, _ = r.s.Confirm(ctx, mgmt) }, FakeUsbNIC, "release", "is the LAN", "", ""},
		{"a container bridge", "renew is pressed", "refused", nil, "docker0", "renew", "not a physical Ethernet port", "", ""},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			r := newRig(t, true)
			if c.setup != nil {
				c.setup(r)
			}
			d, err := r.s.DhcpAction(ctx, c.iface, c.action, mgmt)
			if c.wantErr != "" {
				if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("got %v want %q", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			l := link(d, c.iface)
			if l.Addresses[0] != c.wantAddr || l.Mode != "dhcp" || !strings.Contains(callsOf(r.host), c.wantCmd) {
				t.Fatalf("got %v %s; calls:\n%s", l.Addresses, l.Mode, callsOf(r.host))
			}
			if d.Pending != nil {
				t.Fatalf("renew/release changes no setting, so nothing waits for confirmation")
			}
		})
	}
}

func TestMdns(t *testing.T) {
	ctx := context.Background()
	conf := func(r *rig) string { b, _ := os.ReadFile(r.s.d.AvahiConf); return string(b) }
	t.Run("GIVEN avahi installed: WHEN the name is turned on -> THEN host-name is set and avahi runs", func(t *testing.T) {
		r := newRig(t, false)
		r.avahi = true
		d, err := r.s.SetMdns(ctx, types.MdnsRequest{Enabled: true, Name: "Cortex"}, mgmt)
		if err != nil {
			t.Fatal(err)
		}
		if netcfg.IniValue(conf(r), "server", "host-name") != "cortex" || !r.host.UnitActive("avahi-daemon") ||
			d.Mdns != (types.MdnsInfo{Installed: true, Active: true, Enabled: true, Name: "cortex", Hostname: "nas"}) {
			t.Fatalf("got %+v\n%s", d.Mdns, conf(r))
		}
		if !strings.Contains(conf(r), "use-ipv6=yes") {
			t.Fatalf("the rest of avahi's file must be kept")
		}
		r.host.mu.Lock()
		delete(r.host.units, "avahi-daemon") // stopped by hand
		r.host.mu.Unlock()
		r.s.ensureMdns(ctx)
		if !r.host.UnitActive("avahi-daemon") {
			t.Fatalf("GIVEN the name on: WHEN avahi stops -> THEN the minute loop starts it again")
		}
		if _, err := r.s.SetMdns(ctx, types.MdnsRequest{Enabled: false, Name: "cortex"}, mgmt); err != nil {
			t.Fatal(err)
		}
		if netcfg.IniValue(conf(r), "server", "host-name") != "" || !r.host.UnitActive("avahi-daemon") {
			t.Fatalf("GIVEN the name on: WHEN turned off -> THEN avahi goes back to the hostname and keeps running")
		}
	})
	refusals := []struct {
		given, when, then string
		avahi             bool
		req               types.MdnsRequest
		want              string
	}{
		{"no avahi", "the name is turned on", "refused with where to install it", false, types.MdnsRequest{Enabled: true}, "Dependencies page"},
		{"avahi", "the name has a dot", "refused", true, types.MdnsRequest{Enabled: true, Name: "cortex.nas"}, "not a valid name"},
		{"avahi", "the name ends in a dash", "refused", true, types.MdnsRequest{Enabled: true, Name: "cortex-"}, "not a valid name"},
	}
	for _, c := range refusals {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			r := newRig(t, false)
			r.avahi = c.avahi
			d, err := r.s.SetMdns(ctx, c.req, mgmt)
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.want) || d.Mdns.Enabled {
				t.Fatalf("got %v %+v", err, d.Mdns)
			}
		})
	}
	t.Run("GIVEN the name on and a pending LAN change: WHEN it reverts -> THEN the name setting stays", func(t *testing.T) {
		r := newRig(t, true)
		r.avahi = true
		if _, err := r.s.SetLan(ctx, lan(FakeUsbNIC), mgmt); err != nil {
			t.Fatal(err)
		}
		if _, err := r.s.SetMdns(ctx, types.MdnsRequest{Enabled: true, Name: "cortex"}, mgmt); err != nil {
			t.Fatal(err)
		}
		r.fire()
		d, _ := r.s.Get(ctx, mgmt)
		if !d.Mdns.Enabled || d.Lan != nil {
			t.Fatalf("got mdns %+v lan %v", d.Mdns, d.Lan)
		}
	})
}

// TestIfupdownHandover covers a Debian host: ifupdown runs the uplink and
// its DHCP client writes resolv.conf, until Cortex takes the port.
func TestIfupdownHandover(t *testing.T) {
	ctx := context.Background()
	const interfaces = "source /etc/network/interfaces.d/*\n\nauto lo\niface lo inet loopback\n\nallow-hotplug end1\niface end1 inet dhcp\n"
	const dhcpcdResolv = "# Generated by dhcpcd from end1.dhcp\nnameserver 94.140.15.15\n"
	testCases := []struct {
		name       string
		resolvLink bool // systemd-resolved owns resolv.conf
		inIfupdown bool
		cfg        types.IfaceConfig
		then       string // "revert", "remove" (confirm, then back to the system's settings) or ""
		wantErr    string
		wantResolv string // resolv.conf after the change; "" = untouched
		wantHanded bool   // ifdown ran and the stanza was commented out
	}{
		{name: "GIVEN ifupdown runs end1: WHEN it gets DHCP with DNS -> THEN ifdown, stanza commented, resolv.conf written",
			inIfupdown: true, cfg: types.IfaceConfig{Mode: "dhcp", DNS: []string{"94.140.14.14", "94.140.15.15"}},
			wantResolv: netcfg.Marker + "\nnameserver 94.140.14.14\nnameserver 94.140.15.15\n", wantHanded: true},
		{name: "GIVEN ifupdown runs end1: WHEN the change is reverted -> THEN stanza, resolv.conf and ifup come back",
			inIfupdown: true, cfg: types.IfaceConfig{Mode: "dhcp", DNS: []string{"94.140.14.14"}}, then: "revert", wantHanded: true,
			wantResolv: netcfg.Marker + "\nnameserver 94.140.14.14\n"},
		{name: "GIVEN ifupdown runs end1: WHEN confirmed, then set back to the system's settings -> THEN stanza and ifup come back",
			inIfupdown: true, cfg: types.IfaceConfig{Mode: "dhcp", DNS: []string{"94.140.14.14"}}, then: "remove", wantHanded: true,
			wantResolv: netcfg.Marker + "\nnameserver 94.140.14.14\n"},
		{name: "GIVEN no systemd-resolved: WHEN the uplink gets DHCP without DNS -> THEN refused, nothing touched",
			inIfupdown: true, cfg: types.IfaceConfig{Mode: "dhcp"}, wantErr: "give at least one DNS server"},
		{name: "GIVEN systemd-resolved owns resolv.conf: WHEN the uplink gets DHCP without DNS -> THEN applied, resolv.conf untouched",
			resolvLink: true, cfg: types.IfaceConfig{Mode: "dhcp"}},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, true)
			etc := filepath.Join(r.etc, "etc")
			ifPath, resolv := filepath.Join(etc, "network", "interfaces"), filepath.Join(etc, "resolv.conf")
			_ = os.MkdirAll(filepath.Join(etc, "network", "interfaces.d"), 0o755)
			stanza := "auto lo\niface lo inet loopback\n"
			if tc.inIfupdown {
				stanza = interfaces
			}
			_ = os.WriteFile(ifPath, []byte(stanza), 0o644)
			if tc.resolvLink {
				target := filepath.Join(etc, "stub-resolv.conf")
				_ = os.WriteFile(target, []byte(dhcpcdResolv), 0o644)
				_ = os.Symlink(target, resolv)
			} else {
				_ = os.WriteFile(resolv, []byte(dhcpcdResolv), 0o644)
			}
			r.s.d.Ifupdown, r.s.d.ResolvConf = ifPath, resolv

			_, err := r.s.SetIface(ctx, "end1", &tc.cfg, mgmt)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
			calls := func(prefix string) int {
				n := -1
				for i, c := range r.host.Calls {
					if strings.Join(c, " ") == prefix {
						n = i
					}
				}
				return n
			}
			handed := calls("ifdown end1") >= 0 && strings.Contains(read(ifPath), "#cortex-networkd end1: iface end1 inet dhcp")
			if handed != tc.wantHanded {
				t.Fatalf("handed over = %v, want %v; interfaces:\n%s", handed, tc.wantHanded, read(ifPath))
			}
			if handed && calls("ifdown end1") > calls("networkctl reload") {
				t.Fatal("ifdown must run before networkd reloads the port's file")
			}
			want := tc.wantResolv
			if want == "" {
				want = dhcpcdResolv
			}
			if got := read(resolv); got != want {
				t.Fatalf("resolv.conf = %q, want %q", got, want)
			}
			if tc.resolvLink {
				if fi, err := os.Lstat(resolv); err != nil || fi.Mode()&os.ModeSymlink == 0 {
					t.Fatal("resolv.conf symlink was replaced")
				}
			}
			switch tc.then {
			case "revert":
				if _, err := r.s.Revert(ctx, mgmt); err != nil {
					t.Fatal(err)
				}
			case "remove":
				if _, err := r.s.Confirm(ctx, mgmt); err != nil {
					t.Fatal(err)
				}
				if _, err := r.s.SetIface(ctx, "end1", nil, mgmt); err != nil {
					t.Fatal(err)
				}
			default:
				return
			}
			if got := read(ifPath); got != interfaces {
				t.Fatalf("interfaces not restored:\n%s", got)
			}
			if calls("ifup end1") < 0 {
				t.Fatal("ifup end1 did not run")
			}
			if tc.then == "revert" && read(resolv) != dhcpcdResolv {
				t.Fatalf("resolv.conf not restored: %q", read(resolv))
			}
			// Removed for good: Cortex's file goes, ifup's DHCP client writes its own.
			if _, err := os.Stat(resolv); tc.then == "remove" && !os.IsNotExist(err) {
				t.Fatalf("resolv.conf still Cortex's after the port went back: %q", read(resolv))
			}
		})
	}
}
