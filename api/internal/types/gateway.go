// internal/types/gateway.go - the Network page: interfaces with their roles,
// the LAN gateway (address, DHCP, NAT), the WireGuard VPN and the per-client
// VPN policy rules.
package types

// NetLink is one interface. Role is wan (holds the default route), lan (the
// Cortex gateway side), vpn (the Cortex tunnel) or "". Management marks the
// interface this browser reached Cortex through. LanBlocked, when set, says
// why the interface cannot become the LAN.
//
// The live state comes from systemd-networkd: Mode is how the address was
// configured (dhcp, static, lan, or "" when networkd does not manage the
// port), with its Netmask, Gateway, DNS servers and, for DHCP, the Lease.
// Config is Cortex's own setting for the port (nil: the system's netplan
// file applies). EditBlocked, when set, says why the port cannot be edited.
// Usb is the USB device behind a usb-ethernet port (nil for any other kind,
// or when sysfs does not show it).
type NetLink struct {
	Name       string   `json:"name"`
	MAC        string   `json:"mac"`
	Kind       string   `json:"kind"` // ethernet, usb-ethernet, wireguard, bridge, container, loopback, other
	State      string   `json:"state"`
	Carrier    bool     `json:"carrier"`
	SpeedMbps  int      `json:"speedMbps"`
	Addresses  []string `json:"addresses"`
	Role       string   `json:"role"`
	Management bool     `json:"management"`
	ConfigFile string   `json:"configFile"`
	LanBlocked string   `json:"lanBlocked"`

	Mode        string       `json:"mode"`
	Netmask     string       `json:"netmask"`
	Gateway     string       `json:"gateway"`
	DNS         []string     `json:"dns"`
	Upstream    []string     `json:"upstream"` // LAN only: where its DNS forwards
	Lease       *DhcpLease   `json:"lease"`
	Config      *IfaceConfig `json:"config"`
	EditBlocked string       `json:"editBlocked"`
	Usb         *UsbAttach   `json:"usb,omitempty"`
	Bus         *NetBus      `json:"bus,omitempty"`
}

// NetBus is how a physical port reaches the CPU, read from sysfs: Bus is
// PCIe, PCI (a function built into the chipset, no link of its own), USB,
// SDIO or SoC. Standard names the negotiated link ("PCIe 3.0 x1", "USB 3.2
// Gen 1"), Speed its raw rate ("8.0 GT/s x1", "5000 Mbps"), Max what the
// device supports ("PCIe 3.0 x4 (8.0 GT/s)", "USB 3.20"), Driver the kernel
// driver (e1000e, r8152) and Slot the PCI address or USB port. Slower is set
// when the link trained below what the device supports.
type NetBus struct {
	Bus      string `json:"bus"`
	Standard string `json:"standard"`
	Speed    string `json:"speed"`
	Max      string `json:"max"`
	Driver   string `json:"driver"`
	Slot     string `json:"slot"`
	Slower   bool   `json:"slower"`
}

// UsbAttach is how a USB network adapter is attached, read from sysfs:
// Product is the manufacturer and product strings, ID idVendor:idProduct,
// Port the USB device path (2-1), SpeedMbps the negotiated USB link speed
// (5000, 480, ...) and Version bcdUSB as reported (3.00).
type UsbAttach struct {
	Product   string `json:"product"`
	ID        string `json:"id"`
	Port      string `json:"port"`
	SpeedMbps int    `json:"speedMbps"`
	Version   string `json:"version"`
}

// DhcpLease is the lease a port holds as a DHCP client. RenewIn and
// ExpiresIn are seconds from now; -1 when networkd did not say.
type DhcpLease struct {
	Server    string `json:"server"`
	RenewIn   int64  `json:"renewIn"`
	ExpiresIn int64  `json:"expiresIn"`
}

// IfaceConfig is Cortex's setting for a physical port that is not the LAN.
// Mode is dhcp (address from the upstream router) or static (Address with
// its prefix, Gateway, DNS). DNS in dhcp mode replaces the servers the
// router hands out; empty keeps them.
type IfaceConfig struct {
	Mode    string   `json:"mode"`
	Address string   `json:"address"`
	Gateway string   `json:"gateway"`
	DNS     []string `json:"dns"`
}

// MdnsInfo is the local name (name.local) avahi-daemon announces for the
// server. Enabled is Cortex's setting; Installed and Active are what the host
// reports. Hostname is the system hostname, announced when no name is set.
type MdnsInfo struct {
	Installed bool   `json:"installed"`
	Active    bool   `json:"active"`
	Enabled   bool   `json:"enabled"`
	Name      string `json:"name"`
	Hostname  string `json:"hostname"`
}

