package gateway

import (
	"context"
	"fmt"
	"log"
	"maps"
	"net/netip"
	"sort"
	"strings"
	"time"
	"unicode"

	"cortex/api/internal/types"
	"cortex/api/lib/netcfg"
)

// Lease time bounds (types.LanConfig.LeaseMinutes).
const (
	MinLeaseMinutes = 5
	MaxLeaseMinutes = 7 * 1440
)

// pendingMoves folds a fixed address a device has not taken yet into one
// entry. A device given a fixed address keeps the one it holds until its
// next renewal (half its lease); until then it shows twice, once per
// address, and forgetting the old one does not help: it still answers
// there. The fixed address's entry takes the old one in CurrentIP, with
// when it renews (RenewAt: lease end minus half the lease time, as the
// device renews at half of it), and the old entry goes. A device already on
// its fixed address is left as is: any other entry of it is a stale
// duplicate (CleanClients).
func pendingMoves(list []types.GatewayClient, expires map[string]int64, leaseMin int, now time.Time) []types.GatewayClient {
	byMAC := map[string][]int{}
	for i, c := range list {
		if mac, ok := netcfg.NormalizeMAC(c.MAC); ok {
			byMAC[mac] = append(byMAC[mac], i)
		}
	}
	drop := map[int]bool{}
	for _, idx := range byMAC {
		fixed := -1
		for _, i := range idx {
			if list[i].Reserved {
				fixed = i
			}
		}
		if fixed < 0 || list[fixed].Lease || list[fixed].Reachable {
			continue
		}
		old := -1
		for _, i := range idx {
			c := list[i]
			if i == fixed || c.Reserved || !(c.Lease || c.Reachable) {
				continue
			}
			if old < 0 || (c.Lease && !list[old].Lease) {
				old = i
			}
		}
		if old < 0 {
			continue
		}
		f, o := &list[fixed], list[old]
		f.CurrentIP, f.Lease, f.Reachable, f.Via, f.Vpn = o.IP, o.Lease, o.Reachable, o.Via, o.Vpn
		if f.Hostname == "" {
			f.Hostname = o.Hostname
		}
		if exp := expires[o.IP]; exp > 0 {
			at := time.Unix(exp, 0).Add(-time.Duration(leaseMin) * time.Minute / 2)
			if at.Before(now) {
				at = now // overdue: any moment
			}
			f.RenewAt = at.UTC().Format(time.RFC3339)
		}
		drop[old] = true
	}
	if len(drop) == 0 {
		return list
	}
	out := list[:0:0]
	for i, c := range list {
		if !drop[i] {
			out = append(out, c)
		}
	}
	return out
}

// SetReservations replaces the LAN's fixed addresses (DHCP reservations),
// edited from the LAN devices list. It goes through the same checks and the
// same apply-then-keep flow as the rest of the LAN config.
func (s *Service) SetReservations(ctx context.Context, rs []types.DhcpReservation, mgmt string) (types.GatewayData, error) {
	if s.d.HostOnly {
		return types.GatewayData{}, ErrRouterOnly
	}
	return s.change(ctx, mgmt, func(c *stored, v hostView) (string, error) {
		if c.Lan == nil {
			return "", invalid("set up the LAN gateway first")
		}
		if len(rs) > 256 {
			return "", invalid("at most 256 fixed addresses")
		}
		lan := *c.Lan
		lan.Reservations = append([]types.DhcpReservation{}, rs...)
		n, err := normalizeLan(lan, v, mgmt, s.d.NetDir, c.Vpns, s.d.HasDnsmasq(), lanIface(*c))
		if err != nil {
			return "", err
		}
		// A device that loses its fixed address keeps its name.
		fixed := map[string]bool{}
		for _, r := range n.Reservations {
			fixed[r.MAC] = true
			c.setName(r.MAC, "")
		}
		for _, r := range c.Lan.Reservations {
			if !fixed[r.MAC] {
				c.setName(r.MAC, r.Name)
			}
		}
		c.Lan = &n
		return fmt.Sprintf("%d fixed LAN address(es)", len(n.Reservations)), nil
	})
}

// deviceName checks a name given to a LAN device.
func deviceName(s string) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) > 64 {
		return "", invalid("the name %q is too long", s)
	}
	if strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return "", invalid("the name %q has characters that cannot be shown", s)
	}
	return s, nil
}

// setName stores the name of a device without a fixed address; "" drops it.
func (c *stored) setName(mac, name string) {
	if name == "" {
		delete(c.Names, mac)
		return
	}
	if c.Names == nil {
		c.Names = map[string]string{}
	}
	c.Names[mac] = name
}

