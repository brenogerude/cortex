// internal/gateway - the Network page: shows the interfaces and their roles,
// turns a second Ethernet port into a LAN behind Cortex (router address, DHCP
// and DNS through dnsmasq or networkd, NAT out of the WAN), and sends chosen
// LAN clients through a VPN with policy routing: either a WireGuard tunnel
// Cortex runs itself or an existing Gluetun container. lib/netcfg renders the
// files; this package decides what is allowed and applies it.
//
// It also edits any other physical port (the WAN included) as a DHCP client
// or with a static address, renews or releases DHCP leases, and announces
// the server as <name>.local through avahi-daemon (iface.go).
//
// Safety rules, all enforced here (the page only mirrors them):
//   - Cortex only writes files of its own: 70-cortex-* for the LAN and VPN,
//     05-cortex-if-<port> for a port's own settings (it sorts before
//     netplan's file, which stays untouched; deleting ours hands the port
//     back). On a Debian host whose port ifupdown runs, taking the port also
//     comments its lines in /etc/network/interfaces (marked, restored when
//     the port goes back) and, for the uplink, makes Cortex the writer of
//     /etc/resolv.conf with the DNS servers the setting lists. It refuses to make the LAN out of the interface that holds the
//     default route, the interface the browser came in on, or one that
//     another networkd file (netplan) already configures. The WAN keeps a
//     gateway and DNS, and only the WAN may take a default route.
//   - The LAN subnet must be private and must not overlap any address already
//     on the box (WAN, Docker bridges, the tunnel).
//   - Policy rules match the client's source address only, so the server's own
//     traffic and every client without a rule keep the WAN.
//   - Every change is applied, then reverted on its own unless it is confirmed
//     within the confirm window. One change at a time.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"cortex/api/internal/modules"
	"cortex/api/internal/types"
	"cortex/api/lib/buslink"
	"cortex/api/lib/netcfg"
	"cortex/api/lib/privfs"
)

var (
	ErrInvalid  = errors.New("invalid request")
	ErrNotFound = errors.New("not found")
	ErrPending  = errors.New("a network change is waiting for confirmation")
	ErrBusy     = errors.New("another network change is running")
)

// InvalidError carries a message that is safe to show.
type InvalidError struct{ Msg string }

func (e InvalidError) Error() string { return e.Msg }
func (e InvalidError) Unwrap() error { return ErrInvalid }

func invalid(f string, a ...any) error { return InvalidError{Msg: fmt.Sprintf(f, a...)} }

// Deps is everything the service touches on the host.
type Deps struct {
	Run func(ctx context.Context, argv []string) (string, error)
	// LookupDNS asks one server for a name (dns.go).
	LookupDNS func(ctx context.Context, server, name string) ([]netip.Addr, error)
	ReadFile  func(path string) ([]byte, error)
	WriteFile func(path string, data []byte, perm os.FileMode) error // atomic replace
	Remove    func(path string) error
	ReadDir   func(dir string) ([]os.DirEntry, error)
	Chgrp     func(path, group string) error
	NetDir    string // networkd config dir
	SysNet    string // /sys/class/net
	// Devfreq is /sys/class/devfreq (the memory controller's governor).
	Devfreq string
	// WriteSys writes a sysfs attribute in place (no temp file + rename).
	WriteSys  func(path, value string) error
	SysUSB    string // /sys/bus/usb/devices
	StateFile string // stored config (holds the VPN private key; 0600)
	// Cortex's dnsmasq: its config, its systemd unit and its lease file.
	DnsmasqConf string
	DnsmasqUnit string
	LeaseFile   string
	HasDnsmasq  func() bool
	// avahi-daemon announces <name>.local.
	AvahiConf string
	HasAvahi  func() bool
	Hostname  func() (string, error)
	// SysctlConf keeps forwarding on across reboots; ForwardProc is the live
	// switch.
	SysctlConf  string
	ForwardProc string
	// HostsFile gets the hostname line auto-heal adds ("" skips that step).
	HostsFile string
	// Ifupdown is /etc/network/interfaces (its interfaces.d is read too) and
	// ResolvConf is /etc/resolv.conf; "" skips the ifupdown handover and
	// leaves resolv.conf alone. A resolv.conf that is a symlink (systemd-
	// resolved) is never written.
	Ifupdown   string
	ResolvConf string
	// Uptime is CLOCK_BOOTTIME, the clock networkd's lease timers use.
	Uptime    func() (time.Duration, bool)
	Sleep     func(time.Duration)
	Confirm   time.Duration
	AfterFunc func(d time.Duration, f func()) func() bool
	Now       func() time.Time
	// OnSave runs after the stored config changed (its version grew).
	OnSave func()
	// HostOnly: this node manages only its own host network (every node's
	// baseline): its ports, their DHCP leases, the .local name and the USB
	// NIC. The router (LAN, DHCP/DNS server, NAT, VPN, policies, auto-heal)
	// belongs to the network capability; what it configured stays as it is.
	HostOnly bool
	// Yield, on a host-only gateway, reports that a network daemon on this
	// same host is running the full router (which manages the host network
	// too): the host loop then stands back so two processes never announce
	// the name or reset the USB NIC at once.
	Yield func() bool
}

// ErrRouterOnly is a router change asked of a host-only node.
var ErrRouterOnly = InvalidError{Msg: "this node manages only its own host network; routing runs on a node with the network capability"}

// stored is the desired config, persisted so the page can show it and the
// rendered files can be rebuilt.
type stored struct {
	Lan      *types.LanConfig       `json:"lan,omitempty"`
	Vpn      *storedVPN             `json:"vpn,omitempty"`
	Policies []types.VpnPolicy      `json:"policies,omitempty"`
	Ifaces   map[string]storedIface `json:"ifaces,omitempty"`
	Mdns     *types.MdnsRequest     `json:"mdns,omitempty"`
	// NoAutoHeal switches the auto-heal loop off (heal.go); on by default.
	NoAutoHeal bool `json:"noAutoHeal,omitempty"`
	// Firewall holds the aliases, rules and static routes (firewall.go).
	Firewall *types.FirewallConfig `json:"firewall,omitempty"`
}

// storedIface is a port's own setting. Uplink records that the port held the
// default route when it was saved: only then may it take a default route.
type storedIface struct {
	types.IfaceConfig
	Uplink bool `json:"uplink"`
}

type storedVPN struct {
	Backend    string `json:"backend,omitempty"` // "" or wireguard, gluetun
	Container  string `json:"container,omitempty"`
	Network    string `json:"network,omitempty"`
	Enabled    bool   `json:"enabled"`
	KillSwitch bool   `json:"killSwitch"`
	WireGuard  string `json:"wireGuard"` // the pasted config, re-parsed on load
}

type pending struct {
	summary  string
	deadline time.Time
	files    map[string]*string // previous content; nil = was absent
	prev     stored
	stop     func() bool
}

// Service implements the Network page.
type Service struct {
	d       Deps
	mu      sync.Mutex
	busy    sync.Mutex
	cfg     stored
	pending *pending
	// Last automatic restart of Cortex's dnsmasq and of avahi (backoff).
	dnsmasqTry time.Time
	mdnsTry    time.Time
	dnsWhy     string            // why the LAN's DNS container is no use, "" when it is fine
	heal       []types.HealEvent // recent auto-heal repairs, newest first
	// The last reading of the traffic counters (acct.go), when it was taken
	// and the rates it gave.
	acctPrev  map[string]acctReading
	acctAt    time.Time
	acctRates map[string]acctRate

	stampMu sync.Mutex
	stamp   modules.Stamp // version header of StateFile
}

// fileState is StateFile on disk: the version header next to the config.
type fileState struct {
	modules.Stamp
	stored
}

// Stamp is the stored config's version (the network module).
func (s *Service) Stamp() modules.Stamp {
	s.stampMu.Lock()
	defer s.stampMu.Unlock()
	return s.stamp
}

