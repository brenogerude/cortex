// internal/gateway/heal.go - auto-heal: once a minute, put the gateway back
// the way Cortex set it up. It exists because of a real evening on the server:
// the dnsmasq package was installed by hand, `killall dnsmasq` took Cortex's
// DHCP server down with it, the package's dnsmasq.service grabbed port 53 on
// every interface, systemd-resolved was turned off (so sudo could no longer
// resolve the hostname) and the LAN's DNS pointed at the router itself.
//
// Each pass, in order:
//  1. A LAN DNS server equal to the router address (a loop) is replaced by
//     the WAN's own DNS servers.
//  2. The dnsmasq package's dnsmasq.service, when it runs or is enabled
//     while the LAN uses Cortex's dnsmasq, is stopped, disabled and masked.
//  3. Every file Cortex owns is compared with what its stored config
//     renders; a missing or edited one is rewritten and networkd, systemd
//     and dnsmasq are reloaded.
//  4. Cortex's dnsmasq is started when it is not running.
//  5. The LAN port gets its router address back if it lost it.
//  6. The hostname gets a 127.0.1.1 line in /etc/hosts when nothing
//     resolves it.
//  7. A USB LAN adapter is kept out of link power management and
//     autosuspend, and the memory controller at full speed (healUsbNic).
//
// It never runs while a change waits for confirmation or another change is
// in flight, never touches netplan's files, and can be switched off.
// Forwarding, NAT and the VPN containers' rules have their own loop
// (ensureForwardLocked) that always runs.
package gateway

import (
	"context"
	"fmt"
	"log"
	"net/netip"
	"path/filepath"
	"strings"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/netcfg"
)

// healRetry spaces retries of a repair that did not stick.
const healRetry = 2 * time.Minute

const maxHealEvents = 20

func (s *Service) healEvent(ok bool, f string, a ...any) {
	msg := fmt.Sprintf(f, a...)
	if ok {
		log.Printf("gateway: auto-heal: %s", msg)
	} else {
		log.Printf("gateway: auto-heal failed: %s", msg)
	}
	ev := types.HealEvent{At: s.d.Now().UTC().Format(time.RFC3339), Action: msg, Ok: ok}
	s.heal = append([]types.HealEvent{ev}, s.heal...)
	if len(s.heal) > maxHealEvents {
		s.heal = s.heal[:maxHealEvents]
	}
}

func (s *Service) autoHeal() types.AutoHeal {
	return types.AutoHeal{Enabled: !s.cfg.NoAutoHeal, Events: append([]types.HealEvent{}, s.heal...)}
}

// Heal runs one auto-heal pass. It returns the number of repairs made.
func (s *Service) Heal(ctx context.Context) int {
	if !s.busy.TryLock() {
		return 0
	}
	defer s.busy.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending != nil || s.cfg.NoAutoHeal {
		return 0
	}
	before := len(s.heal)
	s.healDNSLoop(ctx)
	if s.cfg.dnsmasqLan() {
		s.healDistroDnsmasq(ctx)
	}
	s.healFiles(ctx)
	if s.cfg.dnsmasqLan() {
		s.healDnsmasqUnit(ctx)
	}
	s.healLanAddress(ctx)
	s.healHosts()
	s.healUsbNic()
	return len(s.heal) - before
}

// wanDNS is what the WAN port uses for DNS (IPv4, not an address of this
// box), else its gateway.
func (s *Service) wanDNS(ctx context.Context) []string {
	v, err := s.observe(ctx)
	if err != nil {
		return nil
	}
	own := map[string]bool{}
	for _, l := range v.links {
		for _, a := range l.Addrs {
			own[a.Addr().String()] = true
		}
	}
	var out []string
	for _, d := range v.status[v.def.Dev].DNS {
		if a, err := netip.ParseAddr(d); err == nil && a.Is4() && !own[d] && len(out) < 3 {
			out = append(out, d)
		}
	}
	if len(out) == 0 && v.def.Gateway != "" {
		out = []string{v.def.Gateway}
	}
	return out
}

