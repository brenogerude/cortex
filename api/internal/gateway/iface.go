// internal/gateway/iface.go - per-port settings (DHCP client or static
// address, the WAN included), DHCP renew and release, the live state of each
// port, and the <name>.local announcement through avahi-daemon.
//
// A port's settings go through the same apply-then-confirm path as the LAN,
// so a wrong WAN address undoes itself after the confirm window. Renew and
// release change no setting: they only talk to the upstream DHCP server.
package gateway

import (
	"context"
	"fmt"
	"log"
	"net/netip"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/netcfg"
)

// physical is a port that can carry a cable: onboard or USB Ethernet.
func physical(l netcfg.Link) bool {
	k := kindOf(l)
	return k == "ethernet" || k == "usb-ethernet"
}

// procUptime reads CLOCK_BOOTTIME from /proc/uptime.
func procUptime() (time.Duration, bool) {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, false
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0, false
	}
	sec, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0, false
	}
	return time.Duration(sec * float64(time.Second)), true
}

// telemetry fills a port's live state and Cortex's setting for it.
func (s *Service) telemetry(nl *types.NetLink, l netcfg.Link, v hostView, lanName string) {
	nl.DNS, nl.Upstream = []string{}, []string{}
	if len(l.Addrs) > 0 {
		nl.Netmask = netcfg.Netmask(l.Addrs[0].Bits())
	}
	if st, ok := v.status[l.Name]; ok {
		nl.Mode, nl.Gateway = st.Mode(), st.Gateway
		nl.DNS = append(nl.DNS, st.DNS...)
		if nl.Mode == "dhcp" {
			nl.Lease = s.lease(st)
		}
	}
	if nl.Gateway == "" && l.Name == v.def.Dev {
		nl.Gateway = v.def.Gateway
	}
	switch {
	case !physical(l):
		nl.EditBlocked = "only a physical Ethernet port can be configured here"
	case l.Name == lanName:
		nl.Mode = "lan"
		nl.EditBlocked = "it is the LAN; change it in the LAN gateway"
		s.lanTelemetry(nl)
	}
	if c, ok := s.cfg.Ifaces[l.Name]; ok {
		cc := c.IfaceConfig
		cc.DNS = append([]string{}, c.DNS...)
		nl.Config = &cc
	}
}

// lanTelemetry fills the LAN port's card with what its clients get: this server
// as their gateway, the DNS server DHCP hands out and, when Cortex's dnsmasq
// answers DNS, the upstream servers it forwards to. networkd reports none of
// these for a port it serves rather than uses.
func (s *Service) lanTelemetry(nl *types.NetLink) {
	lan := s.cfg.Lan
	if lan == nil {
		return
	}
	pfx, err := netip.ParsePrefix(lan.Address)
	if err != nil {
		return
	}
	router := pfx.Addr().String()
	nl.Gateway = router
	switch {
	case dhcpEngine(lan) == "dnsmasq" && lan.LocalDNS:
		nl.DNS = []string{router}
		nl.Upstream = append([]string{}, lan.DNS...)
	case len(lan.DNS) > 0:
		nl.DNS = append([]string{}, lan.DNS...)
	default:
		nl.DNS = []string{router}
	}
}

// lease turns networkd's CLOCK_BOOTTIME timers into seconds from now.
func (s *Service) lease(st netcfg.LinkStatus) *types.DhcpLease {
	l := &types.DhcpLease{RenewIn: -1, ExpiresIn: -1}
	var valid uint64
	for _, a := range st.Addrs {
		if strings.EqualFold(a.Source, "dhcpv4") {
			l.Server, valid = a.Provider, a.ValidUSec
			break
		}
	}
	now, ok := s.d.Uptime()
	if !ok {
		return l
	}
	left := func(usec uint64) int64 {
		if usec == 0 {
			return -1
		}
		return max(0, int64(time.Duration(usec)*time.Microsecond-now)/int64(time.Second))
	}
	l.RenewIn, l.ExpiresIn = left(st.LeaseRenewUSec), left(valid)
	return l
}

// ---- port settings ----------------------------------------------------------