// New fills unset deps with the real host primitives and loads the stored
// config.
func New(d Deps) *Service {
	if d.LookupDNS == nil {
		d.LookupDNS = lookupDNS
	}
	if d.ReadFile == nil {
		d.ReadFile = os.ReadFile
	}
	if d.WriteFile == nil {
		d.WriteFile = writeAtomic
	}
	if d.Remove == nil {
		d.Remove = privfs.Remove
	}
	if d.ReadDir == nil {
		d.ReadDir = os.ReadDir
	}
	if d.Chgrp == nil {
		d.Chgrp = func(string, string) error { return nil }
	}
	if d.NetDir == "" {
		d.NetDir = netcfg.Dir
	}
	if d.DnsmasqConf == "" {
		d.DnsmasqConf = "/etc/cortex-dnsmasq.conf"
	}
	if d.DnsmasqUnit == "" {
		d.DnsmasqUnit = "/etc/systemd/system/" + netcfg.DnsmasqUnitName
	}
	if d.LeaseFile == "" {
		d.LeaseFile = "/var/lib/misc/cortex-dnsmasq.leases"
	}
	if d.HasDnsmasq == nil {
		d.HasDnsmasq = func() bool { _, err := os.Stat("/usr/sbin/dnsmasq"); return err == nil }
	}
	if d.SysctlConf == "" {
		d.SysctlConf = "/etc/sysctl.d/90-cortex-forward.conf"
	}
	if d.HostsFile == "" {
		d.HostsFile = "/etc/hosts"
	}
	if d.ForwardProc == "" {
		d.ForwardProc = "/proc/sys/net/ipv4/ip_forward"
	}
	if d.AvahiConf == "" {
		d.AvahiConf = "/etc/avahi/avahi-daemon.conf"
	}
	if d.HasAvahi == nil {
		d.HasAvahi = func() bool { _, err := os.Stat("/usr/sbin/avahi-daemon"); return err == nil }
	}
	if d.Hostname == nil {
		d.Hostname = os.Hostname
	}
	if d.Uptime == nil {
		d.Uptime = procUptime
	}
	if d.Sleep == nil {
		d.Sleep = time.Sleep
	}
	if d.SysNet == "" {
		d.SysNet = "/sys/class/net"
	}
	if d.Devfreq == "" {
		d.Devfreq = "/sys/class/devfreq"
	}
	if d.WriteSys == nil {
		d.WriteSys = func(p, v string) error { return privfs.WriteFile(p, []byte(v), 0o644) }
	}
	if d.SysUSB == "" {
		d.SysUSB = "/sys/bus/usb/devices"
	}
	if d.Confirm == 0 {
		d.Confirm = 90 * time.Second
	}
	if d.AfterFunc == nil {
		d.AfterFunc = func(dur time.Duration, f func()) func() bool { return time.AfterFunc(dur, f).Stop }
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	s := &Service{d: d}
	if b, err := d.ReadFile(d.StateFile); err == nil {
		var f fileState
		if err := json.Unmarshal(b, &f); err != nil {
			log.Printf("gateway: ignoring unreadable %s: %v", d.StateFile, err)
		} else {
			s.cfg, s.stamp = f.stored, f.Stamp
		}
	}
	return s
}

func (s *Service) path(base string) string { return filepath.Join(s.d.NetDir, filepath.Base(base)) }

// managed lists every file Cortex may own for the given configs, as absolute
// paths in apply order: the fixed ones, then one per configured port.
func (s *Service) managed(cfgs ...stored) []string {
	var out []string
	for _, f := range netcfg.ManagedFiles() {
		out = append(out, s.path(f))
	}
	out = append(out, s.d.DnsmasqConf, s.d.DnsmasqUnit, s.d.SysctlConf)
	seen := map[string]bool{}
	var names []string
	for _, c := range cfgs {
		for n := range c.Ifaces {
			if !seen[n] {
				seen[n] = true
				names = append(names, n)
			}
		}
	}
	sort.Strings(names)
	for _, n := range names {
		out = append(out, s.path(netcfg.IfaceFile(n)))
	}
	for _, c := range cfgs {
		if s.resolvDNS(c) != nil {
			return append(out, s.d.ResolvConf)
		}
	}
	return out
}

// ownsResolv reports whether nothing but Cortex would write resolv.conf for
// an uplink it configures: the file exists and is not systemd-resolved's
// symlink (ifupdown's DHCP client wrote it).
func (s *Service) ownsResolv() bool {
	if s.d.ResolvConf == "" {
		return false
	}
	fi, err := os.Lstat(s.d.ResolvConf)
	return err == nil && fi.Mode().IsRegular()
}

// resolvDNS is the DNS list Cortex writes to resolv.conf for c: the uplink
// port's servers, or nil when Cortex does not write the file.
func (s *Service) resolvDNS(c stored) []string {
	if !s.ownsResolv() {
		return nil
	}
	for _, p := range c.Ifaces {
		if p.Uplink && len(p.DNS) > 0 {
			return p.DNS
		}
	}
	return nil
}

// ifupdownFiles are the files ifupdown reads its stanzas from.
func (s *Service) ifupdownFiles() []string {
	if s.d.Ifupdown == "" {
		return nil
	}
	out := []string{s.d.Ifupdown}
	dir := filepath.Join(filepath.Dir(s.d.Ifupdown), "interfaces.d")
	if es, err := s.d.ReadDir(dir); err == nil {
		for _, e := range es {
			if !e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				out = append(out, filepath.Join(dir, e.Name()))
			}
		}
	}
	return out
}

// ifupdownEdit rewrites every ifupdown file edit changes and reports
// whether any did. Nothing is written until all files were read.
func (s *Service) ifupdownEdit(edit func(string) (string, bool)) (bool, error) {
	type change struct{ path, text string }
	var cs []change
	for _, p := range s.ifupdownFiles() {
		b, err := s.d.ReadFile(p)
		if err != nil {
			continue
		}
		if t, ok := edit(string(b)); ok {
			cs = append(cs, change{p, t})
		}
	}
	for _, c := range cs {
		if err := s.d.WriteFile(c.path, []byte(c.text), 0o644); err != nil {
			return false, fmt.Errorf("write %s: %w", c.path, err)
		}
	}
	return len(cs) > 0, nil
}

// releaseIfupdown takes port from ifupdown before networkd gets its file:
// ifdown stops ifupdown's DHCP client (it needs the stanza to do so, hence
// first), then the stanza is commented out so no boot or hotplug brings it
// back. A port ifupdown does not manage is left alone.
func (s *Service) releaseIfupdown(ctx context.Context, port string) error {
	managedHere := false
	for _, p := range s.ifupdownFiles() {
		if b, err := s.d.ReadFile(p); err == nil {
			if _, ok := netcfg.IfupdownRelease(string(b), port); ok {
				managedHere = true
			}
		}
	}
	if !managedHere {
		return nil
	}
	if out, err := s.d.Run(ctx, []string{"ifdown", port}); err != nil {
		// Already down, or brought up some other way: the stanza still goes.
		log.Printf("gateway: ifdown %s: %s", port, firstLine(out, err))
	}
	if _, err := s.ifupdownEdit(func(t string) (string, bool) { return netcfg.IfupdownRelease(t, port) }); err != nil {
		return err
	}
	log.Printf("gateway: %s moved from ifupdown to systemd-networkd", port)
	return nil
}

// returnIfupdown gives port back to ifupdown once networkd has let go of it:
// the stanza comes back, the address networkd left is flushed and ifup
// starts ifupdown's DHCP client again.
func (s *Service) returnIfupdown(ctx context.Context, port string) error {
	changed, err := s.ifupdownEdit(func(t string) (string, bool) { return netcfg.IfupdownReturn(t, port) })
	if err != nil || !changed {
		return err
	}
	_, _ = s.d.Run(ctx, []string{"ip", "-4", "addr", "flush", "dev", port})
	if out, err := s.d.Run(ctx, []string{"ifup", port}); err != nil {
		return fmt.Errorf("ifup %s: %s", port, firstLine(out, err))
	}
	log.Printf("gateway: %s handed back to ifupdown", port)
	return nil
}

func (c stored) backend() string {
	if c.Vpn == nil {
		return ""
	}
	if c.Vpn.Backend == "" {
		return "wireguard"
	}
	return c.Vpn.Backend
}

// gluetunOn is true when LAN clients may be routed to a Gluetun container.
func (c stored) gluetunOn() bool {
	return c.sharing() && c.backend() == "gluetun" && c.Vpn.Enabled
}

func dhcpEngine(l *types.LanConfig) string {
	if l == nil {
		return ""
	}
	if l.DhcpServer == "" {
		return "networkd"
	}
	return l.DhcpServer
}

// ---- read ----------------------------------------------------------------

type hostView struct {
	links   []netcfg.Link
	def     netcfg.DefaultRoute
	files   map[string]string // iface -> networkd file
	status  map[string]netcfg.LinkStatus
	usb     []types.UsbNicIssue
	fwOK    bool
	vpnStat netcfg.LinkStats
	// resolv: Cortex writes /etc/resolv.conf for an uplink it configures.
	resolv bool
}

func (s *Service) observe(ctx context.Context) (hostView, error) {
	var v hostView
	out, err := s.d.Run(ctx, []string{"ip", "-j", "-d", "addr", "show"})
	if err != nil {
		return v, fmt.Errorf("ip addr: %w", err)
	}
	if v.links, err = netcfg.ParseAddrs(out); err != nil {
		return v, err
	}
	if out, err := s.d.Run(ctx, []string{"ip", "-j", "route", "show", "default"}); err == nil {
		v.def = netcfg.ParseDefaultRoute(out)
	}
	v.files, v.status = map[string]string{}, map[string]netcfg.LinkStatus{}
	for _, l := range v.links {
		if physical(l) {
			if out, err := s.d.Run(ctx, []string{"networkctl", "status", l.Name, "--json=short", "--no-pager"}); err == nil {
				st := netcfg.ParseLinkStatus(out)
				v.files[l.Name], v.status[l.Name] = st.NetworkFile, st
			}
		}
	}
	v.usb = s.usbIssues()
	v.fwOK = s.forwardOK(ctx)
	v.resolv = s.ownsResolv()
	if out, err := s.d.Run(ctx, []string{"ip", "-j", "-s", "link", "show", netcfg.VPNIface}); err == nil {
		v.vpnStat = netcfg.ParseLinkStats(out)
	}
	return v, nil
}

// kindOf names an interface the way the page groups them.
func kindOf(l netcfg.Link) string {
	switch {
	case l.Loopback:
		return "loopback"
	case l.Kind == "wireguard":
		return "wireguard"
	case l.Kind == "veth":
		return "container"
	case l.Kind == "bridge" && (l.Name == "docker0" || strings.HasPrefix(l.Name, "br-")):
		return "container"
	case l.Kind == "bridge":
		return "bridge"
	case l.Kind != "":
		return "other"
	case l.Bus == "usb":
		return "usb-ethernet"
	}
	return "ethernet"
}

// Get reads the page. mgmt is the local address the browser connected to.
func (s *Service) Get(ctx context.Context, mgmt string) (types.GatewayData, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dataLocked(ctx, mgmt)
}