func (s *Service) healDNSLoop(ctx context.Context) {
	lan := s.cfg.Lan
	if lan == nil {
		return
	}
	router := strings.Split(lan.Address, "/")[0]
	var kept []string
	for _, d := range lan.DNS {
		if d != router {
			kept = append(kept, d)
		}
	}
	if len(kept) == len(lan.DNS) {
		return
	}
	if len(kept) == 0 {
		kept = s.wanDNS(ctx)
	}
	if len(kept) == 0 {
		s.healEvent(false, "the LAN's DNS is the router itself (%s) and the WAN has no DNS to use instead", router)
		return
	}
	s.reloadLocked()
	next := s.cfg.clone()
	next.Lan.DNS = kept
	s.cfg = next
	if err := s.save(); err != nil {
		log.Printf("gateway: save config: %v", err)
	}
	s.healEvent(true, "the LAN's DNS pointed at the router itself (%s); now %s", router, strings.Join(kept, ", "))
}

func (s *Service) healDistroDnsmasq(ctx context.Context) {
	if s.dnsmasqConflict(ctx) == "" {
		return
	}
	for _, argv := range [][]string{{"systemctl", "disable", "--now", distroDnsmasq}, {"systemctl", "mask", distroDnsmasq}} {
		if out, err := s.d.Run(ctx, argv); err != nil {
			s.healEvent(false, "could not stop %s: %s", distroDnsmasq, firstLine(out, err))
			return
		}
	}
	s.healEvent(true, "stopped, disabled and masked %s (the dnsmasq package's service) so Cortex's DHCP server gets port 53 back", distroDnsmasq)
}

// healFiles makes every file Cortex owns match its stored config again.
func (s *Service) healFiles(ctx context.Context) {
	files, err := s.render(s.cfg)
	if err != nil {
		return
	}
	have, want := map[string]*string{}, map[string]*string{}
	var changed []string
	for _, p := range s.managed(s.cfg) {
		if b, err := s.d.ReadFile(p); err == nil {
			t := string(b)
			have[p] = &t
		}
		if t, ok := files[p]; ok {
			t := t
			want[p] = &t
		}
		if !eq(have[p], want[p]) {
			changed = append(changed, filepath.Base(p))
		}
	}
	if len(changed) == 0 {
		return
	}
	if err := s.writeAndReload(ctx, have, want, s.cfg, s.cfg, false); err != nil {
		s.healEvent(false, "restoring %s: %v", strings.Join(changed, ", "), err)
		return
	}
	s.healEvent(true, "restored %s", strings.Join(changed, ", "))
}

func (s *Service) healDnsmasqUnit(ctx context.Context) {
	if s.unitState(ctx, netcfg.DnsmasqUnitName) == "active" {
		return
	}
	if now := s.d.Now(); now.Sub(s.dnsmasqTry) < healRetry {
		return
	} else {
		s.dnsmasqTry = now
	}
	if err := s.startDnsmasq(ctx); err != nil {
		s.healEvent(false, "%v", err)
		return
	}
	s.healEvent(true, "started %s again", netcfg.DnsmasqUnitName)
}

// healLanAddress reconfigures the LAN port when it is there but lost the
// router address (flushed by hand, or networkd let go of it).
func (s *Service) healLanAddress(ctx context.Context) {
	lan := s.cfg.Lan
	if lan == nil {
		return
	}
	v, err := s.observe(ctx)
	if err != nil {
		return
	}
	pfx, err := netip.ParsePrefix(lan.Address)
	if err != nil {
		return
	}
	for _, l := range v.links {
		if l.Name != lan.Iface {
			continue
		}
		for _, a := range l.Addrs {
			if a.Addr() == pfx.Addr() {
				return
			}
		}
		if out, err := s.d.Run(ctx, []string{"networkctl", "reconfigure", lan.Iface}); err != nil {
			s.healEvent(false, "could not give %s its router address back: %s", lan.Iface, firstLine(out, err))
			return
		}
		s.healEvent(true, "%s had lost %s; reconfigured it", lan.Iface, pfx)
		return
	}
}