// UsbNicIssue is a USB network adapter that came up as a virtual CD-ROM (the
// Realtek driver disk) instead of a network card.
type UsbNicIssue struct {
	Device  string `json:"device"` // sysfs name, e.g. 2-1
	Vendor  string `json:"vendor"`
	Product string `json:"product"`
	Name    string `json:"name"`
}

// DhcpReservation pins a client MAC to one LAN address.
type DhcpReservation struct {
	Name string `json:"name"`
	MAC  string `json:"mac"`
	IP   string `json:"ip"`
}

// LanConfig is the gateway side. Address is the router address with its
// prefix (10.42.0.1/24). The pool is PoolSize addresses starting PoolOffset
// hosts into the subnet.
//
// Wan is the uplink LAN traffic is masqueraded out of ("" = the interface
// holding the default route). DhcpServer picks the engine: "dnsmasq" (also
// answers DNS on the router address when LocalDNS is set, forwarding to DNS)
// or "networkd" (systemd-networkd's built-in server; DNS goes to clients as is).
// Isolated turns internet sharing off: clients reach the server only.
type LanConfig struct {
	Iface    string `json:"iface"`
	Wan      string `json:"wan"`
	Isolated bool   `json:"isolated"` // no internet sharing: no NAT, no forwarding out

	Address      string            `json:"address"`
	Dhcp         bool              `json:"dhcp"`
	DhcpServer   string            `json:"dhcpServer"`
	LocalDNS     bool              `json:"localDns"`
	PoolOffset   int               `json:"poolOffset"`
	PoolSize     int               `json:"poolSize"`
	DNS          []string          `json:"dns"`
	Reservations []DhcpReservation `json:"reservations"`
	// LeaseMinutes is how long a DHCP lease lasts; clients renew at half of
	// it, so a new fixed address reaches a device within that half. 0: 720
	// (12 h).
	LeaseMinutes int `json:"leaseMinutes,omitempty"`
	// DNSContainer names the container the router asks instead of fixed
	// servers: DNS then holds what is asked right now, its address or, while
	// it does not answer (DNSOnBackup), the DNSBackup servers. Cortex writes
	// DNS and DNSOnBackup.
	DNSContainer string   `json:"dnsContainer,omitempty"`
	DNSBackup    []string `json:"dnsBackup,omitempty"`
	DNSOnBackup  bool     `json:"dnsOnBackup,omitempty"`
}

// DnsServers are the DNS servers found on this machine.
type DnsServers struct {
	Servers []DnsServer `json:"servers"`
}

// DnsServer is one of them: a container, or a program on the host. Problem
// says why it cannot be the LAN's upstream ("" = it answers).
type DnsServer struct {
	Name      string `json:"name"`
	Container bool   `json:"container"`
	Address   string `json:"address"`
	Problem   string `json:"problem"`
}

// ViaWan is VpnPolicy.Vpn of a device kept on the WAN while the rest of the
// LAN goes through a VPN.
const ViaWan = "wan"

// VpnPolicy gives one LAN device a route of its own, whatever the rest of the
// LAN does. Address is an IPv4 on the LAN; Vpn is a VPN's id or ViaWan. While
// that VPN is off the device follows the LAN.
type VpnPolicy struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Vpn     string `json:"vpn"`
}

// VpnInfo is one VPN as the page shows it; the private key never leaves the
// server.
//
// Backend is "wireguard" (a tunnel Cortex runs itself from a pasted config)
// or "container" (a container that holds the tunnel, routed to over its
// Docker network). Exclusive: it cannot be on together with another VPN (a
// WireGuard config, or a container on the host's network).
type VpnInfo struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Backend    string            `json:"backend"`
	Container  *VpnContainerInfo `json:"container,omitempty"`
	Exclusive  bool              `json:"exclusive"`
	Enabled    bool              `json:"enabled"`
	KillSwitch bool              `json:"killSwitch"`
	Address    string            `json:"address"`
	Endpoint   string            `json:"endpoint"`
	PublicKey  string            `json:"publicKey"`
	LinkUp     bool              `json:"linkUp"`
	RxBytes    uint64            `json:"rxBytes"`
	TxBytes    uint64            `json:"txBytes"`
}