func (s *Service) dataLocked(ctx context.Context, mgmt string) (types.GatewayData, error) {
	out := types.GatewayData{Router: !s.d.HostOnly, Links: []types.NetLink{}, Policies: []types.VpnPolicy{}, Clients: []types.GatewayClient{},
		UsbIssues: []types.UsbNicIssue{}, Warnings: []string{}}
	v, err := s.observe(ctx)
	if err != nil {
		return out, err
	}
	out.DefaultGateway, out.WanIface = v.def.Gateway, v.def.Dev
	out.UsbIssues = v.usb
	out.ForwardRules = v.fwOK
	lanName := ""
	if s.cfg.Lan != nil {
		c := *s.cfg.Lan
		c.DhcpServer = dhcpEngine(&c) // a config saved before dnsmasq support used networkd
		if c.Wan == "" {
			c.Wan = v.def.Dev
		}
		out.Lan = &c
		lanName = c.Iface
	}
	for _, l := range v.links {
		k := kindOf(l)
		if k == "container" || k == "loopback" {
			out.HiddenLinks++
			continue
		}
		nl := types.NetLink{Name: l.Name, MAC: l.MAC, Kind: k, State: strings.ToLower(l.OperState), Carrier: l.Carrier,
			Addresses: []string{}, ConfigFile: v.files[l.Name], SpeedMbps: s.speed(l.Name)}
		for _, a := range l.Addrs {
			nl.Addresses = append(nl.Addresses, a.String())
			if a.Addr().String() == mgmt {
				nl.Management = true
			}
		}
		switch {
		case l.Name == v.def.Dev:
			nl.Role = "wan"
		case l.Name == lanName:
			nl.Role = "lan"
		case l.Name == netcfg.VPNIface:
			nl.Role = "vpn"
		}
		nl.LanBlocked = lanBlocked(l, k, nl.Management, v.def.Dev, v.files[l.Name], s.d.NetDir)
		if k == "usb-ethernet" {
			nl.Usb = s.usbAttach(l.Name)
		}
		nl.Bus = s.busOf(l.Name)
		s.telemetry(&nl, l, v, lanName)
		out.Links = append(out.Links, nl)
	}
	out.Dnsmasq = s.d.HasDnsmasq()
	out.Mdns = s.mdnsInfo(ctx)
	out.AutoHeal = s.autoHeal()
	out.Vpn.Containers = s.gluetunCandidates(ctx)
	out.Vpn.Backend = s.cfg.backend()
	if s.cfg.Vpn != nil {
		out.Vpn.Configured, out.Vpn.Enabled, out.Vpn.KillSwitch = true, s.cfg.Vpn.Enabled, s.cfg.Vpn.KillSwitch
		if wg, err := netcfg.ParseWireGuard(s.cfg.Vpn.WireGuard); err == nil {
			out.Vpn.Address, out.Vpn.Endpoint, out.Vpn.PublicKey = wg.Address.String(), wg.Endpoint, wg.PublicKey
		}
	}
	out.Vpn.LinkUp, out.Vpn.RxBytes, out.Vpn.TxBytes = v.vpnStat.Up, v.vpnStat.RxBytes, v.vpnStat.TxBytes
	if out.Vpn.Backend != "gluetun" && len(out.Vpn.Containers) > 0 {
		// Not in use yet: show the first candidate so the setup dialog can
		// offer its networks.
		g := s.gluetunInfo(ctx, out.Vpn.Containers[0], "")
		out.Vpn.Gluetun = &g
	}
	if out.Vpn.Backend == "gluetun" {
		g := s.gluetunInfo(ctx, s.cfg.Vpn.Container, s.cfg.Vpn.Network)
		out.Vpn.Gluetun = &g
		out.Vpn.LinkUp = g.TunnelUp
		out.Vpn.Address, out.Vpn.Endpoint = g.Address, g.Container
		switch {
		case !g.Running:
			out.Warnings = append(out.Warnings, fmt.Sprintf("The Gluetun container %s is not running; VPN clients have no internet (kill switch) or use the WAN.", g.Container))
		case out.Vpn.Enabled && !g.ForwardReady:
			out.Warnings = append(out.Warnings, fmt.Sprintf("%s does not forward LAN traffic into its tunnel yet; Cortex re-adds its rules every minute.", g.Container))
		}
	}
	out.Policies = append(out.Policies, s.cfg.Policies...)
	if out.Lan != nil {
		out.Clients = s.clients(ctx, *out.Lan, out.Vpn.Configured && out.Vpn.Enabled)
		if !s.d.HostOnly {
			s.clientTraffic(ctx, out.Clients)
		}
		if !hasLink(v.links, lanName) {
			out.Warnings = append(out.Warnings, fmt.Sprintf("LAN interface %s is not present; plug the adapter back in.", lanName))
		}
		if !v.fwOK {
			out.Warnings = append(out.Warnings, s.forwardWarning(ctx))
		}
		out.Routing = s.routing(ctx)
		if d := s.dhcpServer(ctx); d != nil {
			out.DhcpServer = d
			switch {
			case d.Conflict != "" && d.State != "active":
				out.Warnings = append(out.Warnings, d.Conflict+" Stop it from the LAN gateway panel.")
			case d.State != "active":
				msg := fmt.Sprintf("Cortex's DHCP server (%s) is %s; LAN clients get no addresses.", d.Unit, d.State)
				if d.Error != "" {
					msg += " Last error: " + d.Error
				}
				out.Warnings = append(out.Warnings, msg)
			}
		}
		router := strings.Split(out.Lan.Address, "/")[0]
		for _, d := range out.Lan.DNS {
			if d == router {
				out.Warnings = append(out.Warnings, fmt.Sprintf("The LAN's DNS server is the router itself (%s), so LAN clients cannot look up names. Change it in the LAN gateway to your WAN's DNS.", router))
			}
		}
	}
	if out.Lan != nil {
		if w := s.dnsWarning(*out.Lan); w != "" {
			out.Warnings = append(out.Warnings, w)
		}
	}
	if out.Vpn.Configured && out.Vpn.Enabled && !out.Vpn.LinkUp && out.Vpn.Backend == "wireguard" {
		out.Warnings = append(out.Warnings, "The VPN is on but its tunnel interface is down.")
	}
	if p := s.pending; p != nil {
		out.Pending = &types.PendingChange{Summary: p.summary, Deadline: p.deadline.UTC().Format(time.RFC3339)}
	}
	return out, nil
}

// lanBlocked says why an interface cannot be the LAN, or "".
func lanBlocked(l netcfg.Link, kind string, mgmt bool, defDev, file, netDir string) string {
	switch {
	case kind != "ethernet" && kind != "usb-ethernet":
		return "only a physical Ethernet port can be the LAN"
	case l.Name == defDev:
		return "it holds the default route (WAN)"
	case mgmt:
		return "this browser is connected through it"
	case strings.HasPrefix(filepath.Base(file), netcfg.IfacePrefix):
		return "it has its own address settings; reset them to the system's first"
	case file != "" && !strings.HasPrefix(filepath.Base(file), netcfg.FilePrefix):
		return fmt.Sprintf("%s already configures it; remove it there first", file)
	}
	return ""
}

func hasLink(ls []netcfg.Link, name string) bool {
	for _, l := range ls {
		if l.Name == name {
			return true
		}
	}
	return false
}

func (s *Service) speed(name string) int {
	b, err := s.d.ReadFile(filepath.Join(s.d.SysNet, name, "speed"))
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// usbAttach reads the USB device behind interface name: the first sysfs
// ancestor of its device that has both idVendor and speed (the same walk
// as the Disks page's usbLink). nil when there is none.
func (s *Service) usbAttach(name string) *types.UsbAttach {
	dev, err := filepath.EvalSymlinks(filepath.Join(s.d.SysNet, name, "device"))
	if err != nil {
		return nil
	}
	attr := func(dir, f string) (string, bool) {
		b, err := s.d.ReadFile(filepath.Join(dir, f))
		return strings.TrimSpace(string(b)), err == nil
	}
	for d := dev; d != "/" && d != "." && d != ""; d = filepath.Dir(d) {
		vendor, ok := attr(d, "idVendor")
		speed, ok2 := attr(d, "speed")
		if !ok || !ok2 {
			continue
		}
		product, _ := attr(d, "idProduct")
		mfr, _ := attr(d, "manufacturer")
		prod, _ := attr(d, "product")
		version, _ := attr(d, "version")
		u := &types.UsbAttach{Product: strings.TrimSpace(mfr + " " + prod), ID: vendor + ":" + product,
			Port: filepath.Base(d), Version: version}
		if mbps, err := strconv.ParseFloat(speed, 64); err == nil && mbps > 0 {
			u.SpeedMbps = int(mbps)
		}
		return u
	}
	return nil
}

// busOf reads how port name reaches the CPU from its sysfs device: a USB
// device on the way makes it USB (the adapter's own link, not the host
// controller's PCIe link); a PCI function with a link of its own is PCIe; a
// PCI function without one is built into the chipset; anything else on the
// platform bus is part of the SoC. nil for virtual links (no device).
func (s *Service) busOf(name string) *types.NetBus {
	link := filepath.Join(s.d.SysNet, name, "device")
	dev, err := filepath.EvalSymlinks(link)
	if err != nil {
		return nil
	}
	attr := func(dir, f string) string {
		b, err := s.d.ReadFile(filepath.Join(dir, f))
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(b))
	}
	b := &types.NetBus{}
	if t, err := os.Readlink(filepath.Join(dev, "driver")); err == nil {
		b.Driver = filepath.Base(t)
	}
	switch {
	case strings.Contains(dev, "/usb"):
		b.Bus = "USB"
		for d := dev; d != "/" && d != "." && d != ""; d = filepath.Dir(d) {
			if attr(d, "idVendor") == "" {
				continue
			}
			mbps, ver := attr(d, "speed"), attr(d, "version")
			b.Standard, b.Slot, b.Slower = buslink.USBStandard(mbps), filepath.Base(d), buslink.USBSlower(ver, mbps)
			if mbps != "" {
				b.Speed = mbps + " Mbps"
			}
			if ver != "" {
				b.Max = "USB " + ver
			}
			break
		}
	case strings.Contains(dev, "/mmc"):
		b.Bus, b.Standard = "SDIO", "SDIO"
	case strings.Contains(dev, "/pci"):
		b.Slot = filepath.Base(dev)
		if cur := attr(dev, "current_link_speed"); cur != "" {
			p := buslink.PCIe{Cur: cur, CurWidth: attr(dev, "current_link_width"), Max: attr(dev, "max_link_speed"), MaxWidth: attr(dev, "max_link_width")}
			b.Bus, b.Standard, b.Speed, b.Max, b.Slower = "PCIe", p.Standard(), p.Speed(), p.MaxStandard(), p.Slower()
		} else {
			b.Bus, b.Standard = "PCI", "Built into the chipset"
		}
	default:
		b.Bus, b.Standard = "SoC", "Built into the SoC"
	}
	return b
}

