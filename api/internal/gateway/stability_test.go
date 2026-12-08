package gateway

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cortex/api/internal/types"
)

// TestLanReconfigureOnlyWhenItsFileChanges: on the NAS every LAN save ran
// `networkctl reconfigure` on the LAN port, which drops its address and every
// client for a moment, even for a DNS change that lives in dnsmasq's file.
func TestLanReconfigureOnlyWhenItsFileChanges(t *testing.T) {
	ctx := context.Background()
	reconf := "networkctl reconfigure " + FakeUsbNIC
	cases := []struct {
		given, then string
		edit        func(l *types.LanConfig)
		want        int
	}{
		{"a new upstream DNS server", "the LAN port is left alone", func(l *types.LanConfig) { l.DNS = []string{"94.140.15.15"} }, 0},
		{"a bigger DHCP pool", "the LAN port is left alone", func(l *types.LanConfig) { l.PoolSize = 50 }, 0},
		{"a new router address", "the LAN port is reconfigured", func(l *types.LanConfig) { l.Address = "10.43.0.1/24" }, 1},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN applied -> THEN "+c.then, func(t *testing.T) {
			r := keptDnsmasqLan(t)
			before := countCalls(r.host, reconf)
			l := dnsmasqLan()
			if c.want > 0 {
				l.Reservations = nil // they belong to the old subnet
			}
			c.edit(l)
			if _, err := r.s.SetLan(ctx, l, mgmt); err != nil {
				t.Fatal(err)
			}
			if got := countCalls(r.host, reconf) - before; got != c.want {
				t.Fatalf("reconfigured %d times, want %d", got, c.want)
			}
		})
	}
}

// TestLanCardShowsWhatClientsGet: networkd reports no gateway or DNS for the
// port it serves, so the LAN card showed dashes.
func TestLanCardShowsWhatClientsGet(t *testing.T) {
	ctx := context.Background()
	r := keptDnsmasqLan(t)
	d, err := r.s.Get(ctx, mgmt)
	if err != nil {
		t.Fatal(err)
	}
	l := link(d, FakeUsbNIC)
	if l.Gateway != "10.42.0.1" || strings.Join(l.DNS, ",") != "10.42.0.1" || strings.Join(l.Upstream, ",") != "192.168.1.100" {
		t.Fatalf("GIVEN a dnsmasq LAN: WHEN the page loads -> THEN its card shows gateway 10.42.0.1, DNS 10.42.0.1 forwarding to 192.168.1.100; got %q %v %v", l.Gateway, l.DNS, l.Upstream)
	}
	if w := link(d, "end1"); w.Upstream == nil || len(w.Upstream) != 0 {
		t.Fatalf("GIVEN the WAN: WHEN the page loads -> THEN it has no upstream list; got %v", w.Upstream)
	}
}

// usbNicSysfs lays out the NAS's sysfs: the LAN interface's device is
// interface 2-1:1.0 of USB device 2-1, with LPM and autosuspend at their
// defaults and DDR under dmc_ondemand.
func usbNicSysfs(t *testing.T, r *rig) (usb, gov string) {
	t.Helper()
	usb = filepath.Join(r.etc, "usbdev", "2-1")
	for f, v := range map[string]string{"idVendor": "0bda\n", "power/control": "auto\n", "port/usb3_lpm_permit": "u1_u2\n"} {
		p := filepath.Join(usb, f)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte(v), 0o644)
	}
	_ = os.MkdirAll(filepath.Join(usb, "2-1:1.0"), 0o755)
	_ = os.MkdirAll(filepath.Join(r.etc, "sys", FakeUsbNIC), 0o755)
	_ = os.Remove(filepath.Join(r.etc, "sys", FakeUsbNIC, "device")) // the fake's own link
	if err := os.Symlink(filepath.Join(usb, "2-1:1.0"), filepath.Join(r.etc, "sys", FakeUsbNIC, "device")); err != nil {
		t.Fatal(err)
	}
	dmc := filepath.Join(r.etc, "devfreq", "dmc")
	_ = os.MkdirAll(dmc, 0o755)
	_ = os.WriteFile(filepath.Join(dmc, "available_governors"), []byte("dmc_ondemand userspace powersave performance simple_ondemand\n"), 0o644)
	gov = filepath.Join(dmc, "governor")
	_ = os.WriteFile(gov, []byte("dmc_ondemand\n"), 0o644)
	return usb, gov
}

func TestHealUsbNic(t *testing.T) {
	ctx := context.Background()
	r := keptDnsmasqLan(t)
	usb, gov := usbNicSysfs(t, r)
	read := func(p string) string { b, _ := os.ReadFile(p); return strings.TrimSpace(string(b)) }

	n := r.s.Heal(ctx)
	got := map[string]string{
		"autosuspend off": read(filepath.Join(usb, "power", "control")),
		"USB3 LPM off":    read(filepath.Join(usb, "port", "usb3_lpm_permit")),
		"DDR full speed":  read(gov),
	}
	want := map[string]string{"autosuspend off": "on", "USB3 LPM off": "0", "DDR full speed": "performance"}
	for k, w := range want {
		t.Run("GIVEN the RTL8153 at its defaults: WHEN auto-heal runs -> THEN "+k, func(t *testing.T) {
			if got[k] != w {
				t.Fatalf("got %q, want %q; events:\n%s", got[k], w, healed(r))
			}
		})
	}
	if n != 3 {
		t.Fatalf("want 3 repairs, got %d:\n%s", n, healed(r))
	}
	if n := r.s.Heal(ctx); n != 0 {
		t.Fatalf("GIVEN it tuned: WHEN auto-heal runs again -> THEN nothing to do; got:\n%s", healed(r))
	}
	// A replug brings LPM back.
	_ = os.WriteFile(filepath.Join(usb, "port", "usb3_lpm_permit"), []byte("u1_u2\n"), 0o644)
	if n := r.s.Heal(ctx); n != 1 || read(filepath.Join(usb, "port", "usb3_lpm_permit")) != "0" {
		t.Fatalf("GIVEN the adapter replugged: WHEN auto-heal runs -> THEN LPM is off again; got %d:\n%s", n, healed(r))
	}
}

func TestHealUsbNicLeavesOtherPortsAlone(t *testing.T) {
	ctx := context.Background()
	r := keptDnsmasqLan(t)
	_, gov := usbNicSysfs(t, r)
	_ = os.Remove(filepath.Join(r.etc, "sys", FakeUsbNIC, "device"))
	_ = os.MkdirAll(filepath.Join(r.etc, "platform", "eth"), 0o755)
	_ = os.Symlink(filepath.Join(r.etc, "platform", "eth"), filepath.Join(r.etc, "sys", FakeUsbNIC, "device"))
	if n := r.s.Heal(ctx); n != 0 {
		t.Fatalf("GIVEN a built-in port as the LAN: WHEN auto-heal runs -> THEN no USB tuning; got:\n%s", healed(r))
	}
	if b, _ := os.ReadFile(gov); strings.TrimSpace(string(b)) != "dmc_ondemand" {
		t.Fatalf("the memory governor is only pinned for a USB LAN adapter")
	}
}