// VpnContainerInfo is the container LAN devices are routed through.
// Networks are the Docker networks it is on; Network is the one used. Host:
// it uses the host's network, so its tunnel is an interface of the server.
// Tunnel is the interface its internet traffic leaves by, "" while it is
// down. ForwardReady means it forwards and masquerades LAN traffic into the
// tunnel. Followers are the running containers that use its network: they
// stop and start with it. PostRules (Gluetun only) is the iptables text that
// makes the forwarding survive a restart.
type VpnContainerInfo struct {
	Name         string   `json:"name"`
	Found        bool     `json:"found"`
	Running      bool     `json:"running"`
	Health       string   `json:"health"`
	Host         bool     `json:"host"`
	Network      string   `json:"network"`
	Networks     []string `json:"networks"`
	Address      string   `json:"address"`
	Bridge       string   `json:"bridge"`
	Tunnel       string   `json:"tunnel"`
	ForwardReady bool     `json:"forwardReady"`
	Followers    []string `json:"followers"`
	PostRules    string   `json:"postRules"`
}

// VpnContainer is a container a new VPN can use.
type VpnContainer struct {
	Name     string   `json:"name"`
	Image    string   `json:"image"`
	Running  bool     `json:"running"`
	Host     bool     `json:"host"`
	Networks []string `json:"networks"`
}

// GatewayClient is a device on the LAN: from a DHCP lease, a reservation or
// the neighbour table. Via is "vpn" when its internet traffic goes through a
// VPN (Vpn is which), by its own route or the whole LAN's, else "wan".
// UpBps (bytes/s the device sends) and DownBps (bytes/s it receives) are its
// traffic forwarded through the router, from Cortex's nftables counters; 0
// when unknown.
type GatewayClient struct {
	IP        string `json:"ip"`
	MAC       string `json:"mac"`
	Hostname  string `json:"hostname"`
	Lease     bool   `json:"lease"`
	Reserved  bool   `json:"reserved"`
	Reachable bool   `json:"reachable"`
	Via       string `json:"via"`
	Vpn       string `json:"vpn,omitempty"`
	// CurrentIP: a fixed address (IP) the device has not taken yet: it
	// still holds this one, until its next renewal. Empty: none pending.
	CurrentIP string `json:"currentIp,omitempty"`
	// RenewAt is when the device renews its lease on CurrentIP and moves to
	// IP (RFC 3339); empty when unknown.
	RenewAt string `json:"renewAt,omitempty"`
	UpBps   int64  `json:"upBps"`
	DownBps int64  `json:"downBps"`
}

// PendingChange is an applied change waiting for confirmation; at Deadline
// (RFC 3339) it is reverted on its own.
type PendingChange struct {
	Summary  string `json:"summary"`
	Deadline string `json:"deadline"`
}

// GatewayData is the Network page.
type GatewayData struct {
	// Router: this node runs the network capability (LAN gateway, DHCP/DNS
	// server, NAT, VPN, policies, auto-heal). Without it the page manages
	// only the host's own interfaces, DHCP leases and .local name.
	Router         bool            `json:"router"`
	Links          []NetLink       `json:"links"`
	HiddenLinks    int             `json:"hiddenLinks"`
	DefaultGateway string          `json:"defaultGateway"`
	WanIface       string          `json:"wanIface"`
	Lan            *LanConfig      `json:"lan"`
	Vpns           []VpnInfo       `json:"vpns"`
	VpnContainers  []VpnContainer  `json:"vpnContainers"`
	LanVpn         string          `json:"lanVpn"` // the VPN the whole LAN goes through; "": the WAN
	Policies       []VpnPolicy     `json:"policies"`
	Clients        []GatewayClient `json:"clients"`
	UsbIssues      []UsbNicIssue   `json:"usbIssues"`
	Pending        *PendingChange  `json:"pending"`
	ForwardRules   bool            `json:"forwardRules"` // LAN accept and NAT rules present (or not needed)
	Dnsmasq        bool            `json:"dnsmasq"`      // the dnsmasq program is installed
	Mdns           MdnsInfo        `json:"mdns"`
	Routing        *GatewayRouting `json:"routing"`    // with a LAN
	DhcpServer     *DhcpServer     `json:"dhcpServer"` // with a dnsmasq LAN
	AutoHeal       AutoHeal        `json:"autoHeal"`
	Warnings       []string        `json:"warnings"`
}

// LanRequest is PUT /api/gateway/lan; a nil Lan turns the gateway off.
type LanRequest struct {
	Lan *LanConfig `json:"lan"`
}