// clients merges leases, reservations and the LAN's neighbour table.
func (s *Service) clients(ctx context.Context, lan types.LanConfig, vpnOn bool) []types.GatewayClient {
	by := map[string]*types.GatewayClient{}
	get := func(ip string) *types.GatewayClient {
		if c, ok := by[ip]; ok {
			return c
		}
		c := &types.GatewayClient{IP: ip, Via: "wan"}
		by[ip] = c
		return c
	}
	var leases []netcfg.Lease
	if dhcpEngine(&lan) == "dnsmasq" {
		if b, err := s.d.ReadFile(s.d.LeaseFile); err == nil {
			leases = netcfg.ParseDnsmasqLeases(string(b))
		}
	} else if out, err := s.d.Run(ctx, []string{"networkctl", "status", lan.Iface, "--json=short", "--no-pager"}); err == nil {
		leases = netcfg.ParseLinkStatus(out).Leases
	}
	expires := map[string]int64{}
	for _, l := range leases {
		c := get(l.IP)
		c.Lease, c.MAC, c.Hostname = true, l.MAC, l.Hostname
		expires[l.IP] = l.Expires
	}
	for _, r := range lan.Reservations {
		c := get(r.IP)
		c.Reserved = true
		if c.MAC == "" {
			c.MAC = r.MAC
		}
		if c.Hostname == "" {
			c.Hostname = r.Name
		}
	}
	if out, err := s.d.Run(ctx, []string{"ip", "-j", "neigh", "show", "dev", lan.Iface}); err == nil {
		for _, n := range netcfg.ParseNeighbors(out) {
			c := get(n.IP)
			c.Reachable = n.Reachable
			if c.MAC == "" {
				c.MAC = n.MAC
			}
		}
	}
	for _, p := range s.cfg.Policies {
		if c, ok := by[p.Address]; ok && p.Enabled && vpnOn {
			c.Via = "vpn"
		}
		if c, ok := by[p.Address]; ok && c.Hostname == "" {
			c.Hostname = p.Name
		}
	}
	list := make([]types.GatewayClient, 0, len(by))
	for _, c := range by {
		list = append(list, *c)
	}
	list = pendingMoves(list, expires, netcfg.LAN{LeaseMinutes: lan.LeaseMinutes}.Lease(), s.d.Now())
	sort.Slice(list, func(i, j int) bool {
		a, _ := netip.ParseAddr(list[i].IP)
		b, _ := netip.ParseAddr(list[j].IP)
		return a.Less(b)
	})
	return list
}

// ---- USB adapters stuck as a CD-ROM ---------------------------------------

// storageModeIDs are USB NICs that enumerate as their driver CD first.
var storageModeIDs = map[string]string{"0bda:8151": "Realtek RTL8153 (driver CD mode)"}

func (s *Service) usbIssues() []types.UsbNicIssue {
	issues := []types.UsbNicIssue{}
	entries, err := s.d.ReadDir(s.d.SysUSB)
	if err != nil {
		return issues
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ":") {
			continue // interfaces, not devices
		}
		read := func(f string) string {
			b, _ := s.d.ReadFile(filepath.Join(s.d.SysUSB, e.Name(), f))
			return strings.TrimSpace(string(b))
		}
		vid, pid := read("idVendor"), read("idProduct")
		if name, ok := storageModeIDs[vid+":"+pid]; ok {
			issues = append(issues, types.UsbNicIssue{Device: e.Name(), Vendor: vid, Product: pid, Name: name})
		}
	}
	return issues
}

// realtekSwitch is the mass-storage command that flips an RTL8153 out of its
// driver-CD mode (usb_modeswitch's own data for 0bda:8151).
const realtekSwitch = "555342430860d9a9c0000000800006e0000000000000000000000000000000"

// SwitchUsb flips a USB adapter from its CD-ROM mode to a network card. It
// touches only that USB device.
func (s *Service) SwitchUsb(ctx context.Context, device, mgmt string) (types.GatewayData, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found *types.UsbNicIssue
	for _, u := range s.usbIssues() {
		if u.Device == device {
			u := u
			found = &u
		}
	}
	if found == nil {
		v, _ := s.dataLocked(ctx, mgmt)
		return v, fmt.Errorf("%w: no USB adapter in CD-ROM mode at %q", ErrNotFound, device)
	}
	read := func(f string) string {
		b, _ := s.d.ReadFile(filepath.Join(s.d.SysUSB, device, f))
		return strings.TrimSpace(string(b))
	}
	argv := []string{"usb_modeswitch", "-b", read("busnum"), "-g", read("devnum"),
		"-v", "0x" + found.Vendor, "-p", "0x" + found.Product, "-M", realtekSwitch}
	if out, err := s.d.Run(ctx, argv); err != nil {
		v, _ := s.dataLocked(ctx, mgmt)
		return v, fmt.Errorf("usb_modeswitch: %s", firstLine(out, err))
	}
	return s.dataLocked(ctx, mgmt)
}

// ---- forward, NAT and Gluetun rules ------------------------------------------

// natOuts are the interfaces LAN traffic is masqueraded out of: the WAN and,
// with Gluetun on, the bridge to its container.
func (s *Service) natOuts(ctx context.Context, c stored) []string {
	wan := c.Lan.Wan
	if wan == "" {
		if out, err := s.d.Run(ctx, []string{"ip", "-j", "route", "show", "default"}); err == nil {
			wan = netcfg.ParseDefaultRoute(out).Dev
		}
	}
	outs := []string{wan}
	if c.gluetunOn() {
		if g := s.gluetunInfo(ctx, c.Vpn.Container, c.Vpn.Network); g.Bridge != "" {
			outs = append(outs, g.Bridge)
		}
	}
	return outs
}

// forwardOK says whether LAN traffic gets through DOCKER-USER and is
// masqueraded out of the WAN. No DOCKER-USER chain (no Docker) means nothing
// blocks forwarding.
func (s *Service) forwardOK(ctx context.Context) bool {
	r := s.routing(ctx)
	return r == nil || !r.Sharing || (r.IPForward && r.Nat && r.Forward)
}

// EnsureForward puts back the LAN's forward and NAT rules, the route to the
// Gluetun container and the container's own forwarding rules, and removes
// stale ones, and keeps the LAN's per-device traffic counters (acct.go).
// None of these survive a reboot or a container restart, so this also runs
// at start and on a timer.
func (s *Service) EnsureForward(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ensureForwardLocked(ctx)
}

func (s *Service) ensureForwardLocked(ctx context.Context) error {
	if err := s.ensureIPForward(ctx); err != nil {
		return err
	}
	// An isolated LAN gets no rules: Docker's FORWARD policy (DROP) then
	// keeps its traffic off the WAN.
	if err := s.ensureChain(ctx, nil, "DOCKER-USER", func() [][]string {
		if !s.cfg.sharing() {
			return nil
		}
		return netcfg.ForwardRules(s.cfg.Lan.Iface)
	}); err != nil {
		return err
	}
	if err := s.ensureChain(ctx, []string{"-t", "nat"}, "POSTROUTING", func() [][]string {
		if !s.cfg.sharing() {
			return nil
		}
		pfx, err := netip.ParsePrefix(s.cfg.Lan.Address)
		if err != nil {
			return nil
		}
		return netcfg.NatRules(pfx, s.natOuts(ctx, s.cfg)...)
	}); err != nil {
		return err
	}
	if err := s.ensureFirewallLocked(ctx); err != nil {
		return err
	}
	if err := s.ensureRoutesLocked(ctx); err != nil {
		return err
	}
	if s.cfg.gluetunOn() {
		if err := s.ensureGluetun(ctx, s.cfg.Vpn.Container, s.cfg.Vpn.Network); err != nil {
			return err
		}
	}
	return s.ensureAcctLocked(ctx)
}

// ensureChain makes the FwComment-tagged rules of one chain equal want. A
// missing chain (no Docker) is left alone.
func (s *Service) ensureChain(ctx context.Context, table []string, chain string, want func() [][]string) error {
	ipt := func(args ...string) []string { return append(append([]string{"iptables"}, table...), args...) }
	listing, err := s.d.Run(ctx, ipt("-S", chain))
	if err != nil {
		return nil
	}
	w := want()
	for _, del := range netcfg.StaleChainRules(listing, chain, w) {
		if out, err := s.d.Run(ctx, append(ipt("-D", chain), del...)); err != nil {
			return fmt.Errorf("iptables -D %s: %s", chain, firstLine(out, err))
		}
	}
	for i := len(w) - 1; i >= 0; i-- {
		if _, err := s.d.Run(ctx, append(ipt("-C", chain), w[i]...)); err == nil {
			continue
		}
		if out, err := s.d.Run(ctx, append(ipt("-I", chain, "1"), w[i]...)); err != nil {
			return fmt.Errorf("iptables -I %s: %s", chain, firstLine(out, err))
		}
	}
	return nil
}

// ---- Gluetun --------------------------------------------------------------

