// lib/netcfg/render.go - validation helpers, the WireGuard config parser and
// the networkd file renderers.
package netcfg

import (
	"encoding/base64"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

// LAN is the downstream side: one physical interface, the router address on
// it, the DHCP server and the clients routed through the VPN.
// DefaultLeaseMinutes is the DHCP lease time when none is set (12 h).
const DefaultLeaseMinutes = 720

// Lease returns how long a lease of l lasts, in minutes.
func (l LAN) Lease() int {
	if l.LeaseMinutes > 0 {
		return l.LeaseMinutes
	}
	return DefaultLeaseMinutes
}

type LAN struct {
	Iface        string
	Address      netip.Prefix // router address with prefix, e.g. 10.42.0.1/24
	DHCP         bool
	PoolOffset   int // first leased host number inside the subnet
	PoolSize     int
	DNS          []netip.Addr // handed to clients; empty = the router itself
	Reservations []Reservation
	// LeaseMinutes is how long a DHCP lease lasts; a client renews at half
	// of it. 0: DefaultLeaseMinutes.
	LeaseMinutes int
	// ExternalDHCP leaves DHCP to dnsmasq: networkd only sets the address
	// and forwarding.
	ExternalDHCP bool
}

// Reservation pins one client MAC to one address.
type Reservation struct {
	Name string
	MAC  string
	IP   netip.Addr
}

// VPN is a parsed WireGuard client config (the usual wg-quick file a VPN
// provider hands out). AllowedIPs are forced to the full tunnel because which
// clients use it is decided by policy rules, not by the peer.
type VPN struct {
	PrivateKey   string
	Address      netip.Prefix
	PublicKey    string
	PresharedKey string
	Endpoint     string
	Keepalive    int
}

// Routing is what the LAN file needs to know about the VPNs: each one that is
// on has a routing table of its own, and every LAN device goes to one of them
// or to the main table (the WAN).
type Routing struct {
	Tables   []VPNRoute    // the VPNs that are on
	Clients  []ClientRoute // devices with a route of their own
	LANTable int           // the table of every other device; 0: the WAN
}

// VPNRoute is one VPN's table. KillSwitch: its devices get no route at all
// while the tunnel is down.
type VPNRoute struct {
	Table      int
	KillSwitch bool
}

// ClientRoute sends one LAN device to a table; MainTable is the WAN.
type ClientRoute struct {
	Addr  netip.Addr
	Table int
}

// PolicyRule is one `ip rule` Cortex owns.
type PolicyRule struct {
	Priority int
	From     netip.Prefix // not valid: any source
	Iif      string       // "" any
	Table    int
	Suppress bool // ignore the table's default route
}

// used says whether a table has a device: a VPN nobody uses needs no rule.
func (r Routing) used(table int) bool {
	if r.LANTable == table {
		return true
	}
	for _, c := range r.Clients {
		if c.Table == table {
			return true
		}
	}
	return false
}

// Rules are the policy rules of r for the LAN l, first match first.
func (r Routing) Rules(l LAN) []PolicyRule {
	var out []PolicyRule
	for _, c := range r.Clients {
		if c.Table == MainTable && r.LANTable == 0 {
			continue // the WAN is where it goes anyway
		}
		out = append(out, PolicyRule{From: netip.PrefixFrom(c.Addr, 32), Table: c.Table})
	}
	if r.LANTable != 0 {
		// Only what comes in from the LAN: the router's own traffic has an
		// address in the same subnet and stays on the WAN.
		out = append(out, PolicyRule{From: l.Address.Masked(), Iif: l.Iface, Table: r.LANTable})
	}
	if len(out) == 0 {
		return nil
	}
	// wg-quick's trick: look in main first but ignore its default route, so
	// LAN, WAN-subnet and container destinations stay local; only what would
	// have gone to the internet falls through to a tunnel.
	out = append([]PolicyRule{{Table: MainTable, Suppress: true}}, out...)
	for i := range out {
		out[i].Priority = RulePriority + i
	}
	return out
}

var macRe = regexp.MustCompile(`^[0-9a-f]{2}(:[0-9a-f]{2}){5}$`)

// NormalizeMAC lowercases a MAC and accepts '-' separators.
func NormalizeMAC(s string) (string, bool) {
	m := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), "-", ":"))
	return m, macRe.MatchString(m)
}

// Overlaps says whether two prefixes share any address.
func Overlaps(a, b netip.Prefix) bool { return a.Masked().Overlaps(b.Masked()) }

