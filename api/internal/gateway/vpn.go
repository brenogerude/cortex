// internal/gateway/vpn.go - the VPNs LAN devices go through: any number of
// them, each with a routing table of its own. A VPN is a WireGuard config
// Cortex runs itself, or a container that holds the tunnel; the whole LAN or
// single devices are then sent to one of them.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"cortex/api/internal/types"
	"cortex/api/lib/netcfg"
)

const (
	vpnWireGuard = "wireguard"
	vpnContainer = "container"
)

// storedVPN is one VPN. Its id is "vpn<n>", and n is also its routing table's
// place after netcfg.VPNTable.
type storedVPN struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Backend    string `json:"backend"`
	Container  string `json:"container,omitempty"`
	Network    string `json:"network,omitempty"`
	Host       bool   `json:"host,omitempty"` // the container uses the host's network
	Enabled    bool   `json:"enabled"`
	KillSwitch bool   `json:"killSwitch"`
	WireGuard  string `json:"wireGuard,omitempty"` // the pasted config, re-parsed on load
	// Followers are the containers on this one's network that Cortex stopped
	// with it, to start again with it.
	Followers []string `json:"followers,omitempty"`
	// wasUp: the container already ran before the VPN was turned on, so an
	// undone change leaves it running.
	wasUp bool
}

// legacyVPN is the single VPN of a gateway.json saved before there could be
// several.
type legacyVPN struct {
	Backend    string `json:"backend,omitempty"` // "" or wireguard, gluetun
	Container  string `json:"container,omitempty"`
	Network    string `json:"network,omitempty"`
	Enabled    bool   `json:"enabled"`
	KillSwitch bool   `json:"killSwitch"`
	WireGuard  string `json:"wireGuard"`
}

// storedPolicies also reads the old form: {address, enabled}, all of them
// about the single VPN. One that was off meant the WAN, as no policy does.
type storedPolicies []types.VpnPolicy