// gluetunCandidates lists running containers whose image is Gluetun.
func (s *Service) gluetunCandidates(ctx context.Context) []string {
	out, err := s.d.Run(ctx, []string{"docker", "ps", "--format", "{{.Names}}\t{{.Image}}"})
	names := []string{}
	if err != nil {
		return names
	}
	for _, l := range strings.Split(out, "\n") {
		name, image, ok := strings.Cut(strings.TrimSpace(l), "\t")
		if ok && strings.Contains(strings.ToLower(image), "gluetun") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

type dockerContainer struct {
	State struct {
		Running bool
		Health  *struct{ Status string }
	}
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
	Options map[string]string
}

// gluetunInfo inspects the container and the Docker network the host
// routes to it over. Network "" picks the first of its networks by name.
func (s *Service) gluetunInfo(ctx context.Context, name, network string) types.GluetunInfo {
	g := types.GluetunInfo{Container: name, Network: network, Networks: []string{}}
	out, err := s.d.Run(ctx, []string{"docker", "inspect", "--format", "{{json .}}", name})
	var c dockerContainer
	if err != nil || json.Unmarshal([]byte(strings.TrimSpace(out)), &c) != nil {
		return g
	}
	g.Running = c.State.Running
	if c.State.Health != nil {
		g.Health = c.State.Health.Status
	}
	for n := range c.NetworkSettings.Networks {
		g.Networks = append(g.Networks, n)
	}
	sort.Strings(g.Networks)
	if g.Network == "" && len(g.Networks) > 0 {
		// Prefer the container's own VPN network over shared ones (proxy).
		g.Network = g.Networks[0]
		for _, n := range g.Networks {
			if strings.Contains(strings.ToLower(n), "vpn") {
				g.Network = n
				break
			}
		}
	}
	nw, ok := c.NetworkSettings.Networks[g.Network]
	if !ok || nw.IPAddress == "" {
		return g
	}
	g.Address = nw.IPAddress
	if out, err := s.d.Run(ctx, []string{"docker", "network", "inspect", "--format", "{{json .}}", g.Network}); err == nil {
		var n dockerNetwork
		if json.Unmarshal([]byte(strings.TrimSpace(out)), &n) == nil {
			g.Bridge = n.Options["com.docker.network.bridge.name"]
			if g.Bridge == "" && len(n.ID) >= 12 {
				g.Bridge = "br-" + n.ID[:12]
			}
		}
	}
	if gw, err := netip.ParseAddr(nw.Gateway); err == nil {
		g.PostRules = netcfg.GluetunPostRules(gw)
		if g.Running {
			g.ForwardReady = true
			for _, r := range netcfg.GluetunRules(gw) {
				if _, err := s.d.Run(ctx, gluetunIptables(name, r, "-C")); err != nil {
					g.ForwardReady = false
				}
			}
		}
	}
	if g.Running {
		_, err := s.d.Run(ctx, []string{"docker", "exec", name, "ip", "-o", "link", "show", "tun0"})
		g.TunnelUp = err == nil
	}
	return g
}

func gluetunIptables(container string, r netcfg.GluetunRule, op string) []string {
	argv := []string{"docker", "exec", container, "iptables"}
	if r.Table != "filter" {
		argv = append(argv, "-t", r.Table)
	}
	return append(append(argv, op, r.Chain), r.Spec...)
}

// ensureGluetun points table VPNTable at the container and makes sure it
// forwards and masquerades what arrives from the host into tun0. The
// container's rules are gone after every Gluetun restart; the minute timer
// puts them back (the post-rules file shown on the page makes it instant).
func (s *Service) ensureGluetun(ctx context.Context, name, network string) error {
	g := s.gluetunInfo(ctx, name, network)
	if !g.Running || g.Address == "" || g.Bridge == "" {
		return nil // kill switch (if on) holds; nothing to route to
	}
	if out, err := s.d.Run(ctx, []string{"ip", "route", "replace", "default", "via", g.Address, "dev", g.Bridge,
		"table", strconv.Itoa(netcfg.VPNTable)}); err != nil {
		return fmt.Errorf("route to %s: %s", name, firstLine(out, err))
	}
	gw, err := s.bridgeGateway(ctx, name, g.Network)
	if err != nil {
		return err
	}
	for _, r := range netcfg.GluetunRules(gw) {
		if _, err := s.d.Run(ctx, gluetunIptables(name, r, "-C")); err == nil {
			continue
		}
		if out, err := s.d.Run(ctx, gluetunIptables(name, r, "-A")); err != nil {
			return fmt.Errorf("%s firewall: %s", name, firstLine(out, err))
		}
	}
	return nil
}

// dropGluetun removes Cortex's rules from the container and its route, when
// the VPN leaves Gluetun. Best effort: the container may be gone.
func (s *Service) dropGluetun(ctx context.Context, name, network string) {
	g := s.gluetunInfo(ctx, name, network)
	if g.Address != "" {
		_, _ = s.d.Run(ctx, []string{"ip", "route", "del", "default", "via", g.Address, "table", strconv.Itoa(netcfg.VPNTable)})
	}
	if gw, err := s.bridgeGateway(ctx, name, g.Network); err == nil && g.Running {
		for _, r := range netcfg.GluetunRules(gw) {
			_, _ = s.d.Run(ctx, gluetunIptables(name, r, "-D"))
		}
	}
}

func (s *Service) bridgeGateway(ctx context.Context, name, network string) (netip.Addr, error) {
	out, err := s.d.Run(ctx, []string{"docker", "inspect", "--format", "{{json .}}", name})
	var c dockerContainer
	if err != nil || json.Unmarshal([]byte(strings.TrimSpace(out)), &c) != nil {
		return netip.Addr{}, fmt.Errorf("inspect %s: %s", name, firstLine(out, err))
	}
	nw, ok := c.NetworkSettings.Networks[network]
	if !ok {
		return netip.Addr{}, fmt.Errorf("%s is not on network %s", name, network)
	}
	return netip.ParseAddr(nw.Gateway)
}

// unitActive says whether Cortex's dnsmasq runs.
// networkd units. Ubuntu runs systemd-networkd (netplan renders into it);
// Debian installs it disabled and lets ifupdown own the uplink.
const (
	networkdUnit   = "systemd-networkd"
	waitOnlineUnit = "systemd-networkd-wait-online"
)

// ensureNetworkd starts and enables systemd-networkd before Cortex hands it a
// file. networkd manages only the links a .network file matches, so beside
// ifupdown it takes the LAN port and leaves the uplink alone. Enabling it
// also enables systemd-networkd-wait-online (Also=), which on an ifupdown
// host would hold every boot for links networkd does not manage: when that
// unit was off before, it is switched off again.
func (s *Service) ensureNetworkd(ctx context.Context) error {
	if out, err := s.d.Run(ctx, []string{"systemctl", "is-active", networkdUnit}); err == nil && strings.TrimSpace(out) == "active" {
		return nil
	}
	_, waitErr := s.d.Run(ctx, []string{"systemctl", "is-enabled", waitOnlineUnit})
	if out, err := s.d.Run(ctx, []string{"systemctl", "enable", "--now", networkdUnit}); err != nil {
		return fmt.Errorf("start systemd-networkd: %s", firstLine(out, err))
	}
	if waitErr != nil {
		_, _ = s.d.Run(ctx, []string{"systemctl", "disable", "--now", waitOnlineUnit})
	}
	log.Printf("gateway: started systemd-networkd (it was not running)")
	return nil
}

func (s *Service) unitActive(ctx context.Context) bool {
	out, err := s.d.Run(ctx, []string{"systemctl", "is-active", netcfg.DnsmasqUnitName})
	return err == nil && strings.TrimSpace(out) == "active"
}

// Run keeps the forward rules in place until ctx ends. A host-only node
// keeps only its .local name and its USB NIC's power settings.
func (s *Service) Run(ctx context.Context, every time.Duration) {
	if s.d.HostOnly {
		s.runHost(ctx, every)
		return
	}
	if err := s.EnsureForward(ctx); err != nil {
		log.Printf("gateway: forward rules: %v", err)
	}
	s.ensureMdns(ctx)
	s.Heal(ctx)
	s.FollowDNS(ctx)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.EnsureForward(ctx); err != nil {
				log.Printf("gateway: forward rules: %v", err)
			}
			s.ensureMdns(ctx)
			s.Heal(ctx)
			s.FollowDNS(ctx)
		}
	}
}

// ---- write ---------------------------------------------------------------

// SetLan configures (nil: removes) the LAN gateway.
func (s *Service) SetLan(ctx context.Context, lan *types.LanConfig, mgmt string) (types.GatewayData, error) {
	if s.d.HostOnly {
		return types.GatewayData{}, ErrRouterOnly
	}
	var dnsErr error
	if lan != nil {
		l, err := s.withContainerDNS(ctx, *lan)
		lan, dnsErr = &l, err
	}
	return s.change(ctx, mgmt, func(c *stored, v hostView) (string, error) {
		if dnsErr != nil {
			return "", dnsErr
		}
		if lan == nil {
			if c.Lan == nil {
				return "", invalid("the LAN gateway is already off")
			}
			c.Lan, c.Policies = nil, nil
			return "LAN gateway turned off", nil
		}
		n, err := normalizeLan(*lan, v, mgmt, s.d.NetDir, c.Vpn, s.d.HasDnsmasq(), lanIface(*c))
		if err != nil {
			return "", err
		}
		// Policies outside a changed subnet would route nothing; drop them.
		pfx, _ := netip.ParsePrefix(n.Address)
		kept := c.Policies[:0:0]
		for _, p := range c.Policies {
			if a, err := netip.ParseAddr(p.Address); err == nil && pfx.Masked().Contains(a) {
				kept = append(kept, p)
			}
		}
		c.Lan, c.Policies = &n, kept
		return fmt.Sprintf("LAN %s on %s", n.Address, n.Iface), nil
	})
}