// givenNames are the names given to LAN devices, by MAC.
func (s *Service) givenNames(lan types.LanConfig) map[string]string {
	out := map[string]string{}
	for mac, name := range s.cfg.Names {
		out[mac] = name
	}
	for _, r := range lan.Reservations {
		if r.Name != "" {
			out[r.MAC] = r.Name
		}
	}
	return out
}

// RenameClient sets the name a LAN device is listed under. Only the name of a
// device with a fixed address is also its name on the network (dnsmasq hands
// it out), so only that one can be a network change, and only when what
// dnsmasq gets differs: new capitals alone do not restart it.
func (s *Service) RenameClient(ctx context.Context, mac, name, mgmt string) (types.GatewayData, error) {
	if s.d.HostOnly {
		return types.GatewayData{}, ErrRouterOnly
	}
	m, ok := netcfg.NormalizeMAC(mac)
	if !ok {
		return types.GatewayData{}, invalid("%q is not a MAC address", mac)
	}
	name, err := deviceName(name)
	if err != nil {
		return types.GatewayData{}, err
	}
	edit := func(c *stored) error {
		if c.Lan == nil {
			return invalid("set up the LAN gateway first")
		}
		for i := range c.Lan.Reservations {
			if c.Lan.Reservations[i].MAC == m {
				c.Lan.Reservations[i].Name = name
				return nil
			}
		}
		if _, known := c.Names[m]; !known && name != "" && len(c.Names) >= 1024 {
			return invalid("at most 1024 named devices")
		}
		c.setName(m, name)
		return nil
	}
	if d, done, err := s.renameOnly(ctx, mgmt, edit); done || err != nil {
		return d, err
	}
	return s.change(ctx, mgmt, func(c *stored, _ hostView) (string, error) {
		return fmt.Sprintf("name of %s", m), edit(c)
	})
}

// renameOnly saves the edit when it leaves the network's files as they are.
// done is false when it does not: nothing was saved then.
func (s *Service) renameOnly(ctx context.Context, mgmt string, edit func(*stored) error) (d types.GatewayData, done bool, err error) {
	if !s.busy.TryLock() {
		return types.GatewayData{}, false, ErrBusy
	}
	defer s.busy.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	fail := func(err error) (types.GatewayData, bool, error) {
		d, _ := s.dataLocked(ctx, mgmt)
		return d, false, err
	}
	if s.pending != nil {
		return fail(ErrPending)
	}
	s.reloadLocked()
	next := s.cfg.clone()
	if err := edit(&next); err != nil {
		return fail(err)
	}
	have, err := s.render(s.cfg)
	if err != nil {
		return fail(err)
	}
	want, err := s.render(next)
	if err != nil {
		return fail(invalid("%v", err))
	}
	if !maps.Equal(have, want) {
		return types.GatewayData{}, false, nil
	}
	prev := s.cfg
	s.cfg = next
	if err := s.save(); err != nil {
		s.cfg = prev
		return fail(fmt.Errorf("save the name: %w", err))
	}
	d, err = s.dataLocked(ctx, mgmt)
	return d, true, err
}

// ForgetClient drops a LAN device from the list: its DHCP lease (dnsmasq
// only; networkd keeps its leases to itself) and the kernel's neighbour
// entry for it. A device still on the LAN shows up again when it next talks.
// A fixed address is config, not a sighting: remove the reservation instead.
func (s *Service) ForgetClient(ctx context.Context, ip, mgmt string) (types.GatewayData, error) {
	return s.clientEdit(ctx, mgmt, func(lan types.LanConfig) ([]string, error) {
		a, err := netip.ParseAddr(strings.TrimSpace(ip))
		if err != nil {
			return nil, invalid("%q is not an IP address", ip)
		}
		for _, r := range lan.Reservations {
			if r.IP == a.String() {
				return nil, invalid("%s is a fixed address; remove its fixed IP first", a)
			}
		}
		return []string{a.String()}, nil
	})
}

// CleanClients removes duplicate LAN devices: entries that share a MAC
// address, such as the address a device had before it got a fixed one. Per
// MAC it keeps, in order, the fixed address, the address holding a lease,
// the address that answers now; the rest are forgotten like ForgetClient.
func (s *Service) CleanClients(ctx context.Context, mgmt string) (types.GatewayData, error) {
	return s.clientEdit(ctx, mgmt, func(lan types.LanConfig) ([]string, error) {
		return duplicateClients(s.clients(ctx, lan)), nil
	})
}