// SetIface stores (nil: removes) Cortex's setting for one port and applies
// it with the automatic revert.
func (s *Service) SetIface(ctx context.Context, name string, c *types.IfaceConfig, mgmt string) (types.GatewayData, error) {
	name = strings.TrimSpace(name)
	return s.change(ctx, mgmt, func(st *stored, v hostView) (string, error) {
		var link *netcfg.Link
		for i := range v.links {
			if v.links[i].Name == name {
				link = &v.links[i]
			}
		}
		if link == nil {
			return "", invalid("interface %q does not exist", name)
		}
		if !physical(*link) {
			return "", invalid("only a physical Ethernet port can be configured here")
		}
		if st.Lan != nil && st.Lan.Iface == name {
			return "", invalid("%s is the LAN; change it in the LAN gateway", name)
		}
		if c == nil {
			if _, ok := st.Ifaces[name]; !ok {
				return "", invalid("%s already uses the system's settings", name)
			}
			delete(st.Ifaces, name)
			return fmt.Sprintf("%s back to the system's settings", name), nil
		}
		n, err := normalizeIface(name, *c, v, *st)
		if err != nil {
			return "", err
		}
		if st.Ifaces == nil {
			st.Ifaces = map[string]storedIface{}
		}
		st.Ifaces[name] = n
		if n.Mode == "dhcp" {
			return fmt.Sprintf("%s: address from DHCP", name), nil
		}
		return fmt.Sprintf("%s: static %s", name, n.Address), nil
	})
}

// normalizeIface validates a port setting against the live interfaces.
func normalizeIface(name string, in types.IfaceConfig, v hostView, st stored) (storedIface, error) {
	uplink := name == v.def.Dev || v.def.Dev == ""
	dns := []string{}
	for _, d := range in.DNS {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		a, err := netip.ParseAddr(d)
		if err != nil || !a.Is4() {
			return storedIface{}, invalid("DNS server %q is not an IPv4 address", d)
		}
		dns = append(dns, a.String())
	}
	if len(dns) > 3 {
		return storedIface{}, invalid("at most 3 DNS servers")
	}
	out := storedIface{IfaceConfig: types.IfaceConfig{DNS: dns}, Uplink: uplink}
	switch strings.ToLower(strings.TrimSpace(in.Mode)) {
	case "dhcp":
		out.Mode = "dhcp"
		if uplink && v.resolv && len(dns) == 0 {
			return out, invalid("%s holds the default route and no systemd-resolved runs here: give at least one DNS server, Cortex writes them to /etc/resolv.conf", name)
		}
		return out, nil
	case "static":
		out.Mode = "static"
	default:
		return out, invalid("mode must be dhcp or static")
	}
	pfx, err := netip.ParsePrefix(strings.TrimSpace(in.Address))
	if err != nil || !pfx.Addr().Is4() {
		return out, invalid("address must look like 192.168.1.100/24")
	}
	if pfx.Bits() < 8 || pfx.Bits() > 30 {
		return out, invalid("use a prefix between /8 and /30")
	}
	if n := netcfg.HostNumber(pfx, pfx.Addr()); n < 1 || n > netcfg.HostCount(pfx) {
		return out, invalid("%s is the network or broadcast address of %s", pfx.Addr(), pfx.Masked())
	}
	for _, l := range v.links {
		if l.Name == name {
			continue
		}
		for _, a := range l.Addrs {
			if netcfg.Overlaps(a, pfx) {
				return out, invalid("%s overlaps %s on %s", pfx.Masked(), a.Masked(), l.Name)
			}
		}
	}
	if st.Lan != nil {
		if p, err := netip.ParsePrefix(st.Lan.Address); err == nil && netcfg.Overlaps(p, pfx) {
			return out, invalid("%s overlaps the LAN %s", pfx.Masked(), p.Masked())
		}
	}
	out.Address = pfx.String()
	gw := strings.TrimSpace(in.Gateway)
	switch {
	case gw == "" && uplink:
		return out, invalid("%s holds the default route: give it a gateway, or the server loses the internet", name)
	case gw != "" && !uplink:
		return out, invalid("only the WAN (%s) may have a gateway; leave it empty", v.def.Dev)
	case gw != "":
		g, err := netip.ParseAddr(gw)
		if err != nil || !g.Is4() || !pfx.Masked().Contains(g) || g == pfx.Addr() {
			return out, invalid("gateway %q must be another address in %s", gw, pfx.Masked())
		}
		out.Gateway = g.String()
	}
	if uplink && len(dns) == 0 {
		return out, invalid("give at least one DNS server")
	}
	return out, nil
}