// SetVpn stores a WireGuard config and turns the tunnel on or off.
func (s *Service) SetVpn(ctx context.Context, r types.VpnRequest, mgmt string) (types.GatewayData, error) {
	if s.d.HostOnly {
		return types.GatewayData{}, ErrRouterOnly
	}
	return s.change(ctx, mgmt, func(c *stored, v hostView) (string, error) {
		if r.Remove {
			if c.Vpn == nil {
				return "", invalid("no VPN is configured")
			}
			c.Vpn = nil
			return "VPN removed", nil
		}
		if r.Backend == "gluetun" {
			name := strings.TrimSpace(r.Container)
			found := false
			for _, n := range s.gluetunCandidates(ctx) {
				found = found || n == name
			}
			if !found {
				return "", invalid("no running Gluetun container named %q", name)
			}
			g := s.gluetunInfo(ctx, name, strings.TrimSpace(r.Network))
			if g.Address == "" || g.Bridge == "" {
				return "", invalid("%s has no address on network %q", name, g.Network)
			}
			if c.Lan != nil {
				if p, err := netip.ParsePrefix(c.Lan.Address); err == nil {
					if a, err := netip.ParseAddr(g.Address); err == nil && p.Masked().Contains(a) {
						return "", invalid("%s is inside the LAN %s", a, p.Masked())
					}
				}
			}
			c.Vpn = &storedVPN{Backend: "gluetun", Container: name, Network: g.Network, Enabled: r.Enabled, KillSwitch: r.KillSwitch}
			state := "off"
			if r.Enabled {
				state = "on"
			}
			return fmt.Sprintf("VPN %s via Gluetun container %s", state, name), nil
		}
		if r.Backend != "" && r.Backend != "wireguard" {
			return "", invalid("unknown VPN backend %q", r.Backend)
		}
		text := strings.TrimSpace(r.WireGuard)
		if text == "" && c.backend() == "gluetun" {
			return "", invalid("paste a WireGuard config to switch the VPN to WireGuard")
		}
		if text == "" {
			if c.Vpn == nil {
				return "", invalid("paste a WireGuard config to set up the VPN")
			}
			text = c.Vpn.WireGuard
		}
		if len(text) > 8192 {
			return "", invalid("the WireGuard config is too long")
		}
		wg, err := netcfg.ParseWireGuard(text)
		if err != nil {
			return "", invalid("WireGuard config: %v", err)
		}
		for _, l := range v.links {
			if l.Name == netcfg.VPNIface {
				continue
			}
			for _, a := range l.Addrs {
				if netcfg.Overlaps(a, wg.Address) {
					return "", invalid("tunnel address %s overlaps %s on %s", wg.Address, a, l.Name)
				}
			}
		}
		if c.Lan != nil {
			if p, err := netip.ParsePrefix(c.Lan.Address); err == nil && netcfg.Overlaps(p, wg.Address) {
				return "", invalid("tunnel address %s overlaps the LAN %s", wg.Address, p.Masked())
			}
		}
		c.Vpn = &storedVPN{Enabled: r.Enabled, KillSwitch: r.KillSwitch, WireGuard: text}
		state := "off"
		if r.Enabled {
			state = "on"
		}
		return fmt.Sprintf("VPN %s via %s", state, wg.Endpoint), nil
	})
}

// SetPolicies replaces the list of LAN clients routed through the VPN.
func (s *Service) SetPolicies(ctx context.Context, ps []types.VpnPolicy, mgmt string) (types.GatewayData, error) {
	if s.d.HostOnly {
		return types.GatewayData{}, ErrRouterOnly
	}
	return s.change(ctx, mgmt, func(c *stored, v hostView) (string, error) {
		if c.Lan == nil {
			return "", invalid("set up the LAN gateway first; only its clients can be routed")
		}
		if len(ps) > 64 {
			return "", invalid("at most 64 VPN rules")
		}
		pfx, _ := netip.ParsePrefix(c.Lan.Address)
		seen := map[string]bool{}
		out := make([]types.VpnPolicy, 0, len(ps))
		for _, p := range ps {
			p.Name = strings.TrimSpace(p.Name)
			if len(p.Name) > 64 || strings.IndexFunc(p.Name, unicode.IsControl) >= 0 {
				return "", invalid("rule name %q is too long or has control characters", p.Name)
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
			seen[a.String()] = true
			p.Address = a.String()
			out = append(out, p)
		}
		c.Policies = out
		on := 0
		for _, p := range out {
			if p.Enabled {
				on++
			}
		}
		return fmt.Sprintf("%d client(s) routed through the VPN", on), nil
	})
}

// Confirm keeps the pending change.
func (s *Service) Confirm(ctx context.Context, mgmt string) (types.GatewayData, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending == nil {
		v, _ := s.dataLocked(ctx, mgmt)
		return v, fmt.Errorf("%w: nothing to confirm", ErrNotFound)
	}
	s.pending.stop()
	s.pending = nil
	return s.dataLocked(ctx, mgmt)
}

// Revert undoes the pending change now.
func (s *Service) Revert(ctx context.Context, mgmt string) (types.GatewayData, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending == nil {
		v, _ := s.dataLocked(ctx, mgmt)
		return v, fmt.Errorf("%w: nothing to revert", ErrNotFound)
	}
	s.pending.stop()
	err := s.revertLocked(ctx)
	v, _ := s.dataLocked(ctx, mgmt)
	return v, err
}

// change validates edit against a copy of the config, applies the rendered
// files and arms the automatic revert.
func (s *Service) change(ctx context.Context, mgmt string, edit func(*stored, hostView) (string, error)) (types.GatewayData, error) {
	if !s.busy.TryLock() {
		return types.GatewayData{}, ErrBusy
	}
	defer s.busy.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending != nil {
		v, _ := s.dataLocked(ctx, mgmt)
		return v, ErrPending
	}
	s.reloadLocked()
	v, err := s.observe(ctx)
	if err != nil {
		return types.GatewayData{}, err
	}
	next := s.cfg.clone()
	summary, err := edit(&next, v)
	if err != nil {
		d, _ := s.dataLocked(ctx, mgmt)
		return d, err
	}
	files, err := s.render(next)
	if err != nil {
		d, _ := s.dataLocked(ctx, mgmt)
		return d, invalid("%v", err)
	}
	prev := s.cfg
	snap, err := s.applyLocked(ctx, prev, next, files)
	if err != nil {
		d, _ := s.dataLocked(ctx, mgmt)
		return d, err
	}
	p := &pending{summary: summary, deadline: s.d.Now().Add(s.d.Confirm), files: snap, prev: prev}
	p.stop = s.d.AfterFunc(s.d.Confirm, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.pending != p {
			return
		}
		log.Printf("gateway: %q not confirmed in %s, reverting", summary, s.d.Confirm)
		if err := s.revertLocked(context.Background()); err != nil {
			log.Printf("gateway: revert: %v", err)
		}
	})
	s.pending = p
	return s.dataLocked(ctx, mgmt)
}

// applyLocked writes files, reloads networkd and restores everything if a
// step fails. It returns the previous file contents for a later revert.
func (s *Service) applyLocked(ctx context.Context, prev, next stored, files map[string]string) (map[string]*string, error) {
	snap := map[string]*string{}
	want := map[string]*string{}
	for _, p := range s.managed(prev, next) {
		if b, err := s.d.ReadFile(p); err == nil {
			t := string(b)
			snap[p] = &t
		} else {
			snap[p] = nil
		}
		if t, ok := files[p]; ok {
			t := t
			want[p] = &t
		} else {
			want[p] = nil
		}
	}
	s.cfg = next
	if err := s.writeAndReload(ctx, snap, want, prev, next); err != nil {
		s.cfg = prev
		if rerr := s.writeAndReload(ctx, want, snap, next, prev); rerr != nil {
			log.Printf("gateway: rollback after failed apply: %v", rerr)
		}
		return nil, err
	}
	if err := s.save(); err != nil {
		log.Printf("gateway: save config: %v", err)
	}
	return snap, nil
}

func (s *Service) revertLocked(ctx context.Context) error {
	p := s.pending
	s.pending = nil
	cur := map[string]*string{}
	for path := range p.files {
		if b, err := s.d.ReadFile(path); err == nil {
			t := string(b)
			cur[path] = &t
		} else {
			cur[path] = nil
		}
	}
	next := s.cfg
	s.cfg = p.prev
	s.cfg.Mdns = next.Mdns // set on its own, never part of a pending change
	s.cfg.NoAutoHeal = next.NoAutoHeal
	err := s.writeAndReload(ctx, cur, p.files, next, p.prev)
	if serr := s.save(); serr != nil {
		log.Printf("gateway: save config: %v", serr)
	}
	return err
}

