// internal/gateway/firewall.go - the router's firewall and static routes.
//
// Aliases name groups of addresses; rules (first match wins) allow or block
// forwarded traffic between "any", "lan", an alias or a literal address; a
// static route sends a subnet through another gateway. A change goes through
// the same apply-then-keep flow as every gateway change (change()), so a
// rule or route nobody confirms is undone. The kernel state is put back on
// every pass of EnsureForward (it does not survive a reboot). With no rule
// and no route Cortex writes nothing: it only reads the chain and the routes
// it would own.
package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"strings"

	"cortex/api/internal/types"
	"cortex/api/lib/netcfg"
)

const (
	maxAliases = 64
	maxMembers = 64
	maxRules   = 200
	maxSpecs   = 1000
	maxRoutes  = 64
)

var (
	aliasRe  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	ruleIDRe = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)
	devRe    = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,15}$`)
)

func (c stored) firewall() types.FirewallConfig {
	if c.Firewall == nil {
		return types.FirewallConfig{Aliases: []types.FwAlias{}, Rules: []types.FwRule{}, Routes: []types.StaticRoute{}}
	}
	f := *c.Firewall
	if f.Aliases == nil {
		f.Aliases = []types.FwAlias{}
	}
	if f.Rules == nil {
		f.Rules = []types.FwRule{}
	}
	if f.Routes == nil {
		f.Routes = []types.StaticRoute{}
	}
	return f
}

// lanPrefix is the LAN subnet, if a LAN is set up.
func (c stored) lanPrefix() (netip.Prefix, bool) {
	if c.Lan == nil {
		return netip.Prefix{}, false
	}
	p, err := netip.ParsePrefix(c.Lan.Address)
	return p.Masked(), err == nil
}

func parseAddrOrPrefix(v string) (netip.Prefix, error) {
	if strings.Contains(v, "/") {
		p, err := netip.ParsePrefix(v)
		if err != nil || !p.Addr().Is4() {
			return netip.Prefix{}, fmt.Errorf("%q is not an IPv4 subnet", v)
		}
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(v)
	if err != nil || !a.Is4() {
		return netip.Prefix{}, fmt.Errorf("%q is not an IPv4 address", v)
	}
	return netip.PrefixFrom(a, 32), nil
}

// resolve turns a rule end into prefixes (nil: any address).
func resolve(end string, aliases map[string][]netip.Prefix, c stored) ([]netip.Prefix, error) {
	switch end {
	case "", "any":
		return nil, nil
	case "lan":
		p, ok := c.lanPrefix()
		if !ok {
			return nil, fmt.Errorf("\"lan\" needs a LAN set up")
		}
		return []netip.Prefix{p}, nil
	}
	if ps, ok := aliases[end]; ok {
		return ps, nil
	}
	p, err := parseAddrOrPrefix(end)
	if err != nil {
		return nil, fmt.Errorf("%q is neither an alias nor an address", end)
	}
	return []netip.Prefix{p}, nil
}

// compileFirewall checks f against c and the host and returns the normalized
// config and the kernel rules. mgmt is the address the UI talks to: a route
// may not capture it.
func compileFirewall(f types.FirewallConfig, c stored, v hostView, mgmt string) (types.FirewallConfig, []netcfg.FwRule, []netcfg.StaticRoute, error) {
	out := types.FirewallConfig{Aliases: []types.FwAlias{}, Rules: []types.FwRule{}, Routes: []types.StaticRoute{}}
	if len(f.Aliases) > maxAliases || len(f.Rules) > maxRules || len(f.Routes) > maxRoutes {
		return out, nil, nil, invalid("at most %d aliases, %d rules and %d routes", maxAliases, maxRules, maxRoutes)
	}
	aliases := map[string][]netip.Prefix{}
	for _, a := range f.Aliases {
		a.Name = strings.TrimSpace(a.Name)
		if !aliasRe.MatchString(a.Name) || a.Name == "any" || a.Name == "lan" {
			return out, nil, nil, invalid("alias %q: 1-32 lowercase letters, digits or dashes, not any or lan", a.Name)
		}
		if _, dup := aliases[a.Name]; dup {
			return out, nil, nil, invalid("alias %q is defined twice", a.Name)
		}
		if len(a.Members) == 0 || len(a.Members) > maxMembers {
			return out, nil, nil, invalid("alias %s needs 1-%d addresses", a.Name, maxMembers)
		}
		var ps []netip.Prefix
		var members []string
		for _, m := range a.Members {
			p, err := parseAddrOrPrefix(strings.TrimSpace(m))
			if err != nil {
				return out, nil, nil, invalid("alias %s: %v", a.Name, err)
			}
			ps = append(ps, p)
			if p.Bits() == 32 {
				members = append(members, p.Addr().String())
			} else {
				members = append(members, p.String())
			}
		}
		aliases[a.Name] = ps
		out.Aliases = append(out.Aliases, types.FwAlias{Name: a.Name, Members: members, Note: strings.TrimSpace(a.Note)})
	}
	var rules []netcfg.FwRule
	ids := map[string]bool{}
	specs := 0
	for i, r := range f.Rules {
		r.ID = strings.TrimSpace(r.ID)
		if r.ID == "" {
			for n := i + 1; ; n++ {
				if id := fmt.Sprintf("r%d", n); !ids[id] && !idTaken(f.Rules, id) {
					r.ID = id
					break
				}
			}
		}
		if !ruleIDRe.MatchString(r.ID) || ids[r.ID] {
			return out, nil, nil, invalid("rule id %q is invalid or repeated", r.ID)
		}
		ids[r.ID] = true
		r.Name = strings.TrimSpace(r.Name)
		if len(r.Name) > 60 {
			return out, nil, nil, invalid("rule %s: name is longer than 60 characters", r.ID)
		}
		if r.Action != "allow" && r.Action != "block" {
			return out, nil, nil, invalid("rule %s: action must be allow or block", r.ID)
		}
		if r.Proto == "" {
			r.Proto = "any"
		}
		switch r.Proto {
		case "any", "icmp":
			if r.Ports != "" {
				return out, nil, nil, invalid("rule %s: ports need tcp or udp", r.ID)
			}
		case "tcp", "udp":
			if r.Ports != "" {
				if err := netcfg.CheckPorts(r.Ports); err != nil {
					return out, nil, nil, invalid("rule %s: %v", r.ID, err)
				}
			}
		default:
			return out, nil, nil, invalid("rule %s: protocol must be any, tcp, udp or icmp", r.ID)
		}
		if r.From == "" {
			r.From = "any"
		}
		if r.To == "" {
			r.To = "any"
		}
		src, err := resolve(r.From, aliases, c)
		if err != nil {
			return out, nil, nil, invalid("rule %s: from %v", r.ID, err)
		}
		dst, err := resolve(r.To, aliases, c)
		if err != nil {
			return out, nil, nil, invalid("rule %s: to %v", r.ID, err)
		}
		r.Hits = 0
		out.Rules = append(out.Rules, r)
		if !r.Enabled {
			continue
		}
		specs += max(len(src), 1) * max(len(dst), 1)
		if specs > maxSpecs {
			return out, nil, nil, invalid("the rules expand to more than %d kernel rules; use subnets", maxSpecs)
		}
		proto := r.Proto
		if proto == "any" {
			proto = ""
		}
		rules = append(rules, netcfg.FwRule{ID: r.ID, Block: r.Action == "block", Src: src, Dst: dst, Proto: proto, Ports: r.Ports})
	}
	var mgmtAddr netip.Addr
	if a, err := netip.ParseAddr(mgmt); err == nil {
		mgmtAddr = a.Unmap()
	}
	var routes []netcfg.StaticRoute
	seen := map[netip.Prefix]bool{}
	for _, rt := range f.Routes {
		dst, err := netip.ParsePrefix(strings.TrimSpace(rt.Dst))
		if err != nil || !dst.Addr().Is4() {
			return out, nil, nil, invalid("route %q: destination must be an IPv4 subnet like 10.9.0.0/24", rt.Dst)
		}
		dst = dst.Masked()
		if dst.Bits() == 0 {
			return out, nil, nil, invalid("route %s: the default route is the WAN's; it cannot be a static route", dst)
		}
		if seen[dst] {
			return out, nil, nil, invalid("route %s is listed twice", dst)
		}
		seen[dst] = true
		via, err := netip.ParseAddr(strings.TrimSpace(rt.Via))
		if err != nil || !via.Is4() {
			return out, nil, nil, invalid("route %s: gateway must be an IPv4 address", dst)
		}
		if mgmtAddr.IsValid() && dst.Contains(mgmtAddr) {
			return out, nil, nil, invalid("route %s would carry %s, the address you reach Cortex on", dst, mgmtAddr)
		}
		if lan, ok := c.lanPrefix(); ok && lan.Overlaps(dst) {
			return out, nil, nil, invalid("route %s overlaps the LAN %s", dst, lan)
		}
		dev := strings.TrimSpace(rt.Dev)
		if dev != "" && (!devRe.MatchString(dev) || !hasLink(v.links, dev)) {
			return out, nil, nil, invalid("route %s: no interface %q", dst, dev)
		}
		routes = append(routes, netcfg.StaticRoute{Dst: dst, Via: via, Dev: dev})
		out.Routes = append(out.Routes, types.StaticRoute{Dst: dst.String(), Via: via.String(), Dev: dev, Note: strings.TrimSpace(rt.Note)})
	}
	return out, rules, routes, nil
}

func idTaken(rules []types.FwRule, id string) bool {
	for _, r := range rules {
		if strings.TrimSpace(r.ID) == id {
			return true
		}
	}
	return false
}

// SetFirewall replaces the aliases, rules and routes (kept only if confirmed).
func (s *Service) SetFirewall(ctx context.Context, f types.FirewallConfig, mgmt string) (types.FirewallData, error) {
	if s.d.HostOnly {
		return types.FirewallData{}, ErrRouterOnly
	}
	_, err := s.change(ctx, mgmt, func(c *stored, v hostView) (string, error) {
		norm, rules, routes, err := compileFirewall(f, *c, v, mgmt)
		if err != nil {
			return "", err
		}
		if len(norm.Aliases)+len(norm.Rules)+len(norm.Routes) == 0 {
			c.Firewall = nil
		} else {
			c.Firewall = &norm
		}
		return fmt.Sprintf("firewall: %d rules (%d on), %d routes", len(norm.Rules), len(rules), len(routes)), nil
	})
	d, gerr := s.Firewall(ctx)
	if err != nil {
		return d, err
	}
	return d, gerr
}

// Firewall is the page: the stored config with the kernel's counters.
func (s *Service) Firewall(ctx context.Context) (types.FirewallData, error) {
	if s.d.HostOnly {
		return types.FirewallData{}, ErrRouterOnly
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.cfg.firewall()
	d := types.FirewallData{FirewallConfig: f, Builtins: []types.FwAlias{{Name: "any", Members: []string{"0.0.0.0/0"}, Note: "every address"}}}
	if p, ok := s.cfg.lanPrefix(); ok {
		d.Builtins = append(d.Builtins, types.FwAlias{Name: "lan", Members: []string{p.String()}, Note: "the LAN subnet"})
	}
	if p := s.pending; p != nil {
		d.Pending = &types.PendingChange{Summary: p.summary, Deadline: p.deadline.UTC().Format("2006-01-02T15:04:05Z07:00")}
	}
	want := s.wantSpecs()
	if listing, err := s.d.Run(ctx, []string{"iptables", "-t", "filter", "-v", "-S", netcfg.FwChain}); err == nil {
		have, hits := netcfg.FwListing(listing, netcfg.FwChain)
		d.Applied = len(want) > 0 && netcfg.SameSpecs(have, want)
		rules := append([]types.FwRule(nil), f.Rules...)
		for i := range rules {
			rules[i].Hits = hits[rules[i].ID]
			if rules[i].Action == "block" {
				d.Dropped += hits[rules[i].ID]
			}
		}
		d.Rules = rules
	} else {
		d.Applied = len(want) == 0
	}
	have := s.cortexRoutes(ctx)
	routes := append([]types.StaticRoute(nil), f.Routes...)
	for i, r := range routes {
		routes[i].Active = have[r.Dst] != ""
	}
	d.Routes = routes
	// Empty lists, never null: the page reads their length.
	if d.Aliases == nil {
		d.Aliases = []types.FwAlias{}
	}
	if d.Rules == nil {
		d.Rules = []types.FwRule{}
	}
	if d.Routes == nil {
		d.Routes = []types.StaticRoute{}
	}
	return d, nil
}

// wantSpecs is the chain the stored config asks for.
func (s *Service) wantSpecs() [][]string {
	if s.cfg.Firewall == nil {
		return nil
	}
	_, rules, _, err := compileFirewall(*s.cfg.Firewall, s.cfg, hostView{}, "")
	if err != nil {
		return nil
	}
	return netcfg.FirewallSpecs(rules)
}

func (s *Service) wantRoutes() []netcfg.StaticRoute {
	if s.cfg.Firewall == nil || len(s.cfg.Firewall.Routes) == 0 {
		return nil
	}
	var out []netcfg.StaticRoute
	for _, r := range s.cfg.Firewall.Routes {
		dst, err1 := netip.ParsePrefix(r.Dst)
		via, err2 := netip.ParseAddr(r.Via)
		if err1 == nil && err2 == nil {
			out = append(out, netcfg.StaticRoute{Dst: dst.Masked(), Via: via, Dev: r.Dev})
		}
	}
	return out
}

func (s *Service) ipt(ctx context.Context, args ...string) (string, error) {
	return s.d.Run(ctx, append([]string{"iptables", "-t", "filter"}, args...))
}

// ensureFirewallLocked makes the kernel's chain and its jump match the
// stored rules. No rule: the jump and the chain go if they exist, and
// nothing is written otherwise.
func (s *Service) ensureFirewallLocked(ctx context.Context) error {
	if s.d.HostOnly {
		return nil
	}
	want := s.wantSpecs()
	parent := "DOCKER-USER"
	parentListing, err := s.ipt(ctx, "-S", parent)
	if err != nil {
		parent = "FORWARD"
		if parentListing, err = s.ipt(ctx, "-S", parent); err != nil {
			return nil // no iptables here
		}
	}
	jump := netcfg.FwJump()
	parentSpecs, _ := netcfg.FwListing(parentListing, parent)
	hasJump, jumpFirst := false, false
	for i, sp := range parentSpecs {
		if strings.Join(sp, " ") == strings.Join(jump, " ") {
			hasJump, jumpFirst = true, i == 0
		}
	}
	listing, chainErr := s.ipt(ctx, "-S", netcfg.FwChain)
	exists := chainErr == nil
	fail := func(what string, out string, err error) error {
		return fmt.Errorf("iptables %s: %s", what, firstLine(out, err))
	}
	if len(want) == 0 {
		if hasJump {
			if out, err := s.ipt(ctx, append([]string{"-D", parent}, jump...)...); err != nil {
				return fail("-D "+parent, out, err)
			}
		}
		if exists {
			if out, err := s.ipt(ctx, "-F", netcfg.FwChain); err != nil {
				return fail("-F", out, err)
			}
			if out, err := s.ipt(ctx, "-X", netcfg.FwChain); err != nil {
				return fail("-X", out, err)
			}
		}
		return nil
	}
	if !exists {
		if out, err := s.ipt(ctx, "-N", netcfg.FwChain); err != nil {
			return fail("-N", out, err)
		}
		listing = ""
	}
	if have, _ := netcfg.FwListing(listing, netcfg.FwChain); !netcfg.SameSpecs(have, want) {
		if out, err := s.ipt(ctx, "-F", netcfg.FwChain); err != nil {
			return fail("-F", out, err)
		}
		for _, sp := range want {
			if out, err := s.ipt(ctx, append([]string{"-A", netcfg.FwChain}, sp...)...); err != nil {
				return fail("-A", out, err)
			}
		}
	}
	// The jump goes first: the LAN's accept rule must not let traffic past
	// the firewall.
	if !jumpFirst {
		if hasJump {
			if out, err := s.ipt(ctx, append([]string{"-D", parent}, jump...)...); err != nil {
				return fail("-D "+parent, out, err)
			}
		}
		if out, err := s.ipt(ctx, append([]string{"-I", parent, "1"}, jump...)...); err != nil {
			return fail("-I "+parent, out, err)
		}
	}
	return nil
}

// cortexRoutes lists the kernel's routes tagged with Cortex's protocol, as
// destination -> "via dev".
func (s *Service) cortexRoutes(ctx context.Context) map[string]string {
	out, err := s.d.Run(ctx, []string{"ip", "-j", "route", "show", "proto", netcfg.RouteProto})
	have := map[string]string{}
	if err != nil {
		return have
	}
	var rs []struct {
		Dst     string `json:"dst"`
		Gateway string `json:"gateway"`
		Dev     string `json:"dev"`
		Proto   string `json:"protocol"`
	}
	if json.Unmarshal([]byte(out), &rs) != nil {
		return have
	}
	for _, r := range rs {
		// Only ours, whatever the listing holds (never the default route).
		if r.Proto != netcfg.RouteProto || r.Dst == "default" {
			continue
		}
		dst := r.Dst
		if !strings.Contains(dst, "/") {
			dst += "/32"
		}
		have[dst] = r.Gateway + " " + r.Dev
	}
	return have
}

// ensureRoutesLocked makes Cortex's static routes match the stored ones.
func (s *Service) ensureRoutesLocked(ctx context.Context) error {
	if s.d.HostOnly {
		return nil
	}
	want := s.wantRoutes()
	have := s.cortexRoutes(ctx)
	keep := map[string]bool{}
	for _, r := range want {
		dst := r.Dst.String()
		keep[dst] = true
		cur, ok := have[dst]
		if ok && strings.HasPrefix(cur, r.Via.String()+" ") && (r.Dev == "" || strings.HasSuffix(cur, " "+r.Dev)) {
			continue
		}
		if out, err := s.d.Run(ctx, append([]string{"ip", "route", "replace"}, netcfg.RouteArgs(r)...)); err != nil {
			return fmt.Errorf("ip route replace %s: %s", dst, firstLine(out, err))
		}
	}
	for dst := range have {
		if !keep[dst] {
			if out, err := s.d.Run(ctx, []string{"ip", "route", "del", dst, "proto", netcfg.RouteProto}); err != nil {
				return fmt.Errorf("ip route del %s: %s", dst, firstLine(out, err))
			}
		}
	}
	return nil
}