func (p *storedPolicies) UnmarshalJSON(b []byte) error {
	var in []struct {
		types.VpnPolicy
		Enabled bool `json:"enabled"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	out := storedPolicies{}
	for _, x := range in {
		if x.Vpn == "" && x.Enabled {
			x.Vpn = vpnID(0)
		}
		if x.Vpn != "" {
			out = append(out, x.VpnPolicy)
		}
	}
	*p = out
	return nil
}

// migrate turns the old single VPN into the first of the list. It keeps
// table 51820, so the files already on the host stay right.
func (c *stored) migrate() {
	old := c.Legacy
	if old == nil {
		return
	}
	c.Legacy = nil
	if len(c.Vpns) > 0 {
		return
	}
	v := storedVPN{ID: vpnID(0), Enabled: old.Enabled, KillSwitch: old.KillSwitch}
	if old.Backend == "gluetun" {
		v.Backend, v.Name, v.Container, v.Network = vpnContainer, old.Container, old.Container, old.Network
	} else {
		v.Backend, v.Name, v.WireGuard = vpnWireGuard, "WireGuard", old.WireGuard
	}
	c.Vpns = []storedVPN{v}
}

func vpnID(n int) string { return "vpn" + strconv.Itoa(n) }

func (v storedVPN) table() int {
	n, _ := strconv.Atoi(strings.TrimPrefix(v.ID, "vpn"))
	return netcfg.VPNTable + n
}

// exclusive: the VPN cannot be on together with another one. Cortex runs one
// WireGuard tunnel, and a container on the host's network changes the
// server's own routes and firewall.
func (v storedVPN) exclusive() bool { return v.Backend == vpnWireGuard || v.Host }

func (c *stored) vpn(id string) *storedVPN {
	for i := range c.Vpns {
		if c.Vpns[i].ID == id {
			return &c.Vpns[i]
		}
	}
	return nil
}

// activeVPNs are the VPNs LAN devices can be routed to now.
func (c stored) activeVPNs() []storedVPN {
	var out []storedVPN
	if !c.sharing() {
		return out
	}
	for _, v := range c.Vpns {
		if v.Enabled {
			out = append(out, v)
		}
	}
	return out
}

// routing is what the LAN file needs about the VPNs. A device whose VPN is
// off follows the LAN, and a LAN whose VPN is off uses the WAN.
func (c stored) routing() netcfg.Routing {
	r := netcfg.Routing{}
	tables := map[string]int{types.ViaWan: netcfg.MainTable}
	for _, v := range c.activeVPNs() {
		tables[v.ID] = v.table()
		r.Tables = append(r.Tables, netcfg.VPNRoute{Table: v.table(), KillSwitch: v.KillSwitch})
	}
	if len(r.Tables) == 0 {
		return r
	}
	if c.LanVpn != "" {
		r.LANTable = tables[c.LanVpn]
	}
	for _, p := range c.Policies {
		t, ok := tables[p.Vpn]
		a, err := netip.ParseAddr(p.Address)
		if ok && err == nil {
			r.Clients = append(r.Clients, netcfg.ClientRoute{Addr: a, Table: t})
		}
	}
	return r
}

// exits says which VPN each LAN address leaves by: its own route, else the
// LAN's; "" is the WAN.
func (c stored) exits() func(ip string) string {
	on := map[string]bool{}
	for _, v := range c.activeVPNs() {
		on[v.ID] = true
	}
	lan := ""
	if on[c.LanVpn] {
		lan = c.LanVpn
	}
	own := map[string]string{}
	for _, p := range c.Policies {
		if p.Vpn == types.ViaWan {
			own[p.Address] = ""
		} else if on[p.Vpn] {
			own[p.Address] = p.Vpn
		}
	}
	return func(ip string) string {
		if v, ok := own[ip]; ok {
			return v
		}
		return lan
	}
}

// ---- the page --------------------------------------------------------------

// vpnData fills the VPN part of the page.
func (s *Service) vpnData(ctx context.Context, out *types.GatewayData, stat netcfg.LinkStats) {
	out.LanVpn = s.cfg.LanVpn
	out.Policies = append(out.Policies, s.cfg.Policies...)
	out.VpnContainers = s.vpnContainers(ctx)
	var followers map[string][]string
	for _, v := range s.cfg.Vpns {
		i := types.VpnInfo{ID: v.ID, Name: v.Name, Backend: v.Backend, Exclusive: v.exclusive(), Enabled: v.Enabled, KillSwitch: v.KillSwitch}
		if v.Backend == vpnWireGuard {
			if wg, err := netcfg.ParseWireGuard(v.WireGuard); err == nil {
				i.Address, i.Endpoint, i.PublicKey = wg.Address.String(), wg.Endpoint, wg.PublicKey
			}
			if v.Enabled {
				i.LinkUp, i.RxBytes, i.TxBytes = stat.Up, stat.RxBytes, stat.TxBytes
				if !i.LinkUp {
					out.Warnings = append(out.Warnings, fmt.Sprintf("The VPN %s is on but its tunnel interface is down.", v.Name))
				}
			}
			out.Vpns = append(out.Vpns, i)
			continue
		}
		if followers == nil {
			followers = s.followers(ctx)
		}
		t := s.inspectVPN(ctx, v)
		c := t.info
		c.Followers = append([]string{}, followers[t.id]...)
		i.Container, i.Address, i.LinkUp = &c, c.Address, c.Tunnel != ""
		out.Vpns = append(out.Vpns, i)
		if w := vpnWarning(v, c); w != "" {
			out.Warnings = append(out.Warnings, w)
		}
	}
}

func vpnWarning(v storedVPN, c types.VpnContainerInfo) string {
	left := "its devices use the WAN"
	if v.KillSwitch {
		left = "its devices have no internet (kill switch)"
	}
	switch {
	case !v.Enabled:
		return ""
	case !c.Found:
		return fmt.Sprintf("The container %s of the VPN %s does not exist; %s.", v.Container, v.Name, left)
	case !c.Running:
		return fmt.Sprintf("The container %s of the VPN %s is not running; %s. Turn the VPN off and on to start it.", v.Container, v.Name, left)
	case c.Tunnel == "":
		return fmt.Sprintf("The VPN %s has no tunnel yet; %s.", v.Name, left)
	case !c.ForwardReady:
		return fmt.Sprintf("%s does not forward LAN traffic into its tunnel yet; Cortex re-adds its rules every minute.", v.Container)
	}
	return ""
}

// ---- containers -------------------------------------------------------------

type dockerContainer struct {
	ID     string `json:"Id"`
	Config struct{ Image string }
	State  struct {
		Running bool
		Pid     int
		Health  *struct{ Status string }
	}
	HostConfig      struct{ NetworkMode string }
	NetworkSettings struct {
		Networks map[string]struct {
			IPAddress string
			Gateway   string
			NetworkID string
		}
	}
}

type dockerNetwork struct {
	ID      string `json:"Id"`
	Driver  string
	Options map[string]string
}

// vpnContainers lists the containers a VPN can use, stopped ones too. One
// with no network of its own cannot: its traffic belongs to another's.
func (s *Service) vpnContainers(ctx context.Context) []types.VpnContainer {
	list := []types.VpnContainer{}
	out, err := s.d.Run(ctx, []string{"docker", "ps", "-a", "--format", "{{.Names}}\t{{.Image}}\t{{.State}}\t{{.Networks}}"})
	if err != nil {
		return list
	}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimRight(l, "\r"), "\t")
		if len(f) != 4 || f[3] == "" || f[3] == "none" || s.cfg.Lan != nil && s.cfg.Lan.DNSContainer == f[0] {
			continue
		}
		c := types.VpnContainer{Name: f[0], Image: f[1], Running: f[2] == "running", Host: f[3] == "host", Networks: []string{}}
		if !c.Host {
			c.Networks = strings.Split(f[3], ",")
			sort.Strings(c.Networks)
		}
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list
}

func (s *Service) inspect(ctx context.Context, name string) (dockerContainer, error) {
	var c dockerContainer
	if !containerName.MatchString(name) {
		return c, fmt.Errorf("%q is not a container name", name)
	}
	out, err := s.d.Run(ctx, []string{"docker", "inspect", "--type", "container", "--format", "{{json .}}", name})
	if err != nil || json.Unmarshal([]byte(strings.TrimSpace(out)), &c) != nil {
		return c, fmt.Errorf("there is no container %s", name)
	}
	return c, nil
}

// bridge is the host's interface of a Docker network, "" when it has none (a
// macvlan network, say): the host then has no way into it.
func (s *Service) bridge(ctx context.Context, network string) string {
	out, err := s.d.Run(ctx, []string{"docker", "network", "inspect", "--format", "{{json .}}", network})
	var n dockerNetwork
	if err != nil || json.Unmarshal([]byte(strings.TrimSpace(out)), &n) != nil || n.Driver != "bridge" {
		return ""
	}
	if b := n.Options["com.docker.network.bridge.name"]; b != "" {
		return b
	}
	if len(n.ID) < 12 {
		return ""
	}
	return "br-" + n.ID[:12]
}

// followers are the running containers that use another's network, by that
// container's id. They lose the network when it stops.
func (s *Service) followers(ctx context.Context) map[string][]string {
	by := map[string][]string{}
	out, err := s.d.Run(ctx, []string{"docker", "ps", "-q", "--no-trunc"})
	ids := strings.Fields(out)
	if err != nil || len(ids) == 0 {
		return by
	}
	out, err = s.d.Run(ctx, append([]string{"docker", "inspect", "--format", "{{.Name}}\t{{.HostConfig.NetworkMode}}"}, ids...))
	if err != nil {
		return by
	}
	for _, l := range strings.Split(out, "\n") {
		name, mode, _ := strings.Cut(strings.TrimSpace(l), "\t")
		if id, ok := strings.CutPrefix(mode, "container:"); ok {
			by[id] = append(by[id], strings.TrimPrefix(name, "/"))
		}
	}
	for _, l := range by {
		sort.Strings(l)
	}
	return by
}

// vpnView is a VPN's container as found on the host: what the page shows and
// what it takes to route through it.
type vpnView struct {
	info types.VpnContainerInfo
	id   string
	gw   netip.Addr // the host's address on its bridge
	ipt  []string   // how iptables runs inside it
}

func (s *Service) inspectVPN(ctx context.Context, v storedVPN) vpnView {
	t := vpnView{info: types.VpnContainerInfo{Name: v.Container, Network: v.Network, Host: v.Host, Networks: []string{}, Followers: []string{}}}
	g := &t.info
	c, err := s.inspect(ctx, v.Container)
	if err != nil {
		return t
	}
	t.id = c.ID
	g.Found, g.Running, g.Host = true, c.State.Running, c.HostConfig.NetworkMode == "host"
	if c.State.Health != nil && g.Running {
		g.Health = c.State.Health.Status
	}
	if g.Host {
		if g.Running {
			g.Tunnel = s.hostTunnel(ctx)
		}
		g.ForwardReady = g.Tunnel != ""
		return t
	}
	for n := range c.NetworkSettings.Networks {
		g.Networks = append(g.Networks, n)
	}
	sort.Strings(g.Networks)
	g.Bridge = s.bridge(ctx, g.Network)
	nw := c.NetworkSettings.Networks[g.Network]
	gw, err := netip.ParseAddr(nw.Gateway)
	if !g.Running || nw.IPAddress == "" || err != nil {
		return t
	}
	g.Address, t.gw = nw.IPAddress, gw
	if g.Tunnel = s.tunnelIn(ctx, c.State.Pid); g.Tunnel == "" {
		return t
	}
	t.ipt = s.iptablesIn(ctx, v.Container, c.State.Pid)
	g.ForwardReady = true
	for _, r := range netcfg.TunnelRules(gw, g.Tunnel) {
		if _, err := s.d.Run(ctx, tunnelRule(t.ipt, r, "-C")); err != nil {
			g.ForwardReady = false
			break
		}
	}
	if strings.Contains(strings.ToLower(c.Config.Image), "gluetun") {
		g.PostRules = netcfg.GluetunPostRules(gw, g.Tunnel)
	}
	return t
}

// inNet runs a host program inside a container's network, so it works with
// images that ship neither ip nor iptables.
func inNet(pid int, argv ...string) []string {
	return append([]string{"nsenter", "-t", strconv.Itoa(pid), "-n"}, argv...)
}

// tunnelIn is the interface a container's internet traffic leaves by, "" when
// that is its plain Docker port: the tunnel is down.
func (s *Service) tunnelIn(ctx context.Context, pid int) string {
	if pid <= 0 {
		return ""
	}
	dev := s.routeDev(ctx, inNet(pid, "ip", "-j", "route", "get", "1.1.1.1"))
	if strings.HasPrefix(dev, "eth") || dev == "lo" {
		return ""
	}
	return dev
}

func (s *Service) routeDev(ctx context.Context, argv []string) string {
	out, err := s.d.Run(ctx, argv)
	var rs []struct{ Dev string }
	if err != nil || json.Unmarshal([]byte(strings.TrimSpace(out)), &rs) != nil || len(rs) == 0 {
		return ""
	}
	return rs[0].Dev
}

// hostTunnel is the tunnel a container on the host's network made: the one
// the server's own traffic uses, else the only other one there is.
func (s *Service) hostTunnel(ctx context.Context) string {
	out, err := s.d.Run(ctx, []string{"ip", "-j", "-d", "addr", "show"})
	if err != nil {
		return ""
	}
	links, err := netcfg.ParseAddrs(out)
	if err != nil {
		return ""
	}
	var tunnels []string
	for _, l := range links {
		mine := l.Name == netcfg.VPNIface || strings.HasPrefix(l.Name, "tailscale") || strings.HasPrefix(l.Name, "zt")
		if l.Up && !mine && (l.Kind == "tun" || l.Kind == "wireguard") {
			tunnels = append(tunnels, l.Name)
		}
	}
	if dev := s.routeDev(ctx, []string{"ip", "-j", "route", "get", "1.1.1.1"}); slices.Contains(tunnels, dev) {
		return dev
	}
	if len(tunnels) != 1 {
		return ""
	}
	return tunnels[0]
}

// iptablesIn is how to reach a container's firewall: its own iptables, which
// knows whether its rules are legacy or nft, else the host's.
func (s *Service) iptablesIn(ctx context.Context, name string, pid int) []string {
	own := []string{"docker", "exec", "-u", "0", name, "iptables"}
	if _, err := s.d.Run(ctx, append(slices.Clone(own), "-S", "FORWARD")); err == nil {
		return own
	}
	return inNet(pid, "iptables")
}

func tunnelRule(ipt []string, r netcfg.TunnelRule, op string) []string {
	argv := slices.Clone(ipt)
	if r.Table != "filter" {
		argv = append(argv, "-t", r.Table)
	}
	return append(append(argv, op, r.Chain), r.Spec...)
}

// ---- routes ------------------------------------------------------------------

// vpnOut is the interface LAN traffic for v is masqueraded out of.
func (s *Service) vpnOut(ctx context.Context, v storedVPN) string {
	switch {
	case v.Backend == vpnWireGuard:
		return netcfg.VPNIface
	case v.Host:
		return s.hostTunnel(ctx)
	}
	return s.bridge(ctx, v.Network)
}

// ensureVPNs keeps the route and the container rules of every VPN that is on.
// One that fails does not hold the others back.
func (s *Service) ensureVPNs(ctx context.Context) error {
	var errs []error
	for _, v := range s.cfg.activeVPNs() {
		if v.Backend == vpnContainer {
			errs = append(errs, s.ensureVPN(ctx, v))
		}
	}
	return errors.Join(errs...)
}

// ensureVPN points v's table at its container and makes sure the container
// forwards and masquerades what arrives from the host into its tunnel. The
// container's rules are gone after every restart; the minute timer puts them
// back. With the tunnel down the route goes: the kill switch holds the
// devices back, or the WAN takes them.
func (s *Service) ensureVPN(ctx context.Context, v storedVPN) error {
	t := s.inspectVPN(ctx, v)
	g := t.info
	if g.Tunnel == "" || !g.Host && g.Bridge == "" {
		s.clearRoute(ctx, v.table())
		return nil
	}
	if !g.Host {
		for _, r := range netcfg.TunnelRules(t.gw, g.Tunnel) {
			if _, err := s.d.Run(ctx, tunnelRule(t.ipt, r, "-C")); err == nil {
				continue
			}
			op := "-A"
			if r.First {
				op = "-I"
			}
			if out, err := s.d.Run(ctx, tunnelRule(t.ipt, r, op)); err != nil {
				return fmt.Errorf("%s firewall: %s", v.Container, firstLine(out, err))
			}
		}
	}
	to := []string{"via", g.Address, "dev", g.Bridge}
	if g.Host {
		to = []string{"dev", g.Tunnel}
	}
	argv := append(append([]string{"ip", "route", "replace", "default"}, to...), "table", strconv.Itoa(v.table()))
	if out, err := s.d.Run(ctx, argv); err != nil {
		return fmt.Errorf("route to %s: %s", v.Container, firstLine(out, err))
	}
	return nil
}

// dropVPN takes Cortex's rules out of the container and its route away, when
// the VPN is turned off or changes. Best effort: the container may be gone.
func (s *Service) dropVPN(ctx context.Context, v storedVPN) {
	s.clearRoute(ctx, v.table())
	t := s.inspectVPN(ctx, v)
	if t.ipt == nil {
		return
	}
	for _, r := range netcfg.TunnelRules(t.gw, t.info.Tunnel) {
		_, _ = s.d.Run(ctx, tunnelRule(t.ipt, r, "-D"))
	}
}

// clearRoute removes the default route Cortex put in a VPN's table and leaves
// the kill switch's unreachable one, which is the LAN file's.
func (s *Service) clearRoute(ctx context.Context, table int) {
	n := strconv.Itoa(table)
	out, err := s.d.Run(ctx, []string{"ip", "-j", "route", "show", "table", n})
	var rs []struct{ Dst, Gateway, Dev, Type string }
	if err != nil || json.Unmarshal([]byte(strings.TrimSpace(out)), &rs) != nil {
		return
	}
	for _, r := range rs {
		if r.Dst != "default" || r.Dev == "" || r.Type == "unreachable" {
			continue
		}
		argv := []string{"ip", "route", "del", "default"}
		if r.Gateway != "" {
			argv = append(argv, "via", r.Gateway)
		}
		_, _ = s.d.Run(ctx, append(argv, "dev", r.Dev, "table", n))
	}
}

// dropStaleRules removes Cortex-priority policy rules and VPN routes the new
// config no longer has (networkd adds rules but does not always remove the
// ones of a file that went away, and two rules may share a priority).
func (s *Service) dropStaleRules(ctx context.Context, from, to stored) {
	want := map[string]bool{}
	if to.Lan != nil {
		if l, err := toNetcfg(*to.Lan); err == nil {
			for _, r := range to.routing().Rules(l) {
				src, table := "all", strconv.Itoa(r.Table)
				if r.From.IsValid() {
					src = r.From.String()
				}
				if r.Table == netcfg.MainTable {
					table = "main"
				}
				want[fmt.Sprintf("%d %s %s %s", r.Priority, src, r.Iif, table)] = true
			}
		}
	}
	if out, err := s.d.Run(ctx, []string{"ip", "-j", "rule", "show"}); err == nil {
		var rules []struct {
			Priority int
			Src      string
			SrcLen   *int
			Iif      string
			Table    string
		}
		if i := strings.Index(out, "["); i >= 0 && json.Unmarshal([]byte(out[i:]), &rules) == nil {
			for _, r := range rules {
				if r.Priority < netcfg.RulePriority || r.Priority >= netcfg.RulePriority+100 {
					continue
				}
				src := r.Src
				if src != "all" && !strings.Contains(src, "/") {
					n := 32
					if r.SrcLen != nil {
						n = *r.SrcLen
					}
					src += "/" + strconv.Itoa(n)
				}
				if want[fmt.Sprintf("%d %s %s %s", r.Priority, src, r.Iif, r.Table)] {
					continue
				}
				argv := []string{"ip", "rule", "del", "priority", strconv.Itoa(r.Priority), "from", src}
				if r.Iif != "" {
					argv = append(argv, "iif", r.Iif)
				}
				_, _ = s.d.Run(ctx, append(argv, "table", r.Table))
			}
		}
	}
	on := map[int]bool{}
	for _, v := range to.activeVPNs() {
		on[v.table()] = true
	}
	for _, v := range from.activeVPNs() {
		if !on[v.table()] {
			_, _ = s.d.Run(ctx, []string{"ip", "route", "flush", "table", strconv.Itoa(v.table())})
		}
	}
}

// ---- starting and stopping the containers ------------------------------------

// sameVPN says whether v is on in c through the same container and network.
func (c stored) sameVPN(v storedVPN) bool {
	o := c.vpn(v.ID)
	return o != nil && o.Enabled && o.Container == v.Container && o.Network == v.Network
}

// starting are the container VPNs that are on in to and were not in from.
func starting(from, to stored) []*storedVPN {
	var out []*storedVPN
	for i := range to.Vpns {
		v := &to.Vpns[i]
		o := from.vpn(v.ID)
		if v.Backend == vpnContainer && v.Enabled && (o == nil || !o.Enabled || o.Container != v.Container) {
			out = append(out, v)
		}
	}
	return out
}

// noteRunning records which containers a change finds already running.
func (s *Service) noteRunning(ctx context.Context, from, to stored) {
	for _, v := range starting(from, to) {
		c, err := s.inspect(ctx, v.Container)
		v.wasUp = err == nil && c.State.Running
	}
}

// switchContainers stops the containers of the VPNs turned off and starts
// those of the VPNs turned on, the containers on their network with them.
// Undoing a change (undo) stops only what that change started.
func (s *Service) switchContainers(ctx context.Context, from, to stored, undo bool) error {
	for _, v := range starting(to, from) {
		t := to.vpn(v.ID)
		if t == nil && !undo || undo && v.wasUp {
			continue // removed from the list: its container is left as it is
		}
		c, err := s.inspect(ctx, v.Container)
		if err != nil || !c.State.Running {
			continue
		}
		names := s.followers(ctx)[c.ID]
		if out, err := s.d.Run(ctx, append(append([]string{"docker", "stop"}, names...), v.Container)); err != nil {
			return fmt.Errorf("stop %s: %s", v.Container, firstLine(out, err))
		}
		if t != nil && !undo {
			t.Followers = names
		}
	}
	for _, t := range starting(from, to) {
		names := t.Followers
		if f := from.vpn(t.ID); f != nil && f.Container == t.Container {
			names = append(slices.Clone(names), f.Followers...)
		}
		t.Followers = nil
		if err := s.startContainer(ctx, to, *t); err != nil {
			return err
		}
		slices.Sort(names)
		for _, n := range slices.Compact(names) {
			if out, err := s.d.Run(ctx, []string{"docker", "start", n}); err != nil {
				log.Printf("gateway: start %s with %s: %s", n, t.Container, firstLine(out, err))
			}
		}
	}
	return nil
}

func (s *Service) startContainer(ctx context.Context, c stored, v storedVPN) error {
	i, err := s.inspect(ctx, v.Container)
	if err != nil {
		return invalid("%v", err)
	}
	if !i.State.Running {
		if out, err := s.d.Run(ctx, []string{"docker", "start", v.Container}); err != nil {
			return invalid("%s did not start: %s", v.Container, firstLine(out, err))
		}
		s.d.Sleep(time.Second)
		if i, err = s.inspect(ctx, v.Container); err != nil || !i.State.Running {
			return invalid("%s started and stopped again; see its logs on the Containers page", v.Container)
		}
	}
	if v.Host || c.Lan == nil {
		return nil
	}
	a, err := netip.ParseAddr(i.NetworkSettings.Networks[v.Network].IPAddress)
	if err != nil {
		return invalid("%s has no address on the network %s", v.Container, v.Network)
	}
	if p, err := netip.ParsePrefix(c.Lan.Address); err == nil && p.Masked().Contains(a) {
		return invalid("%s (%s) is inside the LAN %s", v.Container, a, p.Masked())
	}
	return nil
}

// Settling: a container takes a while to bring its tunnel up, and may clear
// its firewall while it starts. After a change the timer runs this often
// until every VPN carries traffic, at most settleTries times.
const (
	settleEvery = 3 * time.Second
	settleTries = 40
)

func (s *Service) settled(ctx context.Context) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.cfg.activeVPNs() {
		if v.Backend == vpnContainer && !s.inspectVPN(ctx, v).info.ForwardReady {
			return false
		}
	}
	return true
}

// ---- changes -------------------------------------------------------------------

func label(s, fallback string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		s = fallback
	}
	if len(s) > 64 || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return "", invalid("the name %q is too long or has control characters", s)
	}
	return s, nil
}

// SetVpn adds, changes, turns on or off, or removes one VPN.
func (s *Service) SetVpn(ctx context.Context, r types.VpnRequest, mgmt string) (types.GatewayData, error) {
	if s.d.HostOnly {
		return types.GatewayData{}, ErrRouterOnly
	}
	return s.change(ctx, mgmt, func(c *stored, h hostView) (string, error) {
		cur := c.vpn(r.ID)
		if r.ID != "" && cur == nil {
			return "", fmt.Errorf("%w: no VPN %q", ErrNotFound, r.ID)
		}
		if r.Remove {
			if cur == nil {
				return "", invalid("say which VPN to remove")
			}
			return c.removeVPN(*cur), nil
		}
		v := storedVPN{Backend: r.Backend}
		if cur != nil {
			v = *cur
			if r.Backend != v.Backend {
				return "", invalid("a VPN keeps its type; add another one instead")
			}
		}
		v.Enabled, v.KillSwitch = r.Enabled, r.KillSwitch
		var err error
		switch r.Backend {
		case vpnContainer:
			err = s.useContainer(ctx, c, &v, strings.TrimSpace(r.Container), strings.TrimSpace(r.Network))
			if err == nil {
				v.Name, err = label(r.Name, v.Container)
			}
		case vpnWireGuard:
			var wg netcfg.VPN
			wg, err = useWireGuard(c, h, &v, r.WireGuard)
			if err == nil {
				v.Name, err = label(r.Name, strings.Split(wg.Endpoint, ":")[0])
			}
		default:
			err = invalid("unknown VPN type %q", r.Backend)
		}
		if err != nil {
			return "", err
		}
		for _, o := range c.Vpns {
			if o.ID != v.ID && strings.EqualFold(o.Name, v.Name) {
				return "", invalid("there is already a VPN named %s", o.Name)
			}
		}
		if cur != nil {
			*cur = v
		} else if err := c.addVPN(&v); err != nil {
			return "", err
		}
		state := "off"
		if v.Enabled {
			state = "on"
		}
		out := fmt.Sprintf("VPN %s %s", v.Name, state)
		if off := c.makeRoom(v); len(off) > 0 {
			out += "; " + strings.Join(off, ", ") + " off"
		}
		return out, nil
	})
}

// addVPN gives v the first free place.
func (c *stored) addVPN(v *storedVPN) error {
	for n := 0; n < netcfg.MaxVPNs; n++ {
		if c.vpn(vpnID(n)) == nil {
			v.ID = vpnID(n)
			c.Vpns = append(c.Vpns, *v)
			return nil
		}
	}
	return invalid("at most %d VPNs", netcfg.MaxVPNs)
}

// removeVPN forgets a VPN; what went through it follows the LAN, or the WAN.
func (c *stored) removeVPN(v storedVPN) string {
	c.Vpns = slices.DeleteFunc(c.Vpns, func(o storedVPN) bool { return o.ID == v.ID })
	c.Policies = slices.DeleteFunc(c.Policies, func(p types.VpnPolicy) bool { return p.Vpn == v.ID })
	if c.LanVpn == v.ID {
		c.LanVpn = ""
	}
	return fmt.Sprintf("VPN %s removed", v.Name)
}

// makeRoom turns off the VPNs that cannot be on beside v and names them.
func (c *stored) makeRoom(v storedVPN) []string {
	var off []string
	for i := range c.Vpns {
		o := &c.Vpns[i]
		if v.Enabled && o.ID != v.ID && o.Enabled && (v.exclusive() || o.exclusive()) {
			o.Enabled = false
			off = append(off, o.Name)
		}
	}
	return off
}

// useContainer checks the container a VPN is to use and fills v from it. It
// may be stopped: turning the VPN on starts it.
func (s *Service) useContainer(ctx context.Context, c *stored, v *storedVPN, name, network string) error {
	i, err := s.inspect(ctx, name)
	if err != nil {
		if !v.Enabled && v.Container == name && name != "" {
			return nil // turning off a VPN whose container is gone
		}
		return invalid("%v", err)
	}
	for _, o := range c.Vpns {
		if o.ID != v.ID && o.Container == name {
			return invalid("%s is already the VPN %s", name, o.Name)
		}
	}
	if c.Lan != nil && c.Lan.DNSContainer == name {
		return invalid("%s answers the LAN's DNS; turning the VPN off would stop it", name)
	}
	v.Container, v.Host, v.Network = name, false, network
	switch mode := i.HostConfig.NetworkMode; {
	case mode == "host":
		v.Host, v.Network = true, ""
		return nil
	case mode == "none":
		return invalid("%s has no network", name)
	case strings.HasPrefix(mode, "container:"):
		return invalid("%s uses another container's network; pick that container", name)
	}
	var nets []string
	for n := range i.NetworkSettings.Networks {
		nets = append(nets, n)
	}
	sort.Strings(nets)
	if network == "" {
		// Prefer the container's own VPN network over shared ones (proxy).
		for _, n := range nets {
			if v.Network == "" || strings.Contains(strings.ToLower(n), "vpn") && !strings.Contains(strings.ToLower(v.Network), "vpn") {
				v.Network = n
			}
		}
	}
	if !slices.Contains(nets, v.Network) {
		return invalid("%s is not on the network %q", name, v.Network)
	}
	if s.bridge(ctx, v.Network) == "" {
		return invalid("the server cannot route into the network %s; use a bridge network", v.Network)
	}
	return nil
}

// useWireGuard checks a pasted config ("" keeps the stored one).
func useWireGuard(c *stored, h hostView, v *storedVPN, text string) (netcfg.VPN, error) {
	if text = strings.TrimSpace(text); text == "" {
		text = v.WireGuard
	}
	if text == "" {
		return netcfg.VPN{}, invalid("paste a WireGuard config to set up the VPN")
	}
	if len(text) > 8192 {
		return netcfg.VPN{}, invalid("the WireGuard config is too long")
	}
	wg, err := netcfg.ParseWireGuard(text)
	if err != nil {
		return wg, invalid("WireGuard config: %v", err)
	}
	for _, l := range h.links {
		if l.Name == netcfg.VPNIface {
			continue
		}
		for _, a := range l.Addrs {
			if netcfg.Overlaps(a, wg.Address) {
				return wg, invalid("tunnel address %s overlaps %s on %s", wg.Address, a, l.Name)
			}
		}
	}
	if c.Lan != nil {
		if p, err := netip.ParsePrefix(c.Lan.Address); err == nil && netcfg.Overlaps(p, wg.Address) {
			return wg, invalid("tunnel address %s overlaps the LAN %s", wg.Address, p.Masked())
		}
	}
	v.WireGuard = text
	return wg, nil
}

// overlapsVPN refuses a LAN subnet that holds a WireGuard tunnel's address.
func overlapsVPN(vpns []storedVPN, lan netip.Prefix) error {
	for _, v := range vpns {
		if wg, err := netcfg.ParseWireGuard(v.WireGuard); err == nil && netcfg.Overlaps(wg.Address, lan) {
			return invalid("%s overlaps the VPN tunnel %s", lan.Masked(), wg.Address)
		}
	}
	return nil
}

// SetPolicies sets where the LAN's internet traffic goes: the VPN of the whole
// LAN, and the devices with a route of their own.
func (s *Service) SetPolicies(ctx context.Context, r types.PoliciesRequest, mgmt string) (types.GatewayData, error) {
	if s.d.HostOnly {
		return types.GatewayData{}, ErrRouterOnly
	}
	return s.change(ctx, mgmt, func(c *stored, _ hostView) (string, error) {
		if c.Lan == nil {
			return "", invalid("set up the LAN gateway first; only its clients can be routed")
		}
		if len(r.Policies) > 64 {
			return "", invalid("at most 64 devices with a route of their own")
		}
		summary := "the LAN goes out by the WAN"
		if r.LanVpn != "" {
			v := c.vpn(r.LanVpn)
			if v == nil {
				return "", invalid("no VPN %q for the LAN", r.LanVpn)
			}
			summary = "the LAN goes through " + v.Name
		}
		pfx, _ := netip.ParsePrefix(c.Lan.Address)
		seen := map[string]bool{}
		out := make(storedPolicies, 0, len(r.Policies))
		for _, p := range r.Policies {
			name, err := label(p.Name, "")
			if err != nil {
				return "", err
			}
			a, err := netip.ParseAddr(strings.TrimSpace(p.Address))
			if err != nil || !a.Is4() {
				return "", invalid("%q is not an IPv4 address", p.Address)
			}
			if !pfx.Masked().Contains(a) || a == pfx.Addr() || a == pfx.Masked().Addr() {
				return "", invalid("%s is not a client address on the LAN %s", a, pfx.Masked())
			}
			if seen[a.String()] {
				return "", invalid("%s is listed twice", a)
			}
			if p.Vpn != types.ViaWan && c.vpn(p.Vpn) == nil {
				return "", invalid("no VPN %q for %s", p.Vpn, a)
			}
			seen[a.String()] = true
			out = append(out, types.VpnPolicy{Name: name, Address: a.String(), Vpn: p.Vpn})
		}
		c.LanVpn, c.Policies = r.LanVpn, out
		if len(out) > 0 {
			summary += fmt.Sprintf("; %d device(s) have a route of their own", len(out))
		}
		return summary, nil
	})
}