// clientEdit runs a LAN device edit under the gateway locks and refuses it
// while a change waits to be kept (that change may move the LAN).
func (s *Service) clientEdit(ctx context.Context, mgmt string, pick func(types.LanConfig) ([]string, error)) (types.GatewayData, error) {
	if s.d.HostOnly {
		return types.GatewayData{}, ErrRouterOnly
	}
	if !s.busy.TryLock() {
		return types.GatewayData{}, ErrBusy
	}
	defer s.busy.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	fail := func(err error) (types.GatewayData, error) {
		d, _ := s.dataLocked(ctx, mgmt)
		return d, err
	}
	if s.pending != nil {
		return fail(ErrPending)
	}
	if s.cfg.Lan == nil {
		return fail(invalid("set up the LAN gateway first"))
	}
	ips, err := pick(*s.cfg.Lan)
	if err != nil {
		return fail(err)
	}
	if err := s.forgetLocked(ctx, *s.cfg.Lan, ips); err != nil {
		return fail(err)
	}
	return s.dataLocked(ctx, mgmt)
}

// forgetLocked drops the leases and neighbour entries of ips.
func (s *Service) forgetLocked(ctx context.Context, lan types.LanConfig, ips []string) error {
	if len(ips) == 0 {
		return nil
	}
	drop := map[string]bool{}
	for _, ip := range ips {
		drop[ip] = true
	}
	if dhcpEngine(&lan) == "dnsmasq" {
		if err := s.dropLeases(ctx, drop); err != nil {
			return err
		}
	}
	for _, ip := range ips {
		// No entry is fine: the device is gone from the table already.
		_, _ = s.d.Run(ctx, []string{"ip", "neigh", "del", ip, "dev", lan.Iface})
	}
	log.Printf("gateway: forgot LAN device(s) %s", strings.Join(ips, ", "))
	return nil
}

// dropLeases removes the dnsmasq leases of drop. dnsmasq keeps its leases in
// memory and rewrites the file, so it is stopped around the edit.
func (s *Service) dropLeases(ctx context.Context, drop map[string]bool) error {
	b, err := s.d.ReadFile(s.d.LeaseFile)
	if err != nil {
		return nil // no lease file: nothing leased
	}
	keep, changed := removeLeaseLines(string(b), drop)
	if !changed {
		return nil
	}
	if out, err := s.d.Run(ctx, []string{"systemctl", "stop", netcfg.DnsmasqUnitName}); err != nil {
		return fmt.Errorf("stop %s: %s", netcfg.DnsmasqUnitName, firstLine(out, err))
	}
	werr := s.d.WriteFile(s.d.LeaseFile, []byte(keep), 0o644)
	if out, err := s.d.Run(ctx, []string{"systemctl", "start", netcfg.DnsmasqUnitName}); err != nil {
		return fmt.Errorf("start %s: %s", netcfg.DnsmasqUnitName, firstLine(out, err))
	}
	if werr != nil {
		return fmt.Errorf("write %s: %w", s.d.LeaseFile, werr)
	}
	return nil
}

// removeLeaseLines drops the dnsmasq lease lines (expiry mac ip host id)
// whose address is in drop.
func removeLeaseLines(text string, drop map[string]bool) (string, bool) {
	var out []string
	changed := false
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		if f := strings.Fields(line); len(f) >= 3 && drop[f[2]] {
			changed = true
			continue
		}
		if line != "" {
			out = append(out, line)
		}
	}
	if len(out) == 0 {
		return "", changed
	}
	return strings.Join(out, "\n") + "\n", changed
}

// duplicateClients lists the addresses to forget so that each MAC keeps one
// entry: the fixed address first, then a leased one, then one that answers.
// A fixed address is never listed.
func duplicateClients(cs []types.GatewayClient) []string {
	byMAC := map[string][]types.GatewayClient{}
	for _, c := range cs {
		if mac, ok := netcfg.NormalizeMAC(c.MAC); ok {
			byMAC[mac] = append(byMAC[mac], c)
		}
	}
	rank := func(c types.GatewayClient) int {
		r := 0
		if c.Reserved {
			r += 4
		}
		if c.Lease {
			r += 2
		}
		if c.Reachable {
			r++
		}
		return r
	}
	var drop []string
	for _, group := range byMAC {
		if len(group) < 2 {
			continue
		}
		best := 0
		for i, c := range group {
			if rank(c) > rank(group[best]) {
				best = i
			}
		}
		for i, c := range group {
			if i != best && !c.Reserved {
				drop = append(drop, c.IP)
			}
		}
	}
	sort.Strings(drop)
	return drop
}
