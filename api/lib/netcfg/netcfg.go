// lib/netcfg - pure helpers for the Network gateway: parse `ip -j` and
// `networkctl --json` output, parse a pasted WireGuard config, validate
// addresses, and render the systemd-networkd files Cortex owns. No I/O here;
// internal/gateway decides what is allowed and touches the host.
//
// Why systemd-networkd: it already runs the server (netplan renders into it), it
// has a DHCP server, IP masquerading, WireGuard and policy routing rules
// built in, so the gateway needs no extra daemon. Cortex only ever writes its
// own files (FilePrefix* for the LAN and VPN, IfacePrefix* for a port's own
// settings, see iface.go) and never netplan's; a port setting, the WAN's
// included, is applied with the gateway's confirm-or-revert window.
package netcfg

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"
)

const (
	// Dir is where Cortex writes its networkd files.
	Dir = "/etc/systemd/network"
	// FilePrefix names every file Cortex owns; netplan's live in /run and
	// sort before it (10-netplan-*).
	FilePrefix = "70-cortex-"
	// VPNIface is the WireGuard link Cortex creates.
	VPNIface = "cortex-vpn"
	// VPNTable is the routing table of the first VPN: it holds the tunnel's
	// default route. Each other VPN has the next ones (MaxVPNs in all).
	VPNTable = 51820
	MaxVPNs  = 16
	// MainTable is the kernel's main table: the WAN.
	MainTable = 254
	// RulePriority is the first policy rule priority; device rules follow it.
	// Both sit before the main table's 32766.
	RulePriority = 10000
	// Marker heads every rendered file.
	Marker = "# Managed by Cortex (Network page). Edits here are overwritten."
)

// LANFile, VPNNetdevFile and VPNNetworkFile are the three files Cortex owns.
func LANFile() string        { return Dir + "/" + FilePrefix + "lan.network" }
func VPNNetdevFile() string  { return Dir + "/" + FilePrefix + "vpn.netdev" }
func VPNNetworkFile() string { return Dir + "/" + FilePrefix + "vpn.network" }

// ManagedFiles lists every path Cortex may write, in apply order.
func ManagedFiles() []string { return []string{VPNNetdevFile(), VPNNetworkFile(), LANFile()} }

// ---- ip -j ---------------------------------------------------------------

// Link is one interface from `ip -j -d addr show`.
type Link struct {
	Name      string
	MAC       string
	Kind      string // linkinfo info_kind: "", bridge, veth, wireguard, ...
	Bus       string // parentbus: usb, platform, pci, ""
	OperState string // UP, DOWN, UNKNOWN, ...
	Up        bool   // administratively up
	Carrier   bool   // LOWER_UP
	Loopback  bool
	Addrs     []netip.Prefix // IPv4 only, as configured (host bits kept)
}

type ipAddrJSON struct {
	IfName    string   `json:"ifname"`
	Flags     []string `json:"flags"`
	OperState string   `json:"operstate"`
	LinkType  string   `json:"link_type"`
	Address   string   `json:"address"`
	ParentBus string   `json:"parentbus"`
	LinkInfo  *struct {
		Kind string `json:"info_kind"`
	} `json:"linkinfo"`
	AddrInfo []struct {
		Family    string `json:"family"`
		Local     string `json:"local"`
		PrefixLen int    `json:"prefixlen"`
	} `json:"addr_info"`
}

// ParseAddrs reads `ip -j -d addr show`.
func ParseAddrs(out string) ([]Link, error) {
	var raw []ipAddrJSON
	if err := json.Unmarshal([]byte(jsonArray(out)), &raw); err != nil {
		return nil, fmt.Errorf("ip addr: %w", err)
	}
	links := make([]Link, 0, len(raw))
	for _, r := range raw {
		l := Link{Name: r.IfName, MAC: r.Address, OperState: r.OperState, Bus: r.ParentBus,
			Loopback: r.LinkType == "loopback"}
		if r.LinkInfo != nil {
			l.Kind = r.LinkInfo.Kind
		}
		for _, f := range r.Flags {
			switch f {
			case "UP":
				l.Up = true
			case "LOWER_UP":
				l.Carrier = true
			}
		}
		for _, a := range r.AddrInfo {
			if a.Family != "inet" {
				continue
			}
			ip, err := netip.ParseAddr(a.Local)
			if err != nil {
				continue
			}
			l.Addrs = append(l.Addrs, netip.PrefixFrom(ip, a.PrefixLen))
		}
		links = append(links, l)
	}
	return links, nil
}

// DefaultRoute is the main table's IPv4 default route.
type DefaultRoute struct {
	Gateway string
	Dev     string
}

