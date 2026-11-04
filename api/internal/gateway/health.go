// internal/gateway/health.go - the live state of the LAN's services and
// routing, and the one-click actions that put them right: Cortex's dnsmasq
// unit (state, last error, a competing dnsmasq.service), kernel forwarding,
// and the NAT and forward rules.
//
// Auto-heal (heal.go) uses these checks to put things back on its own; the
// buttons here do the same on demand.
package gateway

import (
	"context"
	"fmt"
	"log"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/netcfg"
)

// distroDnsmasq is the unit the dnsmasq package ships. It listens on every
// interface (0.0.0.0:53), so it and Cortex's unit cannot both run.
const distroDnsmasq = "dnsmasq.service"

// retryEvery spaces automatic restarts of avahi, so a unit that cannot start
// is not restarted every minute.
const retryEvery = 5 * time.Minute

func (c stored) dnsmasqLan() bool { return c.Lan != nil && dhcpEngine(c.Lan) == "dnsmasq" }

func (c stored) sharing() bool { return c.Lan != nil && !c.Lan.Isolated }

// unitState is systemd's word for a unit: active, inactive, failed, ...
// is-active exits non-zero for every state but active, so the output is
// read whatever the exit code.
func (s *Service) unitState(ctx context.Context, unit string) string {
	out, _ := s.d.Run(ctx, []string{"systemctl", "is-active", unit})
	st := strings.TrimSpace(out)
	if i := strings.LastIndexByte(st, '\n'); i >= 0 {
		st = st[i+1:]
	}
	if st == "" {
		return "unknown"
	}
	return st
}

func (s *Service) unitEnabled(ctx context.Context, unit string) bool {
	out, err := s.d.Run(ctx, []string{"systemctl", "is-enabled", unit})
	return err == nil && strings.TrimSpace(out) == "enabled"
}

var errLine = regexp.MustCompile(`(?i)fail|error|already in use|cannot|unknown|illegal|bad `)

// lastError is the newest line of a unit's journal that reads like an error.
func (s *Service) lastError(ctx context.Context, unit string) string {
	out, err := s.d.Run(ctx, []string{"journalctl", "-u", unit, "-n", "30", "-o", "cat", "--no-pager"})
	if err != nil {
		return ""
	}
	lines := strings.Split(out, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" && errLine.MatchString(l) {
			return l
		}
	}
	return ""
}

// dnsmasqConflict names the dnsmasq package's own service when it runs, or
// is enabled and will take the ports at the next boot.
func (s *Service) dnsmasqConflict(ctx context.Context) string {
	switch {
	case s.unitState(ctx, distroDnsmasq) == "active":
		return distroDnsmasq + " (from the dnsmasq package) is running and holds port 53 on every interface, so Cortex's DHCP server cannot start."
	case s.unitEnabled(ctx, distroDnsmasq):
		return distroDnsmasq + " (from the dnsmasq package) is enabled and will take port 53 at the next boot."
	}
	return ""
}

// dhcpServer is Cortex's dnsmasq as the page shows it.
func (s *Service) dhcpServer(ctx context.Context) *types.DhcpServer {
	if !s.cfg.dnsmasqLan() {
		return nil
	}
	d := &types.DhcpServer{Unit: netcfg.DnsmasqUnitName, State: s.unitState(ctx, netcfg.DnsmasqUnitName), Conflict: s.dnsmasqConflict(ctx)}
	if d.State != "active" {
		d.Error = s.lastError(ctx, netcfg.DnsmasqUnitName)
	}
	if b, err := s.d.ReadFile(s.d.LeaseFile); err == nil {
		d.Leases = len(netcfg.ParseDnsmasqLeases(string(b)))
	}
	return d
}

// ---- routing --------------------------------------------------------------

func (s *Service) ipForward() bool {
	b, err := s.d.ReadFile(s.d.ForwardProc)
	return err == nil && strings.TrimSpace(string(b)) == "1"
}

// routing checks each piece of the LAN's way out on its own.
func (s *Service) routing(ctx context.Context) *types.GatewayRouting {
	if s.cfg.Lan == nil {
		return nil
	}
	r := &types.GatewayRouting{IPForward: s.ipForward(), Sharing: s.cfg.sharing(), Nat: true, Forward: true}
	if b, err := s.d.ReadFile(s.d.SysctlConf); err == nil && strings.Contains(string(b), "net.ipv4.ip_forward=1") {
		r.Persisted = true
	}
	if !r.Sharing {
		return r
	}
	if _, err := s.d.Run(ctx, []string{"iptables", "-S", "DOCKER-USER"}); err == nil {
		for _, rule := range netcfg.ForwardRules(s.cfg.Lan.Iface) {
			if _, err := s.d.Run(ctx, append([]string{"iptables", "-C", "DOCKER-USER"}, rule...)); err != nil {
				r.Forward = false
			}
		}
	}
	pfx, err := netip.ParsePrefix(s.cfg.Lan.Address)
	if err != nil {
		r.Nat = false
		return r
	}
	for _, rule := range netcfg.NatRules(pfx, s.natOuts(ctx, s.cfg)...) {
		if _, err := s.d.Run(ctx, append([]string{"iptables", "-t", "nat", "-C", "POSTROUTING"}, rule...)); err != nil {
			r.Nat = false
		}
	}
	return r
}