// HostCount is the number of usable host addresses in an IPv4 prefix.
func HostCount(p netip.Prefix) int {
	bits := 32 - p.Bits()
	if bits <= 1 {
		return 0
	}
	return (1 << bits) - 2
}

// NthHost is the n-th address of the subnet (n=1 is the first host).
func NthHost(p netip.Prefix, n int) netip.Addr {
	b := p.Masked().Addr().As4()
	v := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	v += uint32(n)
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}

// HostNumber is the inverse of NthHost.
func HostNumber(p netip.Prefix, a netip.Addr) int {
	base := p.Masked().Addr().As4()
	x := a.As4()
	return int((uint32(x[0])<<24 | uint32(x[1])<<16 | uint32(x[2])<<8 | uint32(x[3])) -
		(uint32(base[0])<<24 | uint32(base[1])<<16 | uint32(base[2])<<8 | uint32(base[3])))
}

// ValidKey checks a WireGuard key: 32 bytes, base64.
func ValidKey(k string) bool {
	b, err := base64.StdEncoding.DecodeString(k)
	return err == nil && len(b) == 32
}

// ParseWireGuard reads a wg-quick style config. Only one peer is supported;
// DNS, PostUp and friends are ignored (they are wg-quick features, not
// WireGuard's). Errors name the field, never echo a key.
func ParseWireGuard(text string) (VPN, error) {
	var v VPN
	section, peers := "", 0
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if i := strings.IndexAny(line, "#;"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = strings.ToLower(strings.Trim(line, "[] "))
			if section == "peer" {
				peers++
			}
			continue
		}
		k, val, ok := strings.Cut(line, "=")
		if !ok {
			return v, fmt.Errorf("line %q is not key = value", truncate(line))
		}
		k, val = strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(val)
		switch section + "." + k {
		case "interface.privatekey":
			v.PrivateKey = val
		case "interface.address":
			for _, a := range strings.Split(val, ",") {
				p, err := netip.ParsePrefix(strings.TrimSpace(a))
				if err != nil {
					if ip, err2 := netip.ParseAddr(strings.TrimSpace(a)); err2 == nil {
						p = netip.PrefixFrom(ip, ip.BitLen())
					} else {
						return v, fmt.Errorf("Address %q is not an address", strings.TrimSpace(a))
					}
				}
				if p.Addr().Is4() && !v.Address.IsValid() {
					v.Address = p
				}
			}
		case "peer.publickey":
			v.PublicKey = val
		case "peer.presharedkey":
			v.PresharedKey = val
		case "peer.endpoint":
			v.Endpoint = val
		case "peer.persistentkeepalive":
			n, err := strconv.Atoi(val)
			if err != nil || n < 0 || n > 65535 {
				return v, fmt.Errorf("PersistentKeepalive %q is not a number of seconds", val)
			}
			v.Keepalive = n
		}
	}
	switch {
	case peers == 0:
		return v, fmt.Errorf("no [Peer] section")
	case peers > 1:
		return v, fmt.Errorf("%d [Peer] sections; only one tunnel peer is supported", peers)
	case !ValidKey(v.PrivateKey):
		return v, fmt.Errorf("[Interface] PrivateKey is missing or not a WireGuard key")
	case !v.Address.IsValid():
		return v, fmt.Errorf("[Interface] Address needs an IPv4 address")
	case !ValidKey(v.PublicKey):
		return v, fmt.Errorf("[Peer] PublicKey is missing or not a WireGuard key")
	case v.PresharedKey != "" && !ValidKey(v.PresharedKey):
		return v, fmt.Errorf("[Peer] PresharedKey is not a WireGuard key")
	}
	host, port, err := net.SplitHostPort(v.Endpoint)
	if err != nil || host == "" || strings.ContainsAny(host, " \t") {
		return v, fmt.Errorf("[Peer] Endpoint must be host:port")
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return v, fmt.Errorf("[Peer] Endpoint port %q is not a port", port)
	}
	if v.Keepalive == 0 {
		v.Keepalive = 25 // behind the ISP's NAT the tunnel needs keepalives
	}
	return v, nil
}

func truncate(s string) string {
	if len(s) > 24 {
		return s[:24] + "..."
	}
	return s
}