// writeAndReload moves the files from have to want and makes networkd, the
// routing rules and the forward rules match.
func (s *Service) writeAndReload(ctx context.Context, have, want map[string]*string, from, to stored) error {
	unit, conf := s.d.DnsmasqUnit, s.d.DnsmasqConf
	unitChanged := !eq(have[unit], want[unit])
	dnsmasqChanged := unitChanged || !eq(have[conf], want[conf])
	if have[unit] != nil && want[unit] == nil {
		// Stop it while its unit file still exists.
		_, _ = s.d.Run(ctx, []string{"systemctl", "disable", "--now", netcfg.DnsmasqUnitName})
	}
	if from.gluetunOn() && (!to.gluetunOn() || from.Vpn.Container != to.Vpn.Container || from.Vpn.Network != to.Vpn.Network) {
		s.dropGluetun(ctx, from.Vpn.Container, from.Vpn.Network)
	}
	for _, p := range sortedPorts(to) {
		if err := s.releaseIfupdown(ctx, p); err != nil {
			return err
		}
	}
	netdevChanged := false
	var ports []string // ports whose own file changed
	for _, p := range s.managed(from, to) {
		h, w := have[p], want[p]
		if eq(h, w) {
			continue
		}
		if b := filepath.Base(p); strings.HasPrefix(b, netcfg.IfacePrefix) {
			ports = append(ports, strings.TrimSuffix(strings.TrimPrefix(b, netcfg.IfacePrefix), ".network"))
		}
		if strings.HasSuffix(p, ".netdev") {
			netdevChanged = true
		}
		if w == nil {
			if err := s.d.Remove(p); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("remove %s: %w", p, err)
			}
			continue
		}
		perm := os.FileMode(0o644)
		if strings.HasSuffix(p, ".netdev") {
			perm = 0o640 // holds the private key
		}
		if err := s.d.WriteFile(p, []byte(*w), perm); err != nil {
			return fmt.Errorf("write %s: %w", p, err)
		}
		if perm == 0o640 {
			if err := s.d.Chgrp(p, "systemd-network"); err != nil {
				return fmt.Errorf("chgrp %s: %w", p, err)
			}
		}
	}
	run := func(argv ...string) error {
		if out, err := s.d.Run(ctx, argv); err != nil {
			return fmt.Errorf("%s: %s", strings.Join(argv[:2], " "), firstLine(out, err))
		}
		return nil
	}
	// networkd never deletes a netdev on reload; drop the old link so the
	// new definition (or none) takes effect.
	if netdevChanged {
		_, _ = s.d.Run(ctx, []string{"ip", "link", "del", netcfg.VPNIface})
	}
	if unitChanged {
		if err := run("systemctl", "daemon-reload"); err != nil {
			return err
		}
	}
	if err := s.ensureNetworkd(ctx); err != nil {
		return err
	}
	if err := run("networkctl", "reload"); err != nil {
		return err
	}
	oldLan, newLan := lanIface(from), lanIface(to)
	if oldLan != "" && oldLan != newLan {
		// The interface leaves Cortex: networkd stops managing it but keeps
		// the old router address, so take it off.
		_, _ = s.d.Run(ctx, []string{"ip", "-4", "addr", "flush", "dev", oldLan})
	}
	// Reconfiguring the LAN port drops its address for a moment and every
	// client with it, so only when its own file changed or the LAN moved.
	lanFile := s.path(netcfg.LANFile())
	if newLan != "" && (oldLan != newLan || !eq(have[lanFile], want[lanFile])) {
		if err := run("networkctl", "reconfigure", newLan); err != nil {
			return err
		}
	}
	for _, p := range ports {
		// Picks up our file, or netplan's again once ours is gone.
		if err := run("networkctl", "reconfigure", p); err != nil {
			return err
		}
	}
	for _, p := range sortedPorts(from) {
		if _, kept := to.Ifaces[p]; !kept {
			if err := s.returnIfupdown(ctx, p); err != nil {
				return err
			}
		}
	}
	if want[unit] != nil && (dnsmasqChanged || !s.unitActive(ctx)) {
		// After the LAN has its address. --test in ExecStartPre refuses a bad
		// file, which fails the apply and rolls it back.
		if err := run("systemctl", "enable", netcfg.DnsmasqUnitName); err != nil {
			return err
		}
		if err := run("systemctl", "restart", netcfg.DnsmasqUnitName); err != nil {
			return err
		}
	}
	s.dropStaleRules(ctx, to)
	return s.ensureForwardLocked(ctx)
}

// dropStaleRules removes Cortex-priority policy rules and tunnel routes the
// new config no longer has (networkd adds rules but does not always remove
// the ones of a file that went away).
func (s *Service) dropStaleRules(ctx context.Context, c stored) {
	want := map[int]bool{}
	rt := c.routing()
	if rt.VPNOn && len(rt.Clients) > 0 {
		for i := 0; i <= len(rt.Clients); i++ {
			want[netcfg.RulePriority+i] = true
		}
	}
	out, err := s.d.Run(ctx, []string{"ip", "-j", "rule", "show"})
	if err != nil {
		return
	}
	var rules []struct {
		Priority int `json:"priority"`
	}
	i := strings.Index(out, "[")
	if i < 0 || json.Unmarshal([]byte(out[i:]), &rules) != nil {
		return
	}
	for _, r := range rules {
		if r.Priority >= netcfg.RulePriority && r.Priority < netcfg.RulePriority+100 && !want[r.Priority] {
			_, _ = s.d.Run(ctx, []string{"ip", "rule", "del", "priority", strconv.Itoa(r.Priority)})
		}
	}
	if !rt.VPNOn {
		_, _ = s.d.Run(ctx, []string{"ip", "route", "flush", "table", strconv.Itoa(netcfg.VPNTable)})
	}
}

func lanIface(c stored) string {
	if c.Lan == nil {
		return ""
	}
	return c.Lan.Iface
}

func eq(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// reloadLocked takes gateway.json from disk when another process wrote a
// newer version: on the master's host the network daemon and the master's
// host-only gateway share the file, so an edit starts from whichever saved
// last and never writes back a stale copy (the router's firewall included).
func (s *Service) reloadLocked() {
	if s.d.StateFile == "" {
		return
	}
	b, err := s.d.ReadFile(s.d.StateFile)
	if err != nil {
		return
	}
	var f fileState
	if json.Unmarshal(b, &f) != nil {
		return
	}
	s.stampMu.Lock()
	defer s.stampMu.Unlock()
	if f.Stamp.Version > s.stamp.Version {
		s.cfg, s.stamp = f.stored, f.Stamp
	}
}

func (s *Service) save() error {
	if s.d.StateFile == "" {
		return nil
	}
	s.stampMu.Lock()
	next := s.stamp
	next.Bump(s.d.Now())
	b, err := json.MarshalIndent(fileState{Stamp: next, stored: s.cfg}, "", "  ")
	if err == nil {
		err = s.d.WriteFile(s.d.StateFile, b, 0o600)
	}
	if err == nil {
		s.stamp = next
	}
	s.stampMu.Unlock()
	if err == nil && s.d.OnSave != nil {
		s.d.OnSave()
	}
	return err
}

func (c stored) clone() stored {
	b, _ := json.Marshal(c)
	var n stored
	_ = json.Unmarshal(b, &n)
	return n
}

// routing is what the LAN file needs about the VPN.
func (c stored) routing() netcfg.Routing {
	r := netcfg.Routing{}
	if c.Vpn == nil || !c.Vpn.Enabled || c.Lan == nil {
		return r
	}
	r.VPNOn, r.KillSwitch = true, c.Vpn.KillSwitch
	for _, p := range c.Policies {
		if !p.Enabled {
			continue
		}
		if a, err := netip.ParseAddr(p.Address); err == nil {
			r.Clients = append(r.Clients, a)
		}
	}
	return r
}

// vpnDNS is handed to VPN-routed reserved clients by dnsmasq: public
// resolvers, reached through the tunnel like the rest of their traffic.
var vpnDNS = []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("9.9.9.9")}