// forwardWarning says why the LAN's forward or NAT rules are missing. The
// minute repair writes them with iptables; a host without it (Debian 13
// ships only nft) never gets them, and the repair has nothing to report.
func (s *Service) forwardWarning(ctx context.Context) string {
	if _, err := s.d.Run(ctx, []string{"iptables", "--version"}); err != nil {
		return "iptables is not installed, so Cortex cannot add the LAN's forward and NAT rules; LAN clients cannot reach the internet. Install it on the Dependencies page; Cortex adds the rules within a minute."
	}
	return "The forward or NAT rules are missing; LAN clients cannot reach the internet until they are restored."
}

// ensureIPForward turns kernel forwarding on while the LAN shares the
// internet. It is never turned off: Docker needs it as well.
func (s *Service) ensureIPForward(ctx context.Context) error {
	if !s.cfg.sharing() || s.ipForward() {
		return nil
	}
	if out, err := s.d.Run(ctx, []string{"sysctl", "-w", "net.ipv4.ip_forward=1"}); err != nil {
		return fmt.Errorf("sysctl: %s", firstLine(out, err))
	}
	log.Printf("gateway: turned IPv4 forwarding back on")
	return nil
}

// RepairRouting puts forwarding and every rule back now instead of within
// the minute.
func (s *Service) RepairRouting(ctx context.Context, mgmt string) (types.GatewayData, error) {
	if s.d.HostOnly {
		return types.GatewayData{}, ErrRouterOnly
	}
	if !s.busy.TryLock() {
		return types.GatewayData{}, ErrBusy
	}
	defer s.busy.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.Lan == nil {
		d, _ := s.dataLocked(ctx, mgmt)
		return d, invalid("set up the LAN gateway first")
	}
	err := s.ensureForwardLocked(ctx)
	d, _ := s.dataLocked(ctx, mgmt)
	return d, err
}

// ---- dnsmasq actions ----------------------------------------------------------

// DnsmasqAction restarts Cortex's dnsmasq, or takes the DNS/DHCP ports back
// from the dnsmasq package's service (stopped, disabled and masked, so an
// upgrade does not start it again) and then starts Cortex's.
func (s *Service) DnsmasqAction(ctx context.Context, action, mgmt string) (types.GatewayData, error) {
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
	if !s.cfg.dnsmasqLan() {
		return fail(invalid("the LAN does not use Cortex's dnsmasq"))
	}
	if s.pending != nil {
		return fail(ErrPending)
	}
	switch action {
	case "restart":
	case "take-over":
		for _, argv := range [][]string{{"systemctl", "disable", "--now", distroDnsmasq}, {"systemctl", "mask", distroDnsmasq}} {
			if out, err := s.d.Run(ctx, argv); err != nil {
				return fail(fmt.Errorf("%s: %s", strings.Join(argv[:2], " "), firstLine(out, err)))
			}
		}
		log.Printf("gateway: stopped, disabled and masked %s for Cortex's dnsmasq", distroDnsmasq)
	default:
		return fail(invalid("action must be restart or take-over"))
	}
	if err := s.startDnsmasq(ctx); err != nil {
		return fail(err)
	}
	return s.dataLocked(ctx, mgmt)
}

// startDnsmasq brings Cortex's files up to date (an older unit, a file
// edited by hand) and (re)starts the unit, reporting its own error line.
func (s *Service) startDnsmasq(ctx context.Context) error {
	files, err := s.render(s.cfg)
	if err != nil {
		return err
	}
	unitChanged := false
	for _, p := range []string{s.d.DnsmasqConf, s.d.DnsmasqUnit} {
		want, ok := files[p]
		if !ok {
			return invalid("the LAN hands out no addresses and answers no DNS, so dnsmasq has nothing to do")
		}
		if b, err := s.d.ReadFile(p); err == nil && string(b) == want {
			continue
		}
		if err := s.d.WriteFile(p, []byte(want), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", p, err)
		}
		unitChanged = unitChanged || p == s.d.DnsmasqUnit
	}
	if unitChanged {
		if out, err := s.d.Run(ctx, []string{"systemctl", "daemon-reload"}); err != nil {
			return fmt.Errorf("systemctl daemon-reload: %s", firstLine(out, err))
		}
	}
	_, _ = s.d.Run(ctx, []string{"systemctl", "enable", netcfg.DnsmasqUnitName})
	if out, err := s.d.Run(ctx, []string{"systemctl", "restart", netcfg.DnsmasqUnitName}); err != nil {
		why := s.lastError(ctx, netcfg.DnsmasqUnitName)
		if why == "" {
			why = firstLine(out, err)
		}
		return fmt.Errorf("%s did not start: %s", netcfg.DnsmasqUnitName, why)
	}
	return nil
}