func toIface(name string, c storedIface) (netcfg.Iface, error) {
	f := netcfg.Iface{Name: name, DHCP: c.Mode == "dhcp", Uplink: c.Uplink}
	for _, d := range c.DNS {
		a, err := netip.ParseAddr(d)
		if err != nil {
			return f, err
		}
		f.DNS = append(f.DNS, a)
	}
	if f.DHCP {
		return f, nil
	}
	p, err := netip.ParsePrefix(c.Address)
	if err != nil {
		return f, err
	}
	f.Address = p
	if c.Gateway != "" {
		if f.Gateway, err = netip.ParseAddr(c.Gateway); err != nil {
			return f, err
		}
	}
	return f, nil
}

// ---- DHCP renew / release -----------------------------------------------------

// DhcpAction renews a port's lease, or releases it and asks for a new one
// (the address may change). It waits a few seconds for the new lease so the
// answer shows it.
func (s *Service) DhcpAction(ctx context.Context, name, action, mgmt string) (types.GatewayData, error) {
	if !s.busy.TryLock() {
		return types.GatewayData{}, ErrBusy
	}
	defer s.busy.Unlock()
	s.mu.Lock()
	if err := s.dhcpStart(ctx, strings.TrimSpace(name), action); err != nil {
		d, _ := s.dataLocked(ctx, mgmt)
		s.mu.Unlock()
		return d, err
	}
	s.mu.Unlock()
	if action == "release" {
		s.d.Sleep(2 * time.Second) // the old address goes first
	}
	for i := 0; i < 16; i++ {
		out, err := s.d.Run(ctx, []string{"networkctl", "status", name, "--json=short", "--no-pager"})
		if err == nil && netcfg.ParseLinkStatus(out).Mode() == "dhcp" {
			break
		}
		s.d.Sleep(500 * time.Millisecond)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dataLocked(ctx, mgmt)
}

func (s *Service) dhcpStart(ctx context.Context, name, action string) error {
	if action != "renew" && action != "release" {
		return invalid("action must be renew or release")
	}
	v, err := s.observe(ctx)
	if err != nil {
		return err
	}
	var link *netcfg.Link
	for i := range v.links {
		if v.links[i].Name == name {
			link = &v.links[i]
		}
	}
	if link == nil || !physical(*link) {
		return invalid("%q is not a physical Ethernet port", name)
	}
	if s.cfg.Lan != nil && s.cfg.Lan.Iface == name {
		return invalid("%s is the LAN; Cortex is its DHCP server, not a client", name)
	}
	st := v.status[name]
	own, ok := s.cfg.Ifaces[name]
	if st.Mode() != "dhcp" && st.LeaseRenewUSec == 0 && (!ok || own.Mode != "dhcp") {
		return invalid("%s does not get its address from DHCP", name)
	}
	verb := "renew"
	if action == "release" {
		// reconfigure stops the DHCP client, which sends DHCPRELEASE
		// (SendRelease=yes), then starts over with a fresh DISCOVER.
		verb = "reconfigure"
	}
	if out, err := s.d.Run(ctx, []string{"networkctl", verb, name}); err != nil {
		return fmt.Errorf("networkctl %s: %s", verb, firstLine(out, err))
	}
	log.Printf("gateway: DHCP %s on %s", action, name)
	return nil
}

// ---- name.local (avahi) -------------------------------------------------------

const avahiUnit = "avahi-daemon"

var mdnsName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func (s *Service) serviceActive(ctx context.Context, unit string) bool {
	out, err := s.d.Run(ctx, []string{"systemctl", "is-active", unit})
	return err == nil && strings.TrimSpace(out) == "active"
}

func (s *Service) mdnsInfo(ctx context.Context) types.MdnsInfo {
	m := types.MdnsInfo{Installed: s.d.HasAvahi(), Name: "cortex"}
	if h, err := s.d.Hostname(); err == nil {
		m.Hostname = strings.ToLower(h)
	}
	if c := s.cfg.Mdns; c != nil {
		m.Enabled = c.Enabled
		if c.Name != "" {
			m.Name = c.Name
		}
	}
	if m.Installed {
		m.Active = s.serviceActive(ctx, avahiUnit)
	}
	return m
}

// SetMdns turns the <name>.local announcement on or off. Off puts avahi
// back on the system hostname; it does not stop avahi.
func (s *Service) SetMdns(ctx context.Context, r types.MdnsRequest, mgmt string) (types.GatewayData, error) {
	if !s.busy.TryLock() {
		return types.GatewayData{}, ErrBusy
	}
	defer s.busy.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	r.Name = strings.ToLower(strings.TrimSpace(r.Name))
	if r.Name == "" {
		r.Name = "cortex"
	}
	fail := func(err error) (types.GatewayData, error) {
		d, _ := s.dataLocked(ctx, mgmt)
		return d, err
	}
	if !mdnsName.MatchString(r.Name) {
		return fail(invalid("%q is not a valid name: letters, digits and dashes, up to 63", r.Name))
	}
	if r.Enabled && !s.d.HasAvahi() {
		return fail(invalid("avahi-daemon is not installed; install it on the Dependencies page"))
	}
	if err := s.applyMdns(ctx, r.Enabled, r.Name); err != nil {
		return fail(err)
	}
	s.reloadLocked()
	s.cfg.Mdns = &r
	if err := s.save(); err != nil {
		log.Printf("gateway: save config: %v", err)
	}
	return s.dataLocked(ctx, mgmt)
}

// applyMdns sets avahi's host-name and (re)starts it when needed. A restart
// that fails puts the old file back.
func (s *Service) applyMdns(ctx context.Context, enabled bool, name string) error {
	b, err := s.d.ReadFile(s.d.AvahiConf)
	if err != nil {
		if !enabled {
			return nil
		}
		return fmt.Errorf("read %s: %w", s.d.AvahiConf, err)
	}
	old := string(b)
	val := ""
	if enabled {
		val = name
	}
	next := netcfg.SetIniKey(old, "server", "host-name", val)
	changed := next != old
	if changed {
		if err := s.d.WriteFile(s.d.AvahiConf, []byte(next), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", s.d.AvahiConf, err)
		}
	}
	active := s.serviceActive(ctx, avahiUnit)
	if enabled {
		if out, err := s.d.Run(ctx, []string{"systemctl", "enable", avahiUnit}); err != nil {
			return fmt.Errorf("systemctl enable: %s", firstLine(out, err))
		}
	}
	if (enabled && (changed || !active)) || (!enabled && changed && active) {
		if out, err := s.d.Run(ctx, []string{"systemctl", "restart", avahiUnit}); err != nil {
			if changed {
				_ = s.d.WriteFile(s.d.AvahiConf, []byte(old), 0o644)
				_, _ = s.d.Run(ctx, []string{"systemctl", "restart", avahiUnit})
			}
			return fmt.Errorf("systemctl restart %s: %s", avahiUnit, firstLine(out, err))
		}
	}
	return nil
}

// ensureMdns keeps the announcement up: avahi installed later, stopped, or
// its file edited by hand.
func (s *Service) ensureMdns(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.cfg.Mdns
	if c == nil || !c.Enabled || !s.d.HasAvahi() {
		return
	}
	b, _ := s.d.ReadFile(s.d.AvahiConf)
	if netcfg.IniValue(string(b), "server", "host-name") == c.Name && s.serviceActive(ctx, avahiUnit) {
		return
	}
	// One try per retryEvery: a check that keeps failing must not restart
	// avahi every minute.
	if now := s.d.Now(); now.Sub(s.mdnsTry) < retryEvery {
		return
	} else {
		s.mdnsTry = now
	}
	if err := s.applyMdns(ctx, true, c.Name); err != nil {
		log.Printf("gateway: mdns: %v", err)
	}
}