// healHosts adds the Debian-style 127.0.1.1 line when no line of the hosts
// file names this machine. Without it, and without systemd-resolved, every
// sudo call warns that it cannot resolve the hostname.
func (s *Service) healHosts() {
	host, err := s.d.Hostname()
	if err != nil || host == "" || s.d.HostsFile == "" {
		return
	}
	b, err := s.d.ReadFile(s.d.HostsFile)
	if err != nil {
		return
	}
	text := string(b)
	for _, line := range strings.Split(text, "\n") {
		line, _, _ = strings.Cut(line, "#")
		f := strings.Fields(line)
		for i := 1; i < len(f); i++ {
			if strings.EqualFold(f[i], host) {
				return
			}
		}
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	text += fmt.Sprintf("127.0.1.1\t%s # added by Cortex auto-heal (sudo resolves the hostname here)\n", host)
	if err := s.d.WriteFile(s.d.HostsFile, []byte(text), 0o644); err != nil {
		s.healEvent(false, "could not add %s to %s: %v", host, s.d.HostsFile, err)
		return
	}
	s.healEvent(true, "added %s to %s", host, s.d.HostsFile)
}

// SetAutoHeal turns the auto-heal loop on or off.
func (s *Service) SetAutoHeal(ctx context.Context, enabled bool, mgmt string) (types.GatewayData, error) {
	if s.d.HostOnly {
		return types.GatewayData{}, ErrRouterOnly
	}
	if !s.busy.TryLock() {
		return types.GatewayData{}, ErrBusy
	}
	defer s.busy.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reloadLocked()
	s.cfg.NoAutoHeal = !enabled
	if err := s.save(); err != nil {
		log.Printf("gateway: save config: %v", err)
	}
	return s.dataLocked(ctx, mgmt)
}

// healUsbNic keeps a USB LAN adapter stable. On the server (Orange Pi 5, RTL8153
// on the RK3588's USB3 port) the kernel logged "HC couldn't access mem fast
// enough" and "Set TR Deq Ptr cmd failed" and reset the adapter every few
// minutes, dropping every LAN client: the memory controller's dmc_ondemand
// governor parked DDR at its lowest clock and USB3 link power management
// (U1/U2) put the link to sleep between packets. Both are put right here; a
// replug or a reboot resets them, which the next pass catches.
func (s *Service) healUsbNic() {
	lan := s.cfg.Lan
	if lan == nil {
		return
	}
	dev, err := filepath.EvalSymlinks(filepath.Join(s.d.SysNet, lan.Iface, "device"))
	if err != nil {
		return
	}
	usb := filepath.Dir(dev) // the USB device that owns the interface
	if _, err := s.d.ReadFile(filepath.Join(usb, "idVendor")); err != nil {
		return // not a USB adapter
	}
	set := func(path, want, what string) {
		b, err := s.d.ReadFile(path)
		if err != nil || strings.TrimSpace(string(b)) == want {
			return
		}
		if err := s.d.WriteSys(path, want); err != nil {
			s.healEvent(false, "%s: %v", what, err)
			return
		}
		s.healEvent(true, "%s", what)
	}
	set(filepath.Join(usb, "power", "control"), "on", lan.Iface+": USB autosuspend turned off")
	set(filepath.Join(usb, "port", "usb3_lpm_permit"), "0", lan.Iface+": USB3 link power management turned off")
	gov := filepath.Join(s.d.Devfreq, "dmc", "governor")
	if avail, err := s.d.ReadFile(filepath.Join(s.d.Devfreq, "dmc", "available_governors")); err == nil &&
		strings.Contains(" "+string(avail)+" ", " performance ") {
		set(gov, "performance", "memory controller kept at full speed for the USB LAN adapter")
	}
}