// ParseDefaultRoute reads `ip -j route show default`; zero value when none.
func ParseDefaultRoute(out string) DefaultRoute {
	var raw []struct {
		Gateway string `json:"gateway"`
		Dev     string `json:"dev"`
	}
	if json.Unmarshal([]byte(jsonArray(out)), &raw) != nil || len(raw) == 0 {
		return DefaultRoute{}
	}
	return DefaultRoute{Gateway: raw[0].Gateway, Dev: raw[0].Dev}
}

// Neighbor is one ARP entry from `ip -j -s neigh show dev X`. Quiet is how long
// ago the device last answered; negative when unknown.
type Neighbor struct {
	IP    string
	MAC   string
	Quiet time.Duration
}

// ParseNeighbors keeps IPv4 entries that have a MAC.
func ParseNeighbors(out string) []Neighbor {
	var raw []struct {
		Dst    string   `json:"dst"`
		LLAddr string   `json:"lladdr"`
		State  []string `json:"state"`
		// Confirmed is the seconds since the device last answered.
		Confirmed *int64 `json:"confirmed"`
	}
	if json.Unmarshal([]byte(jsonArray(out)), &raw) != nil {
		return nil
	}
	var ns []Neighbor
	for _, r := range raw {
		ip, err := netip.ParseAddr(r.Dst)
		if err != nil || !ip.Is4() || r.LLAddr == "" {
			continue
		}
		n := Neighbor{IP: r.Dst, MAC: strings.ToLower(r.LLAddr), Quiet: -1}
		if r.Confirmed != nil && *r.Confirmed >= 0 {
			n.Quiet = time.Duration(*r.Confirmed) * time.Second
		} else if slices.Contains(r.State, "REACHABLE") {
			n.Quiet = 0
		}
		ns = append(ns, n)
	}
	return ns
}

// LinkStats is `ip -j -s link show X`: counters for the VPN card.
type LinkStats struct {
	Exists  bool
	Up      bool
	RxBytes uint64
	TxBytes uint64
}

// ParseLinkStats reads `ip -j -s link show X`.
func ParseLinkStats(out string) LinkStats {
	var raw []struct {
		Flags []string `json:"flags"`
		Stats struct {
			Rx struct {
				Bytes uint64 `json:"bytes"`
			} `json:"rx"`
			Tx struct {
				Bytes uint64 `json:"bytes"`
			} `json:"tx"`
		} `json:"stats64"`
	}
	if json.Unmarshal([]byte(jsonArray(out)), &raw) != nil || len(raw) == 0 {
		return LinkStats{}
	}
	s := LinkStats{Exists: true, RxBytes: raw[0].Stats.Rx.Bytes, TxBytes: raw[0].Stats.Tx.Bytes}
	for _, f := range raw[0].Flags {
		if f == "UP" {
			s.Up = true
		}
	}
	return s
}

// ---- networkctl ------------------------------------------------------------

// LinkStatus is the part of `networkctl status X --json=short` the gateway
// reads: the file networkd applied, the DHCP server's leases (LAN), and the
// port's own state: its IPv4 addresses and how each was configured, the
// default gateway, the DNS servers and, as a DHCP client, the lease timers.
type LinkStatus struct {
	NetworkFile string
	Leases      []Lease
	Addrs       []StatusAddr
	Gateway     string
	DNS         []string
	// Client lease timers, CLOCK_BOOTTIME microseconds (0: unknown).
	LeaseRenewUSec uint64
}

// StatusAddr is one IPv4 address of the port. Source is networkd's
// ConfigSource: static, DHCPv4, foreign, ... Provider is the DHCP server
// that gave it; ValidUSec its end of life in CLOCK_BOOTTIME microseconds.
type StatusAddr struct {
	Prefix    netip.Prefix
	Source    string
	Provider  string
	ValidUSec uint64
}

// Mode is how the port's IPv4 address is configured: dhcp, static or "".
func (st LinkStatus) Mode() string {
	mode := ""
	for _, a := range st.Addrs {
		switch strings.ToLower(a.Source) {
		case "dhcpv4":
			return "dhcp"
		case "static":
			mode = "static"
		}
	}
	return mode
}

// Lease is one DHCP server lease handed out on the LAN.
type Lease struct {
	IP       string
	MAC      string
	Hostname string
	// ExpiresUSec is CLOCK_BOOTTIME microseconds as networkd reports it; the
	// caller only compares it, so the epoch does not matter.
	ExpiresUSec uint64
	// Expires is when a dnsmasq lease ends, unix seconds; 0: never or not
	// known (networkd's leases carry ExpiresUSec instead).
	Expires int64
}

type statusAddrJSON struct {
	Family         int    `json:"Family"`
	Address        []int  `json:"Address"`
	PrefixLength   int    `json:"PrefixLength"`
	ConfigSource   string `json:"ConfigSource"`
	ConfigProvider []int  `json:"ConfigProvider"`
	// systemd 255 writes both ValidLifetimeUSec and ValidLifetimeUsec;
	// encoding/json matches names case-insensitively, so either fills it.
	ValidLifetimeUSec uint64 `json:"ValidLifetimeUSec"`
}