// VpnRequest is PUT /api/gateway/vpn: add a VPN (no ID), change one or
// remove it. Backend "container" names Container and Network ("" picks one);
// "wireguard" takes a pasted wg-quick config, empty keeps the stored one.
// Turning a container VPN on starts its container, off stops it; a VPN that
// cannot run beside another turns the others off.
type VpnRequest struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Backend    string `json:"backend"`
	Container  string `json:"container"`
	Network    string `json:"network"`
	Enabled    bool   `json:"enabled"`
	KillSwitch bool   `json:"killSwitch"`
	WireGuard  string `json:"wireGuard"`
	Remove     bool   `json:"remove"`
}

// PoliciesRequest is PUT /api/gateway/policies: the VPN of the whole LAN ("":
// the WAN) and the devices with a route of their own, the whole list.
type PoliciesRequest struct {
	LanVpn   string      `json:"lanVpn"`
	Policies []VpnPolicy `json:"policies"`
}

// ReservationsRequest is PUT /api/gateway/reservations: the LAN's fixed
// addresses, the whole list.
type ReservationsRequest struct {
	Reservations []DhcpReservation `json:"reservations"`
}

// ForgetClientRequest is POST /api/gateway/clients/forget.
type ForgetClientRequest struct {
	IP string `json:"ip"`
}

// RenameClientRequest is PUT /api/gateway/clients/name: the name a LAN device
// is listed under, by its MAC. An empty one goes back to the device's own.
type RenameClientRequest struct {
	MAC  string `json:"mac"`
	Name string `json:"name"`
}

// UsbSwitchRequest is POST /api/gateway/usb-switch.
type UsbSwitchRequest struct {
	Device string `json:"device"`
}

// IfaceRequest is PUT /api/gateway/iface; a nil Config hands the port back
// to the system's own file.
type IfaceRequest struct {
	Iface  string       `json:"iface"`
	Config *IfaceConfig `json:"config"`
}

// DhcpActionRequest is POST /api/gateway/dhcp. Action is renew (extend the
// current lease) or release (give it back and ask for a new one).
type DhcpActionRequest struct {
	Iface  string `json:"iface"`
	Action string `json:"action"`
}

// MdnsRequest is PUT /api/gateway/mdns.
type MdnsRequest struct {
	Enabled bool   `json:"enabled"`
	Name    string `json:"name"`
}

// GatewayRouting is the LAN's path to the internet, checked live: kernel
// forwarding, the MASQUERADE rule(s) out of the WAN, and the accept rules
// in Docker's DOCKER-USER chain (true when there is no Docker).
type GatewayRouting struct {
	IPForward bool `json:"ipForward"`
	Persisted bool `json:"persisted"` // forwarding is set in sysctl.d for the next boot
	Nat       bool `json:"nat"`
	Forward   bool `json:"forward"`
	Sharing   bool `json:"sharing"` // the LAN shares the internet (not isolated)
}

// DhcpServer is Cortex's dnsmasq unit. State is systemd's (active, failed,
// inactive, activating). Error is its last error line when not active.
// Conflict names another DNS/DHCP server (the dnsmasq package's own
// dnsmasq.service) that holds or will take its ports.
type DhcpServer struct {
	Unit     string `json:"unit"`
	State    string `json:"state"`
	Error    string `json:"error"`
	Conflict string `json:"conflict"`
	Leases   int    `json:"leases"`
}

// DnsmasqActionRequest is POST /api/gateway/dnsmasq. Action is restart
// (Cortex's unit) or take-over (stop, disable and mask dnsmasq.service, then
// start Cortex's unit).
type DnsmasqActionRequest struct {
	Action string `json:"action"`
}

// AutoHeal is the minute loop that puts the gateway back the way Cortex set
// it up: its own files, its DHCP server (taking port 53 back from the
// dnsmasq package's service), the LAN address, a DNS setting that points at
// the router itself, and the hostname line sudo needs. Events are the most
// recent repairs, newest first.
type AutoHeal struct {
	Enabled bool        `json:"enabled"`
	Events  []HealEvent `json:"events"`
}

// HealEvent is one repair. At is RFC 3339; Ok is false when it failed.
type HealEvent struct {
	At     string `json:"at"`
	Action string `json:"action"`
	Ok     bool   `json:"ok"`
}

// AutoHealRequest is PUT /api/gateway/autoheal.
type AutoHealRequest struct {
	Enabled bool `json:"enabled"`
}