// render builds the desired files from a validated config, keyed by the
// absolute path they are written to.
func sortedPorts(c stored) []string {
	out := make([]string, 0, len(c.Ifaces))
	for n := range c.Ifaces {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func (s *Service) render(c stored) (map[string]string, error) {
	files := map[string]string{}
	if dns := s.resolvDNS(c); dns != nil {
		files[s.d.ResolvConf] = netcfg.RenderResolv(dns)
	}
	if c.Vpn != nil && c.Vpn.Enabled && c.backend() == "wireguard" {
		wg, err := netcfg.ParseWireGuard(c.Vpn.WireGuard)
		if err != nil {
			return nil, err
		}
		files[s.path(netcfg.VPNNetdevFile())] = netcfg.RenderVPNNetdev(wg)
		files[s.path(netcfg.VPNNetworkFile())] = netcfg.RenderVPNNetwork(wg)
	}
	for name, p := range c.Ifaces {
		f, err := toIface(name, p)
		if err != nil {
			return nil, err
		}
		files[s.path(netcfg.IfaceFile(name))] = netcfg.RenderIface(f)
	}
	if c.Lan != nil {
		l, err := toNetcfg(*c.Lan)
		if err != nil {
			return nil, err
		}
		dnsmasq := dhcpEngine(c.Lan) == "dnsmasq"
		l.ExternalDHCP = dnsmasq
		files[s.path(netcfg.LANFile())] = netcfg.RenderLAN(l, c.routing())
		if c.sharing() {
			files[s.d.SysctlConf] = netcfg.RenderSysctlForward()
		}
		if dnsmasq && (l.DHCP || c.Lan.LocalDNS) {
			d := netcfg.Dnsmasq{LAN: l, LocalDNS: c.Lan.LocalDNS, Upstream: l.DNS, LeaseFile: s.d.LeaseFile}
			if rt := c.routing(); rt.VPNOn {
				d.VPNClients, d.VPNDNS = rt.Clients, vpnDNS
			}
			files[s.d.DnsmasqConf] = netcfg.RenderDnsmasq(d)
			files[s.d.DnsmasqUnit] = netcfg.RenderDnsmasqUnit(s.d.DnsmasqConf)
		}
	}
	return files, nil
}

func toNetcfg(c types.LanConfig) (netcfg.LAN, error) {
	p, err := netip.ParsePrefix(c.Address)
	if err != nil {
		return netcfg.LAN{}, err
	}
	l := netcfg.LAN{Iface: c.Iface, Address: p, DHCP: c.Dhcp, PoolOffset: c.PoolOffset, PoolSize: c.PoolSize, LeaseMinutes: c.LeaseMinutes}
	for _, d := range c.DNS {
		a, err := netip.ParseAddr(d)
		if err != nil {
			return l, err
		}
		l.DNS = append(l.DNS, a)
	}
	for _, r := range c.Reservations {
		a, err := netip.ParseAddr(r.IP)
		if err != nil {
			return l, err
		}
		l.Reservations = append(l.Reservations, netcfg.Reservation{Name: r.Name, MAC: r.MAC, IP: a})
	}
	return l, nil
}

// dnsList checks and cleans a list of DNS servers of the LAN at router.
func dnsList(in []string, router netip.Addr) ([]string, error) {
	out := []string{}
	for _, d := range in {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		a, err := netip.ParseAddr(d)
		if err != nil || !a.Is4() {
			return in, invalid("DNS server %q is not an IPv4 address", d)
		}
		if a == router {
			// dnsmasq would forward to itself ("ignoring nameserver - local
			// interface"), and networkd's server answers no DNS at all.
			return in, invalid("the DNS server cannot be the router address %s itself; use your WAN's DNS (its router) or a public resolver", d)
		}
		out = append(out, a.String())
	}
	if len(out) > 3 {
		return in, invalid("at most 3 DNS servers")
	}
	return out, nil
}

// normalizeLan validates a LAN request against the live interfaces and fills
// the pool defaults.
//
// cur is the port that is the LAN today. A browser on the LAN itself (a
// client of Cortex's DHCP) may change that LAN's settings: the block on the
// management port only stops a different port from being turned into the
// LAN under the browser's feet. The confirm window still guards the change.
// Its addresses are not checked for overlap, so the LAN can move to another
// port with the same settings (the apply flushes the old port).
func normalizeLan(in types.LanConfig, v hostView, mgmt, netDir string, vpn *storedVPN, hasDnsmasq bool, cur string) (types.LanConfig, error) {
	in.Iface = strings.TrimSpace(in.Iface)
	// WAN: NAT goes out of it, so it has to be the interface that holds the
	// default route; any other choice would masquerade nothing.
	in.Wan = strings.TrimSpace(in.Wan)
	if in.Wan == "" {
		in.Wan = v.def.Dev
	}
	if in.Wan == "" {
		return in, invalid("no default route: connect the WAN first")
	}
	if in.Wan != v.def.Dev {
		return in, invalid("%s cannot be the WAN: the default route goes out of %s", in.Wan, v.def.Dev)
	}
	switch in.DhcpServer {
	case "":
		in.DhcpServer = "networkd"
		if hasDnsmasq {
			in.DhcpServer = "dnsmasq"
		}
	case "networkd":
	case "dnsmasq":
		if !hasDnsmasq {
			return in, invalid("dnsmasq is not installed; install it on the Dependencies page or use the built-in server")
		}
	default:
		return in, invalid("unknown DHCP server %q", in.DhcpServer)
	}
	if in.DhcpServer != "dnsmasq" {
		in.LocalDNS = false
	}
	var link *netcfg.Link
	for i := range v.links {
		if v.links[i].Name == in.Iface {
			link = &v.links[i]
		}
	}
	if link == nil {
		return in, invalid("interface %q does not exist", in.Iface)
	}
	isMgmt := false
	for _, a := range link.Addrs {
		if a.Addr().String() == mgmt && link.Name != cur {
			isMgmt = true
		}
	}
	if why := lanBlocked(*link, kindOf(*link), isMgmt, v.def.Dev, v.files[link.Name], netDir); why != "" {
		return in, invalid("%s cannot be the LAN: %s", in.Iface, why)
	}
	pfx, err := netip.ParsePrefix(strings.TrimSpace(in.Address))
	if err != nil || !pfx.Addr().Is4() {
		return in, invalid("router address must look like 10.42.0.1/24")
	}
	if !pfx.Addr().IsPrivate() {
		return in, invalid("%s is not a private address (10.x, 172.16-31.x, 192.168.x)", pfx.Addr())
	}
	if pfx.Bits() < 16 || pfx.Bits() > 29 {
		return in, invalid("use a prefix between /16 and /29")
	}
	n := netcfg.HostNumber(pfx, pfx.Addr())
	if n < 1 || n > netcfg.HostCount(pfx) {
		return in, invalid("%s is the network or broadcast address of %s", pfx.Addr(), pfx.Masked())
	}
	for _, l := range v.links {
		// The port that is the LAN today holds the router address until the
		// apply flushes it: moving the LAN to another port keeps its subnet.
		if l.Name == in.Iface || l.Name == cur {
			continue
		}
		for _, a := range l.Addrs {
			if netcfg.Overlaps(a, pfx) {
				return in, invalid("%s overlaps %s on %s; pick another subnet", pfx.Masked(), a.Masked(), l.Name)
			}
		}
	}
	if vpn != nil {
		if wg, err := netcfg.ParseWireGuard(vpn.WireGuard); err == nil && netcfg.Overlaps(wg.Address, pfx) {
			return in, invalid("%s overlaps the VPN tunnel %s", pfx.Masked(), wg.Address)
		}
	}
	in.Address = pfx.String()
	hosts := netcfg.HostCount(pfx)
	if in.Dhcp {
		if in.PoolOffset == 0 {
			in.PoolOffset = min(100, hosts/2)
		}
		if in.PoolSize == 0 {
			in.PoolSize = min(100, hosts-in.PoolOffset+1)
		}
		if in.PoolOffset < 1 || in.PoolSize < 1 || in.PoolOffset+in.PoolSize-1 > hosts {
			return in, invalid("the DHCP pool must fit in %s (hosts 1-%d)", pfx.Masked(), hosts)
		}
		if in.LeaseMinutes == netcfg.DefaultLeaseMinutes {
			in.LeaseMinutes = 0 // the default, stored as such
		}
		if in.LeaseMinutes != 0 && (in.LeaseMinutes < MinLeaseMinutes || in.LeaseMinutes > MaxLeaseMinutes) {
			return in, invalid("the DHCP lease time must be %d minutes to %d days", MinLeaseMinutes, MaxLeaseMinutes/1440)
		}
	}
	if in.DNS, err = dnsList(in.DNS, pfx.Addr()); err != nil {
		return in, err
	}
	if (in.Dhcp || in.LocalDNS) && len(in.DNS) == 0 {
		return in, invalid("give at least one DNS server")
	}
	if in.DNSContainer == "" {
		in.DNSBackup, in.DNSOnBackup = nil, false
	} else {
		if !in.LocalDNS {
			return in, invalid("a container can be the DNS only while the router answers DNS")
		}
		if in.DNSBackup, err = dnsList(in.DNSBackup, pfx.Addr()); err != nil {
			return in, err
		}
	}
	seenMAC, seenIP := map[string]bool{}, map[string]bool{}
	res := []types.DhcpReservation{}
	for _, r := range in.Reservations {
		mac, ok := netcfg.NormalizeMAC(r.MAC)
		if !ok {
			return in, invalid("%q is not a MAC address", r.MAC)
		}
		a, err := netip.ParseAddr(strings.TrimSpace(r.IP))
		if err != nil || !pfx.Masked().Contains(a) || a == pfx.Addr() {
			return in, invalid("reserved address %q must be a client address in %s", r.IP, pfx.Masked())
		}
		if hn := netcfg.HostNumber(pfx, a); hn < 1 || hn > hosts {
			return in, invalid("reserved address %s is the network or broadcast address", a)
		}
		if seenMAC[mac] || seenIP[a.String()] {
			return in, invalid("reservation %s / %s is listed twice", mac, a)
		}
		seenMAC[mac], seenIP[a.String()] = true, true
		name := strings.TrimSpace(r.Name)
		if len(name) > 64 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return in, invalid("reservation name %q is too long", name)
		}
		res = append(res, types.DhcpReservation{Name: name, MAC: mac, IP: a.String()})
	}
	in.Reservations = res
	return in, nil
}

func firstLine(out string, err error) string {
	if s := strings.TrimSpace(out); s != "" {
		if i := strings.IndexByte(s, '\n'); i > 0 {
			s = s[:i]
		}
		return s
	}
	return err.Error()
}

// writeAtomic replaces a host config file (systemd-networkd, dnsmasq, ...),
// through sudo when Cortex is not root.
func writeAtomic(path string, data []byte, perm os.FileMode) error {
	return privfs.WriteFileAtomic(path, data, perm)
}

// Sync is the router's stored config as a syncable dataset (the master keeps
// a copy, VPN private key included, over mutual TLS only).
func (s *Service) Sync() modules.Syncable { return gatewaySync{s} }

type gatewaySync struct{ s *Service }

func (x gatewaySync) Export() (modules.Stamp, json.RawMessage, error) {
	x.s.mu.Lock()
	cfg := x.s.cfg.clone()
	x.s.mu.Unlock()
	b, err := json.Marshal(cfg)
	return x.s.Stamp(), b, err
}

// Import restores the master's copy through the same change as any edit:
// applied now, kept only when someone presses Keep on the Network page in
// time, else reverted. The version then sits above the copy's.
func (x gatewaySync) Import(ctx context.Context, from modules.Stamp, data json.RawMessage) error {
	if x.s.d.HostOnly {
		return ErrRouterOnly
	}
	var in stored
	if err := json.Unmarshal(data, &in); err != nil {
		return invalid("the master's copy is unreadable: %v", err)
	}
	if _, err := x.s.change(ctx, "", func(c *stored, _ hostView) (string, error) {
		*c = in.clone()
		return fmt.Sprintf("restored the master's copy (v%d)", from.Version), nil
	}); err != nil {
		return err
	}
	x.s.mu.Lock()
	defer x.s.mu.Unlock()
	x.s.stampMu.Lock()
	if x.s.stamp.Version < from.Version {
		x.s.stamp.Version = from.Version
	}
	x.s.stampMu.Unlock()
	return x.s.save()
}