// ParseLinkStatus reads `networkctl status X --json=short`. Fields are read
// leniently: networkd emits addresses and client ids as byte arrays and
// leaves out what it does not know.
func ParseLinkStatus(out string) LinkStatus {
	var raw struct {
		NetworkFile string           `json:"NetworkFile"`
		Addresses   []statusAddrJSON `json:"Addresses"`
		Routes      []struct {
			Family                  int    `json:"Family"`
			DestinationPrefixLength int    `json:"DestinationPrefixLength"`
			Gateway                 []int  `json:"Gateway"`
			Table                   int    `json:"Table"`
			ConfigState             string `json:"ConfigState"`
		} `json:"Routes"`
		DNS []struct {
			Family  int   `json:"Family"`
			Address []int `json:"Address"`
		} `json:"DNS"`
		DHCPv4Client *struct {
			Lease *struct {
				Timeout1USec uint64 `json:"Timeout1USec"`
			} `json:"Lease"`
		} `json:"DHCPv4Client"`
		DHCPServer *struct {
			Leases []struct {
				ClientID       []int  `json:"ClientId"`
				Address        []int  `json:"Address"`
				Hostname       string `json:"Hostname"`
				ExpirationUSec uint64 `json:"ExpirationUSec"`
			} `json:"Leases"`
		} `json:"DHCPServer"`
	}
	i := strings.Index(out, "{")
	if i < 0 || json.Unmarshal([]byte(out[i:]), &raw) != nil {
		return LinkStatus{}
	}
	st := LinkStatus{NetworkFile: raw.NetworkFile, DNS: []string{}}
	for _, a := range raw.Addresses {
		ip, ok := bytesAddr(a.Address)
		if a.Family != 2 || !ok || !ip.Is4() {
			continue
		}
		pfx := netip.PrefixFrom(ip, a.PrefixLength)
		if !pfx.IsValid() {
			pfx = netip.PrefixFrom(ip, 32)
		}
		sa := StatusAddr{Prefix: pfx, Source: a.ConfigSource, ValidUSec: a.ValidLifetimeUSec}
		if p, ok := bytesAddr(a.ConfigProvider); ok {
			sa.Provider = p.String()
		}
		st.Addrs = append(st.Addrs, sa)
	}
	for _, r := range raw.Routes {
		if r.Family == 2 && r.DestinationPrefixLength == 0 && (r.Table == 0 || r.Table == 254) {
			if g, ok := bytesAddr(r.Gateway); ok && st.Gateway == "" {
				st.Gateway = g.String()
			}
		}
	}
	for _, d := range raw.DNS {
		if a, ok := bytesAddr(d.Address); ok {
			st.DNS = append(st.DNS, a.String())
		}
	}
	if c := raw.DHCPv4Client; c != nil && c.Lease != nil {
		st.LeaseRenewUSec = c.Lease.Timeout1USec
	}
	if raw.DHCPServer != nil {
		for _, l := range raw.DHCPServer.Leases {
			if len(l.Address) != 4 {
				continue
			}
			ip := fmt.Sprintf("%d.%d.%d.%d", l.Address[0], l.Address[1], l.Address[2], l.Address[3])
			st.Leases = append(st.Leases, Lease{IP: ip, MAC: clientMAC(l.ClientID), Hostname: l.Hostname, ExpiresUSec: l.ExpirationUSec})
		}
	}
	return st
}

// bytesAddr turns networkd's 4- or 16-byte array into an address.
func bytesAddr(b []int) (netip.Addr, bool) {
	if len(b) != 4 && len(b) != 16 {
		return netip.Addr{}, false
	}
	raw := make([]byte, len(b))
	for i, v := range b {
		if v < 0 || v > 255 {
			return netip.Addr{}, false
		}
		raw[i] = byte(v)
	}
	a, ok := netip.AddrFromSlice(raw)
	if !ok || a.IsUnspecified() {
		return netip.Addr{}, false
	}
	return a.Unmap(), true
}

// clientMAC turns a DHCP client id of type 1 (ethernet) into a MAC.
func clientMAC(id []int) string {
	if len(id) != 7 || id[0] != 1 {
		return ""
	}
	parts := make([]string, 6)
	for i, b := range id[1:] {
		parts[i] = fmt.Sprintf("%02x", b)
	}
	return strings.Join(parts, ":")
}

// jsonArray cuts the JSON array out of output that may carry a warning line.
func jsonArray(out string) string {
	i, j := strings.Index(out, "["), strings.LastIndex(out, "]")
	if i < 0 || j < i {
		return "[]"
	}
	return out[i : j+1]
}