// RenderLAN is the .network file for the LAN interface: the router address,
// forwarding and masquerading for the LAN subnet (out of the WAN and out of
// the tunnel alike), the DHCP server, and the VPN policy rules.
func RenderLAN(l LAN, r Routing) string {
	var b strings.Builder
	w := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	w("%s", Marker)
	w("[Match]\nName=%s\n", l.Iface)
	w("[Link]\nRequiredForOnline=no\n")
	w("[Network]")
	w("Address=%s", l.Address)
	w("ConfigureWithoutCarrier=yes")
	w("IPForward=ipv4")
	// NAT is an iptables MASQUERADE scoped to the WAN (NatRules), not
	// IPMasquerade=, which would also rewrite LAN traffic sent to containers.
	w("LinkLocalAddressing=no")
	w("IPv6AcceptRA=no")
	if l.DHCP && !l.ExternalDHCP {
		w("DHCPServer=yes")
		w("")
		w("[DHCPServer]")
		w("PoolOffset=%d", l.PoolOffset)
		w("PoolSize=%d", l.PoolSize)
		w("DefaultLeaseTimeSec=%d", l.Lease()*60)
		w("MaxLeaseTimeSec=%d", l.Lease()*60)
		w("EmitRouter=yes")
		w("EmitDNS=yes")
		dns := make([]string, 0, len(l.DNS))
		for _, d := range l.DNS {
			dns = append(dns, d.String())
		}
		if len(dns) == 0 {
			dns = []string{l.Address.Addr().String()}
		}
		w("DNS=%s", strings.Join(dns, " "))
		for _, res := range l.Reservations {
			w("")
			w("[DHCPServerStaticLease]")
			w("MACAddress=%s", res.MAC)
			w("Address=%s", res.IP)
		}
	}
	rules := r.Rules(l)
	for _, p := range rules {
		w("")
		w("[RoutingPolicyRule]")
		if p.From.IsValid() {
			w("From=%s", p.From)
		}
		if p.Iif != "" {
			w("IncomingInterface=%s", p.Iif)
		}
		if p.Table == MainTable {
			w("Table=main")
		} else {
			w("Table=%d", p.Table)
		}
		if p.Suppress {
			w("SuppressPrefixLength=0")
		}
		w("Priority=%d", p.Priority)
	}
	for _, t := range r.Tables {
		if !t.KillSwitch || !r.used(t.Table) {
			continue
		}
		// Lower priority than the tunnel's own default route: used only
		// when the tunnel is down, so VPN clients never leak to the WAN.
		w("")
		w("[Route]")
		w("Type=unreachable")
		w("Destination=0.0.0.0/0")
		w("Table=%d", t.Table)
		w("Metric=65535")
	}
	return b.String()
}

// RenderVPNNetdev is the WireGuard netdev. Its routes go to table only, so
// the server itself and every client without a rule keep using the WAN.
func RenderVPNNetdev(v VPN, table int) string {
	var b strings.Builder
	w := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	w("%s", Marker)
	w("[NetDev]\nName=%s\nKind=wireguard\n", VPNIface)
	w("[WireGuard]\nPrivateKey=%s\nRouteTable=%d\n", v.PrivateKey, table)
	w("[WireGuardPeer]")
	w("PublicKey=%s", v.PublicKey)
	if v.PresharedKey != "" {
		w("PresharedKey=%s", v.PresharedKey)
	}
	w("Endpoint=%s", v.Endpoint)
	w("AllowedIPs=0.0.0.0/0")
	w("PersistentKeepalive=%d", v.Keepalive)
	return b.String()
}

// RenderVPNNetwork gives the tunnel its address.
func RenderVPNNetwork(v VPN) string {
	return fmt.Sprintf("%s\n[Match]\nName=%s\n\n[Link]\nRequiredForOnline=no\n\n[Network]\nAddress=%s\nLinkLocalAddressing=no\nIPv6AcceptRA=no\n",
		Marker, VPNIface, v.Address)
}

// ---- forward rules -----------------------------------------------------------

// FwComment tags the iptables rules Cortex adds to DOCKER-USER.
const FwComment = "cortex-gateway"

// ForwardRules are the DOCKER-USER rules that let LAN traffic through Docker's
// FORWARD DROP policy: anything in from the LAN, and replies back to it.
func ForwardRules(lan string) [][]string {
	return [][]string{
		{"-i", lan, "-m", "comment", "--comment", FwComment, "-j", "ACCEPT"},
		{"-o", lan, "-m", "conntrack", "--ctstate", "RELATED,ESTABLISHED", "-m", "comment", "--comment", FwComment, "-j", "ACCEPT"},
	}
}

func unquote(f []string) []string {
	out := make([]string, len(f))
	for i, s := range f {
		out[i] = strings.Trim(s, `"`)
	}
	return out
}
