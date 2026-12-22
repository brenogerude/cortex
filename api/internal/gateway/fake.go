// internal/gateway/fake.go - FakeHost answers the ip, networkctl, iptables,
// systemctl, docker and usb_modeswitch calls the gateway makes, from the files
// Cortex writes,
// so the Network page works on a Mac (SYSTEM_MOCK=1) and in tests. It starts
// with the server's real shape: end1 as the WAN, Docker bridges, and a Realtek
// USB adapter stuck in its driver-CD mode. It also keeps Cortex's nftables
// traffic table and answers its counters (nft).
package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"cortex/api/lib/netcfg"
)

// FakeUsbNIC is the interface name the fake adapter gets once switched.
const FakeUsbNIC = "enx020000000006"

// FakeBox is a container of the fake host. Networks maps each Docker network
// to its address there while it runs. Tunnel is the interface its traffic
// leaves by once it runs; "" has none. NoIptables: its image ships none.
type FakeBox struct {
	ID, Image  string
	Pid        int
	Running    bool
	Mode       string // HostConfig.NetworkMode
	Networks   map[string]string
	Tunnel     string
	NoIptables bool
	Breaks     bool // stops right after it starts
}

// fakeNets are the fake's Docker networks: gateway and bridge number.
var fakeNets = map[string]struct{ gw, id string }{
	"proxy": {"172.18.0.1", "0000000000010000"}, "vpn": {"172.20.0.1", "0000000000020000"},
}

// fakeBoxes has a running Gluetun on the server's two networks with a
// container on its network, like the real one, and stopped VPN containers of
// other kinds: a plain WireGuard one, and one on the host's network.
func fakeBoxes() map[string]*FakeBox {
	return map[string]*FakeBox{
		"nginx":        {ID: "aa01", Image: "nginx:stable-alpine", Pid: 101, Running: true, Mode: "proxy", Networks: map[string]string{"proxy": "172.18.0.9"}},
		"gluetun":      {ID: "aa02", Image: "qmcgaw/gluetun:latest", Pid: 102, Running: true, Mode: "vpn", Networks: map[string]string{"proxy": "172.18.0.10", "vpn": "172.20.0.2"}, Tunnel: "tun0"},
		"transmission": {ID: "aa03", Image: "linuxserver/transmission", Pid: 103, Running: true, Mode: "container:aa02"},
		"wg-office":    {ID: "aa04", Image: "linuxserver/wireguard:latest", Pid: 104, Mode: "vpn", Networks: map[string]string{"vpn": "172.20.0.4"}, Tunnel: "wg0", NoIptables: true},
		"vpn-host":     {ID: "aa05", Image: "dperson/openvpn-client", Pid: 105, Mode: "host", Networks: map[string]string{"host": ""}, Tunnel: "tun9"},
	}
}

// box finds a container by name or id.
func (f *FakeHost) box(ref string) (string, *FakeBox) {
	for n, b := range f.Boxes {
		if n == ref || b.ID == ref {
			return n, b
		}
	}
	return "", nil
}

func (f *FakeHost) boxNames() []string {
	names := make([]string, 0, len(f.Boxes))
	for n := range f.Boxes {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// docker answers the container commands of the VPNs.
func (f *FakeHost) docker(argv []string) (string, error) {
	gone := func() (string, error) { return "Error: No such container", fmt.Errorf("exit status 1") }
	cmd := strings.Join(argv, " ")
	switch {
	case strings.HasPrefix(cmd, "docker ps -a "):
		var rows []string
		for _, n := range f.boxNames() {
			b := f.Boxes[n]
			state := "exited"
			if b.Running {
				state = "running"
			}
			nets := make([]string, 0, len(b.Networks))
			for k := range b.Networks {
				nets = append(nets, k)
			}
			sort.Strings(nets)
			rows = append(rows, strings.Join([]string{n, b.Image, state, strings.Join(nets, ",")}, "\t"))
		}
		return strings.Join(rows, "\n"), nil
	case cmd == "docker ps -q --no-trunc":
		var ids []string
		for _, n := range f.boxNames() {
			if f.Boxes[n].Running {
				ids = append(ids, f.Boxes[n].ID)
			}
		}
		return strings.Join(ids, "\n"), nil
	case argv[1] == "start" || argv[1] == "stop":
		for _, ref := range argv[2:] {
			n, b := f.box(ref)
			if b == nil {
				return gone()
			}
			b.Running = argv[1] == "start" && !b.Breaks
			for k := range f.chains { // its firewall goes with it
				if strings.HasPrefix(k, n+"-") {
					delete(f.chains, k)
				}
			}
		}
		return "", nil
	case strings.HasPrefix(cmd, "docker inspect --type container --format {{json .}} "):
		_, b := f.box(argv[len(argv)-1])
		if b == nil {
			return gone()
		}
		nets := map[string]any{}
		for k, ip := range b.Networks {
			m := map[string]any{"IPAddress": "", "Gateway": "", "NetworkID": fakeNets[k].id}
			if b.Running && ip != "" {
				m["IPAddress"], m["Gateway"] = ip, fakeNets[k].gw
			}
			nets[k] = m
		}
		st := map[string]any{"Running": b.Running, "Pid": 0}
		if b.Running {
			st["Pid"] = b.Pid
			if strings.Contains(b.Image, "gluetun") {
				st["Health"] = map[string]any{"Status": "healthy"}
			}
		}
		out, _ := json.Marshal(map[string]any{"Id": b.ID, "Config": map[string]any{"Image": b.Image}, "State": st,
			"HostConfig": map[string]any{"NetworkMode": b.Mode}, "NetworkSettings": map[string]any{"Networks": nets}})
		return string(out), nil
	case strings.HasPrefix(cmd, "docker inspect --format {{.Name}}\t{{.HostConfig.NetworkMode}} "):
		var rows []string
		for _, ref := range argv[4:] {
			n, b := f.box(ref)
			if b == nil {
				return gone()
			}
			rows = append(rows, "/"+n+"\t"+b.Mode)
		}
		return strings.Join(rows, "\n"), nil
	case strings.HasPrefix(cmd, "docker network inspect --format {{json .}} "):
		n, ok := fakeNets[argv[len(argv)-1]]
		if !ok {
			return "Error: No such network", fmt.Errorf("exit status 1")
		}
		return fmt.Sprintf(`{"Id":"%s0000000000000000","Driver":"bridge","Options":{}}`, n.id), nil
	case strings.HasPrefix(cmd, "docker exec -u 0 ") && len(argv) > 6 && argv[5] == "iptables":
		n, b := f.box(argv[4])
		if b == nil || !b.Running || b.NoIptables {
			return "OCI runtime exec failed: exec: \"iptables\": executable file not found in $PATH", fmt.Errorf("exit status 127")
		}
		return f.boxChain(n, argv[6:])
	}
	return "unexpected command", fmt.Errorf("fake host: unexpected %q", cmd)
}

func (f *FakeHost) boxChain(name string, rest []string) (string, error) {
	table := "filter"
	if rest[0] == "-t" {
		table, rest = rest[1], rest[2:]
	}
	if rest[0] == "-S" {
		return "-P FORWARD DROP", nil
	}
	if rest[0] == "-I" { // at the top when no place is given
		rest = append([]string{"-I", rest[1], "1"}, rest[2:]...)
	}
	return f.chain(name+"-"+table, rest)
}

// inNet answers nsenter -t <pid> -n <command>.
func (f *FakeHost) inNet(argv []string) (string, error) {
	for n, b := range f.Boxes {
		if !b.Running || fmt.Sprint(b.Pid) != argv[2] {
			continue
		}
		if argv[4] == "iptables" {
			return f.boxChain(n, argv[5:])
		}
		dev := b.Tunnel
		if dev == "" {
			dev = "eth0"
		}
		return fmt.Sprintf(`[{"dst":"1.1.1.1","dev":%q}]`, dev), nil
	}
	return "nsenter: cannot open /proc/" + argv[2] + "/ns/net: No such file or directory", fmt.Errorf("exit status 1")
}

// FakeHost is a scripted network host.
type FakeHost struct {
	mu      sync.Mutex
	netDir  string
	usbDir  string
	fw      []string            // DOCKER-USER rule specs
	chains  map[string][]string // "table chain" -> rule specs (nat POSTROUTING, the containers')
	routes  map[string]string   // table -> default route
	units   map[string]bool     // active units
	enabled map[string]bool     // enabled units (dnsmasq.service from the package)
	Journal map[string]string   // unit -> its journal text
	Fwd     string              // file standing in for /proc/sys/net/ipv4/ip_forward
	Flushed map[string]bool     // ports whose address was flushed by hand
	Boxes   map[string]*FakeBox // the containers, by name
	Rules   []string            // `ip -j rule` entries besides the kernel's own
	DNS     FakeDNS             // the AdGuard container
	leases  map[string]string   // port -> DHCP client address
	leaseAt map[string]time.Duration
	boot    time.Time
	Calls   [][]string
	Fail    map[string]error // argv prefix -> error
	// made lists the user chains created with -N (CORTEX-FW); Hits counts
	// the packets a firewall rule id matched (shown by -v -S).
	made   map[string]bool
	Hits   map[string]int64
	static map[string]string // Cortex's static routes: dst -> argv tail
	// Neigh replaces the LAN's neighbour table: host number -> "mac state"
	// (nil = two default devices). neighGone holds addresses deleted with
	// `ip neigh del`.
	Neigh     map[int]string
	neighGone map[string]bool
	// acct is the subnet Cortex's traffic table counts ("" = no table);
	// acctGone holds the addresses whose counters were deleted. Traffic
	// replaces the counters: host number -> sent and received bytes (nil =
	// the neighbours, odd host numbers busy and even ones idle).
	acct     string
	acctGone map[string]bool
	Traffic  map[int][2]uint64
}

// FakeDNS is the AdGuard container: whether it runs, its address, whether it
// is Mute (answers nothing) and whether it asks this router (Loops).
type FakeDNS struct {
	Running, Mute, Loops bool
	IP                   string
}

// SetDNS changes the AdGuard container.
func (f *FakeHost) SetDNS(d FakeDNS) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.DNS = d
}

// LookupDNS implements Deps.LookupDNS: AdGuard knows no name but, when it
// loops, the router's own.
func (f *FakeHost) LookupDNS(_ context.Context, server, name string) ([]netip.Addr, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.DNS.Running || f.DNS.Mute || server != f.DNS.IP {
		return nil, &net.DNSError{Err: "i/o timeout", Name: name, Server: server, IsTimeout: true}
	}
	if f.DNS.Loops && strings.HasSuffix(name, netcfg.LoopZone) {
		return []netip.Addr{netcfg.LoopAnswer}, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, Server: server, IsNotFound: true}
}

// NewFakeHost seeds the USB sysfs mirror under usbDir, links the adapter's
// interface to it under sysNet (/sys/class/net) and reads Cortex's files
// from netDir. withNIC starts with the adapter already switched.
func NewFakeHost(netDir, usbDir, sysNet string, withNIC bool) *FakeHost {
	_ = os.MkdirAll(netDir, 0o755)
	dev := filepath.Join(usbDir, "2-1")
	_ = os.MkdirAll(filepath.Join(dev, "2-1:1.0"), 0o755)
	pid := "8151"
	if withNIC {
		pid = "8153"
	}
	for f, v := range map[string]string{"idVendor": "0bda", "idProduct": pid, "busnum": "2", "devnum": "5",
		"manufacturer": "Realtek", "product": "USB 10/100/1000 LAN", "speed": "5000", "version": " 3.00"} {
		_ = os.WriteFile(filepath.Join(dev, f), []byte(v+"\n"), 0o644)
	}
	nic := filepath.Join(sysNet, FakeUsbNIC)
	_ = os.MkdirAll(nic, 0o755)
	if _, err := os.Lstat(filepath.Join(nic, "device")); err != nil {
		_ = os.Symlink(filepath.Join(dev, "2-1:1.0"), filepath.Join(nic, "device"))
	}
	f := &FakeHost{netDir: netDir, usbDir: usbDir, Fail: map[string]error{}, chains: map[string][]string{},
		routes: map[string]string{}, units: map[string]bool{}, enabled: map[string]bool{}, Journal: map[string]string{}, Flushed: map[string]bool{}, Boxes: fakeBoxes(), DNS: FakeDNS{Running: true, IP: "172.18.0.53"},
		leases: map[string]string{}, leaseAt: map[string]time.Duration{}, boot: time.Now().Add(-time.Hour),
		made: map[string]bool{}, Hits: map[string]int64{}, static: map[string]string{}}
	// Ubuntu-like default: netplan's systemd-networkd runs.
	f.units[networkdUnit], f.enabled[networkdUnit], f.enabled[waitOnlineUnit] = true, true, true
	return f
}

// UseIfupdown makes the fake a Debian host: systemd-networkd installed but
// stopped and disabled, wait-online enabled or not.
func (f *FakeHost) UseIfupdown(waitOnline bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.units, networkdUnit)
	delete(f.enabled, networkdUnit)
	f.enabled[waitOnlineUnit] = waitOnline
}

// Uptime is the fake's CLOCK_BOOTTIME: booted an hour before NewFakeHost.
func (f *FakeHost) Uptime() (time.Duration, bool) { return time.Since(f.boot), true }

// Lease is the DHCP address a port holds in the fake.
func (f *FakeHost) Lease(name string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.leases[name]
}

var (
	dhcpLine = regexp.MustCompile(`(?m)^DHCP=ipv4$`)
	dnsLine  = regexp.MustCompile(`(?m)^DNS=(.+)$`)
	gwLine   = regexp.MustCompile(`(?m)^Gateway=(\S+)$`)
)

// fakePort is what a port's own file (05-cortex-if-*) says, if any.
type fakePort struct {
	file, mode, addr, gw string
	dns                  []string
}

func (f *FakeHost) port(name string) fakePort {
	t := f.file(netcfg.IfaceFile(name))
	if t == "" {
		return fakePort{}
	}
	p := fakePort{file: filepath.Join(netcfg.Dir, filepath.Base(netcfg.IfaceFile(name))), mode: "static"}
	if dhcpLine.MatchString(t) {
		p.mode = "dhcp"
	}
	if m := addrLine.FindStringSubmatch(t); m != nil {
		p.addr = m[1]
	}
	if m := gwLine.FindStringSubmatch(t); m != nil {
		p.gw = m[1]
	}
	if m := dnsLine.FindStringSubmatch(t); m != nil {
		p.dns = strings.Fields(m[1])
	}
	return p
}

// lease hands out (once) the address a DHCP port gets.
func (f *FakeHost) lease(name string) string {
	if a, ok := f.leases[name]; ok {
		return a
	}
	a := "192.168.1.57/24"
	if name != "end1" {
		a = "192.168.8.23/24"
	}
	f.leases[name] = a
	f.leaseAt[name] = time.Since(f.boot)
	return a
}

// portAddr is the IPv4 a port shows: its own file, else the system's.
func (f *FakeHost) portAddr(name, system string) (string, string) {
	p := f.port(name)
	switch p.mode {
	case "dhcp":
		return f.lease(name), "DHCPv4"
	case "static":
		return p.addr, "static"
	}
	return system, "static"
}

func bytesOf(ip string) []int {
	ip, _, _ = strings.Cut(ip, "/")
	out := []int{}
	for _, part := range strings.Split(ip, ".") {
		var n int
		fmt.Sscan(part, &n)
		out = append(out, n)
	}
	return out
}

// portStatus is the client side of `networkctl status X --json=short`.
func (f *FakeHost) portStatus(st map[string]any, name, system string) {
	p := f.port(name)
	if p.file != "" {
		st["NetworkFile"] = p.file
	}
	addr, src := f.portAddr(name, system)
	if addr == "" {
		return
	}
	ip, bits, _ := strings.Cut(addr, "/")
	var n int
	fmt.Sscan(bits, &n)
	a := map[string]any{"Family": 2, "Address": bytesOf(ip), "PrefixLength": n, "ConfigSource": src}
	dns := []string{"8.8.8.8", "8.8.4.4"}
	gw := "192.168.1.1"
	if name != "end1" {
		dns, gw = nil, ""
	}
	if src == "DHCPv4" {
		at := f.leaseAt[name]
		a["ConfigProvider"] = []int{192, 168, 1, 1}
		a["ValidLifetimeUSec"] = uint64((at + 24*time.Hour) / time.Microsecond)
		st["DHCPv4Client"] = map[string]any{"Lease": map[string]any{
			"LeaseTimestampUSec": uint64(at / time.Microsecond), "Timeout1USec": uint64((at + 12*time.Hour) / time.Microsecond)}}
		dns = []string{"192.168.1.1"}
	} else if p.mode == "static" {
		gw = p.gw
	}
	if len(p.dns) > 0 {
		dns = p.dns
	}
	st["Addresses"] = []map[string]any{a}
	if gw != "" {
		st["Routes"] = []map[string]any{{"Family": 2, "DestinationPrefixLength": 0, "Gateway": bytesOf(gw), "Table": 254}}
	}
	ds := []map[string]any{}
	for _, d := range dns {
		ds = append(ds, map[string]any{"Family": 2, "Address": bytesOf(d)})
	}
	st["DNS"] = ds
}

func (f *FakeHost) nicPresent() bool {
	b, _ := os.ReadFile(filepath.Join(f.usbDir, "2-1", "idProduct"))
	return strings.TrimSpace(string(b)) == "8153"
}

var addrLine = regexp.MustCompile(`(?m)^Address=(\S+)$`)
var matchLine = regexp.MustCompile(`(?m)^Name=(\S+)$`)

func (f *FakeHost) file(name string) string {
	b, _ := os.ReadFile(filepath.Join(f.netDir, filepath.Base(name)))
	return string(b)
}

// lan returns the LAN iface and router address from Cortex's file.
func (f *FakeHost) lan() (string, string) {
	t := f.file(netcfg.LANFile())
	m, a := matchLine.FindStringSubmatch(t), addrLine.FindStringSubmatch(t)
	if m == nil || a == nil {
		return "", ""
	}
	return m[1], a[1]
}

func addrJSON(name, mac, bus, kind string, up bool, addrs ...string) map[string]any {
	flags := []string{"BROADCAST", "MULTICAST"}
	state := "DOWN"
	if up {
		flags = append(flags, "UP", "LOWER_UP")
		state = "UP"
	}
	ai := []map[string]any{}
	for _, a := range addrs {
		ip, bits, _ := strings.Cut(a, "/")
		var n int
		fmt.Sscan(bits, &n)
		ai = append(ai, map[string]any{"family": "inet", "local": ip, "prefixlen": n})
	}
	m := map[string]any{"ifname": name, "flags": flags, "operstate": state, "link_type": "ether", "address": mac, "addr_info": ai}
	if bus != "" {
		m["parentbus"] = bus
	}
	if kind != "" {
		m["linkinfo"] = map[string]any{"info_kind": kind}
	}
	return m
}

// Run implements Deps.Run.
func (f *FakeHost) Run(_ context.Context, argv []string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, argv)
	cmd := strings.Join(argv, " ")
	for prefix, err := range f.Fail {
		if strings.HasPrefix(cmd, prefix) {
			return "failed: " + prefix, err
		}
	}
	lanIf, lanAddr := f.lan()
	vpn := f.file(netcfg.VPNNetdevFile()) != ""
	switch {
	case cmd == "ip -j -d addr show":
		links := []map[string]any{
			{"ifname": "lo", "flags": []string{"LOOPBACK", "UP", "LOWER_UP"}, "operstate": "UNKNOWN", "link_type": "loopback", "addr_info": []any{}},
			addrJSON("end1", "02:00:00:00:00:01", "platform", "", true, func() string { a, _ := f.portAddr("end1", "192.168.1.100/24"); return a }()),
			addrJSON("docker0", "02:00:00:00:00:02", "", "bridge", true, "172.17.0.1/16"),
			addrJSON("br-000000000001", "02:00:00:00:00:03", "", "bridge", true, "172.18.0.1/16"),
			addrJSON("br-000000000002", "02:00:00:00:00:04", "", "bridge", true, "172.20.0.1/16"),
			addrJSON("veth0000001", "02:00:00:00:00:05", "", "veth", true),
		}
		if f.nicPresent() {
			var addrs []string
			if lanIf == FakeUsbNIC && lanAddr != "" && !f.Flushed[FakeUsbNIC] {
				addrs = append(addrs, lanAddr)
			} else if a, _ := f.portAddr(FakeUsbNIC, ""); a != "" {
				addrs = append(addrs, a)
			}
			links = append(links, addrJSON(FakeUsbNIC, "02:00:00:00:00:06", "usb", "", true, addrs...))
		}
		for _, n := range f.boxNames() {
			if b := f.Boxes[n]; b.Running && b.Mode == "host" {
				links = append(links, addrJSON(b.Tunnel, "", "", "tun", true, "10.8.0.6/24"))
			}
		}
		if vpn {
			a := addrLine.FindStringSubmatch(f.file(netcfg.VPNNetworkFile()))
			var addrs []string
			if a != nil {
				addrs = append(addrs, a[1])
			}
			links = append(links, addrJSON(netcfg.VPNIface, "", "", "wireguard", true, addrs...))
		}
		b, _ := json.Marshal(links)
		return string(b), nil
	case cmd == "ip -j route show default":
		gw, proto := "192.168.1.1", "static"
		if p := f.port("end1"); p.mode == "dhcp" {
			proto = "dhcp"
		} else if p.mode == "static" {
			gw = p.gw
		}
		return fmt.Sprintf(`[{"dst":"default","gateway":"%s","dev":"end1","protocol":"%s","flags":[]}]`, gw, proto), nil
	case strings.HasPrefix(cmd, "networkctl status "):
		name := argv[2]
		st := map[string]any{"Name": name}
		switch {
		case name == "end1":
			st["NetworkFile"] = "/run/systemd/network/10-netplan-end1.network"
			f.portStatus(st, name, "192.168.1.100/24")
		case name == FakeUsbNIC && lanIf != FakeUsbNIC:
			f.portStatus(st, name, "")
		case name == lanIf:
			st["NetworkFile"] = filepath.Join(netcfg.Dir, filepath.Base(netcfg.LANFile()))
			if strings.Contains(f.file(netcfg.LANFile()), "DHCPServer=yes") {
				base := strings.Split(strings.Split(lanAddr, "/")[0], ".")
				var a, b, c int
				fmt.Sscan(base[0], &a)
				fmt.Sscan(base[1], &b)
				fmt.Sscan(base[2], &c)
				st["DHCPServer"] = map[string]any{"Leases": []map[string]any{
					{"ClientId": []int{1, 0x02, 0x00, 0x00, 0x00, 0x00, 0x07}, "Address": []int{a, b, c, 101}, "Hostname": "pixel-8", "ExpirationUSec": 1},
					{"ClientId": []int{1, 0x6c, 0x15, 0xdb, 0x4a, 0x3f, 0xda}, "Address": []int{a, b, c, 102}, "Hostname": "living-room-tv", "ExpirationUSec": 1},
				}}
			}
		}
		b, _ := json.Marshal(st)
		return string(b), nil
	case cmd == "ip -j -s link show "+netcfg.VPNIface:
		if !vpn {
			return "Device \"cortex-vpn\" does not exist.", fmt.Errorf("exit status 1")
		}
		return `[{"ifname":"cortex-vpn","flags":["POINTOPOINT","NOARP","UP","LOWER_UP"],"stats64":{"rx":{"bytes":48213504},"tx":{"bytes":9120768}}}]`, nil
	case strings.HasPrefix(cmd, "ip -j -s neigh show dev "):
		if argv[6] != lanIf || lanAddr == "" {
			return "[]", nil
		}
		base := strings.Join(strings.Split(strings.Split(lanAddr, "/")[0], ".")[:3], ".")
		neigh := f.neighbors()
		hosts := make([]int, 0, len(neigh))
		for h := range neigh {
			hosts = append(hosts, h)
		}
		sort.Ints(hosts)
		var rows []string
		for _, h := range hosts {
			ip := fmt.Sprintf("%s.%d", base, h)
			if f.neighGone[ip] {
				continue
			}
			mac, state, _ := strings.Cut(neigh[h], " ")
			state, quiet, timed := strings.Cut(state, " ")
			if timed {
				quiet = `,"confirmed":` + quiet
			}
			rows = append(rows, fmt.Sprintf(`{"dst":%q,"lladdr":%q,"state":[%q]%s}`, ip, mac, state, quiet))
		}
		return "[" + strings.Join(rows, ",") + "]", nil
	case len(argv) >= 2 && argv[0] == "nft":
		return f.nft(argv[1:])
	case strings.HasPrefix(cmd, "ip neigh del "):
		if f.neighGone == nil {
			f.neighGone = map[string]bool{}
		}
		f.neighGone[argv[3]] = true
		return "", nil
	case strings.HasPrefix(cmd, "systemctl stop "):
		delete(f.units, argv[2])
		return "", nil
	case strings.HasPrefix(cmd, "systemctl start "):
		f.units[argv[2]] = true
		return "", nil
	case cmd == "iptables --version":
		return "iptables v1.8.11 (nf_tables)", nil
	case cmd == "iptables -S DOCKER-USER":
		lines := []string{"-N DOCKER-USER"}
		for _, r := range f.fw {
			lines = append(lines, "-A DOCKER-USER "+r)
		}
		return strings.Join(lines, "\n"), nil
	case strings.HasPrefix(cmd, "iptables -C DOCKER-USER "):
		spec := strings.Join(argv[3:], " ")
		for _, r := range f.fw {
			if r == spec {
				return "", nil
			}
		}
		return "iptables: Bad rule (does a matching rule exist in that chain?).", fmt.Errorf("exit status 1")
	case strings.HasPrefix(cmd, "iptables -I DOCKER-USER 1 "):
		f.fw = append([]string{strings.Join(argv[4:], " ")}, f.fw...)
		return "", nil
	case strings.HasPrefix(cmd, "iptables -D DOCKER-USER "):
		spec := strings.Join(argv[3:], " ")
		for i, r := range f.fw {
			if r == spec {
				f.fw = append(f.fw[:i], f.fw[i+1:]...)
				return "", nil
			}
		}
		return "iptables: Bad rule", fmt.Errorf("exit status 1")
	case len(argv) >= 4 && argv[0] == "iptables" && argv[1] == "-t":
		return f.chain(argv[2], argv[3:])
	case argv[0] == "nsenter":
		return f.inNet(argv)
	case cmd == "ip -j route get 1.1.1.1":
		return `[{"dst":"1.1.1.1","gateway":"192.168.1.1","dev":"end1"}]`, nil
	case strings.HasPrefix(cmd, "ip -j route show table "):
		r := f.routes[argv[5]]
		if r == "" {
			return "", nil
		}
		w := strings.Fields(r)
		m := map[string]any{"dst": "default"}
		for i := 1; i+1 < len(w); i += 2 {
			m[map[string]string{"via": "gateway", "dev": "dev"}[w[i]]] = w[i+1]
		}
		b, _ := json.Marshal([]any{m})
		return string(b), nil
	case cmd == "ip -j route show proto "+netcfg.RouteProto:
		var rs []string
		for dst, tail := range f.static {
			w := strings.Fields(tail)
			dev := ""
			for i := 0; i+1 < len(w); i++ {
				if w[i] == "dev" {
					dev = w[i+1]
				}
			}
			rs = append(rs, fmt.Sprintf(`{"dst":%q,"gateway":%q,"dev":%q,"protocol":"200"}`, strings.TrimSuffix(dst, "/32"), w[2], dev))
		}
		sort.Strings(rs)
		return "[" + strings.Join(rs, ",") + "]", nil
	case strings.HasPrefix(cmd, "ip route replace ") && strings.HasSuffix(cmd, " proto "+netcfg.RouteProto):
		f.static[argv[3]] = strings.Join(argv[3:], " ")
		return "", nil
	case strings.HasPrefix(cmd, "ip route del ") && strings.HasSuffix(cmd, " proto "+netcfg.RouteProto):
		if _, ok := f.static[argv[3]]; !ok {
			return "RTNETLINK answers: No such process", fmt.Errorf("exit status 2")
		}
		delete(f.static, argv[3])
		return "", nil
	case strings.HasPrefix(cmd, "docker ps --filter expose=53/udp "):
		if !f.DNS.Running {
			return "", nil
		}
		return "adguard", nil
	case cmd == "docker inspect --type container --format {{json .}} adguard":
		return fmt.Sprintf(`{"State":{"Running":%v},"NetworkSettings":{"Networks":{"dns":{"IPAddress":%q}},`+
			`"Ports":{"53/udp":[{"HostIp":"192.168.1.100","HostPort":"53"}]}}}`, f.DNS.Running, f.DNS.IP), nil
	case argv[0] == "docker":
		return f.docker(argv)
	case strings.HasPrefix(cmd, "ip route replace default "):
		f.routes[argv[len(argv)-1]] = strings.Join(argv[3:len(argv)-2], " ")
		return "", nil
	case strings.HasPrefix(cmd, "ip route del default "):
		delete(f.routes, argv[len(argv)-1])
		return "", nil
	case strings.HasPrefix(cmd, "systemctl enable --now "):
		f.units[argv[3]], f.enabled[argv[3]] = true, true
		if argv[3] == networkdUnit {
			f.enabled[waitOnlineUnit] = true // Also= in the unit
		}
		return "", nil
	case strings.HasPrefix(cmd, "systemctl is-active "):
		if f.units[argv[2]] {
			return "active", nil
		}
		return "inactive", fmt.Errorf("exit status 3")
	case strings.HasPrefix(cmd, "systemctl restart "):
		if argv[2] == netcfg.DnsmasqUnitName && f.units["dnsmasq.service"] {
			f.Journal[argv[2]] += "dnsmasq: failed to create listening socket for port 53: Address already in use\n"
			return "Job for cortex-dnsmasq.service failed because the control process exited with error code.", fmt.Errorf("exit status 1")
		}
		f.units[argv[2]] = true
		return "", nil
	case strings.HasPrefix(cmd, "systemctl is-enabled "):
		if f.enabled[argv[2]] {
			return "enabled", nil
		}
		return "disabled", fmt.Errorf("exit status 1")
	case strings.HasPrefix(cmd, "systemctl mask "):
		delete(f.enabled, argv[2])
		return "Created symlink /etc/systemd/system/" + argv[2] + " -> /dev/null.", nil
	case strings.HasPrefix(cmd, "journalctl -u "):
		return f.Journal[argv[2]], nil
	case cmd == "sysctl -w net.ipv4.ip_forward=1":
		if f.Fwd != "" {
			_ = os.WriteFile(f.Fwd, []byte("1\n"), 0o644)
		}
		return "net.ipv4.ip_forward = 1", nil
	case strings.HasPrefix(cmd, "systemctl disable --now "):
		delete(f.units, argv[3])
		delete(f.enabled, argv[3])
		return "", nil
	case cmd == "systemctl daemon-reload", strings.HasPrefix(cmd, "systemctl enable "):
		return "", nil
	case cmd == "ip -j rule show":
		return "[" + strings.Join(append([]string{`{"priority":0,"src":"all","table":"local"}`, `{"priority":32766,"src":"all","table":"main"}`}, f.Rules...), ",") + "]", nil
	case strings.HasPrefix(cmd, "usb_modeswitch "):
		_ = os.WriteFile(filepath.Join(f.usbDir, "2-1", "idProduct"), []byte("8153\n"), 0o644)
		return "Ok, driver will be attached", nil
	case strings.HasPrefix(cmd, "networkctl renew "):
		if f.port(argv[2]).mode != "dhcp" {
			return "Failed to renew: no DHCP client", fmt.Errorf("exit status 1")
		}
		f.lease(argv[2])
		f.leaseAt[argv[2]] = time.Since(f.boot)
		return "", nil
	case strings.HasPrefix(cmd, "networkctl reconfigure ") && f.port(argv[2]).mode == "dhcp" && f.leases[argv[2]] != "":
		// Released: the router hands out the next free address.
		ip, bits, _ := strings.Cut(f.leases[argv[2]], "/")
		b := bytesOf(ip)
		f.leases[argv[2]] = fmt.Sprintf("%d.%d.%d.%d/%s", b[0], b[1], b[2], b[3]+1, bits)
		f.leaseAt[argv[2]] = time.Since(f.boot)
		return "", nil
	case strings.HasPrefix(cmd, "networkctl reconfigure ") && f.Flushed[argv[2]]:
		delete(f.Flushed, argv[2])
		return "", nil
	case strings.HasPrefix(cmd, "ifdown "), strings.HasPrefix(cmd, "ifup "):
		return "", nil
	case cmd == "networkctl reload", strings.HasPrefix(cmd, "networkctl reconfigure "),
		strings.HasPrefix(cmd, "ip link del "), strings.HasPrefix(cmd, "ip -4 addr flush "),
		strings.HasPrefix(cmd, "ip rule del "):
		return "", nil
	case strings.HasPrefix(cmd, "ip route flush table "):
		delete(f.routes, argv[4])
		return "", nil
	}
	return "unexpected command", fmt.Errorf("fake host: unexpected %q", cmd)
}

// neighbors is the LAN's neighbour table: host number -> "mac state",
// optionally with the seconds since it last answered ("mac STALE 40").
func (f *FakeHost) neighbors() map[int]string {
	if f.Neigh != nil {
		return f.Neigh
	}
	return map[int]string{101: "02:00:00:00:00:07 REACHABLE", 150: "02:00:00:00:00:08 STALE"}
}

var (
	acctSubnetRe = regexp.MustCompile(`ip saddr (\S+) add @up `)
	ipv4Re       = regexp.MustCompile(`\d+\.\d+\.\d+\.\d+`)
)

// nft answers the commands for Cortex's traffic table (inet cortex_acct), in
// the format nftables 1.1 prints.
func (f *FakeHost) nft(args []string) (string, error) {
	const table = "inet cortex_acct"
	absent := func(cmd string) (string, error) {
		return "Error: No such file or directory\n" + cmd, fmt.Errorf("exit status 1")
	}
	cmd := strings.Join(args, " ")
	switch {
	case cmd == "list table "+table:
		if f.acct == "" {
			return absent(cmd)
		}
		return fmt.Sprintf("table %s {\n\tset up {\n\t\ttype ipv4_addr\n\t\tsize 4096\n\t\tflags dynamic\n\t}\n\n"+
			"\tset down {\n\t\ttype ipv4_addr\n\t\tsize 4096\n\t\tflags dynamic\n\t}\n\n"+
			"\tchain forward {\n\t\ttype filter hook forward priority filter + 10; policy accept;\n"+
			"\t\tip saddr %[2]s add @up { ip saddr counter }\n\t\tip daddr %[2]s add @down { ip daddr counter }\n\t}\n}", table, f.acct), nil
	case strings.HasPrefix(cmd, "table "+table+" {}; delete table "+table+"; "):
		m := acctSubnetRe.FindStringSubmatch(cmd)
		if m == nil {
			return "Error: syntax error", fmt.Errorf("exit status 1")
		}
		f.acct, f.acctGone = m[1], nil
		return "", nil
	case cmd == "delete table "+table:
		if f.acct == "" {
			return absent(cmd)
		}
		f.acct, f.acctGone = "", nil
		return "", nil
	case strings.HasPrefix(cmd, "delete element "+table+" "):
		if f.acct == "" {
			return absent(cmd)
		}
		if f.acctGone == nil {
			f.acctGone = map[string]bool{}
		}
		for _, ip := range ipv4Re.FindAllString(cmd, -1) {
			f.acctGone[ip] = true
		}
		return "", nil
	case cmd == "-j list table "+table:
		if f.acct == "" {
			return absent(cmd)
		}
		return f.acctJSON(), nil
	}
	return "Error: syntax error", fmt.Errorf("fake host: unexpected nft %q", cmd)
}

// acctJSON is `nft -j list table inet cortex_acct` with a counter per LAN
// client. Without Traffic, busy clients move a few hundred KB/s in a slow
// wave and idle ones keep their counters still.
func (f *FakeHost) acctJSON() string {
	counters := f.Traffic
	if counters == nil {
		t := time.Since(f.boot).Seconds()
		const w = 2 * math.Pi / 40 // one wave every 40 s
		counters = map[int][2]uint64{}
		for h := range f.neighbors() {
			if h%2 == 0 {
				counters[h] = [2]uint64{uint64(400_000 + 1000*h), uint64(9_000_000 + 1000*h)}
				continue
			}
			rate := float64(20_000 + 200*h)
			sent := rate * (t + 0.5*(1-math.Cos(w*t))/w)
			counters[h] = [2]uint64{uint64(sent), uint64(12 * sent)}
		}
	}
	base := strings.Join(strings.Split(strings.Split(f.acct, "/")[0], ".")[:3], ".")
	hosts := make([]int, 0, len(counters))
	for h := range counters {
		hosts = append(hosts, h)
	}
	sort.Ints(hosts)
	var up, down []string
	for _, h := range hosts {
		ip := fmt.Sprintf("%s.%d", base, h)
		if f.acctGone[ip] {
			continue
		}
		elem := func(bytes uint64) string {
			return fmt.Sprintf(`{"elem":{"val":%q,"counter":{"packets":%d,"bytes":%d}}}`, ip, bytes/1000, bytes)
		}
		up, down = append(up, elem(counters[h][0])), append(down, elem(counters[h][1]))
	}
	set := func(name string, handle int, elems []string) string {
		s := fmt.Sprintf(`{"set":{"family":"inet","name":%q,"table":"cortex_acct","type":"ipv4_addr","handle":%d,"size":4096,"flags":["dynamic"]`, name, handle)
		if len(elems) > 0 {
			s += `,"elem":[` + strings.Join(elems, ",") + "]"
		}
		return s + "}}"
	}
	return `{"nftables":[{"metainfo":{"version":"1.1.3","release_name":"Commodore Bullmoose #4","json_schema_version":1}},` +
		`{"table":{"family":"inet","name":"cortex_acct","handle":2}},` + set("up", 2, up) + "," + set("down", 3, down) + "]}"
}

// chain answers -S/-C/-I/-A/-D on one table's chain.
func (f *FakeHost) chain(table string, args []string) (string, error) {
	if len(args) < 2 {
		return "", fmt.Errorf("fake iptables: %v", args)
	}
	verbose := args[0] == "-v"
	if verbose {
		args = args[1:]
	}
	op, chain := args[0], args[1]
	key := table + " " + chain
	rest := args[2:]
	user := strings.HasPrefix(chain, "CORTEX-")
	if user && !f.made[key] && op != "-N" {
		return "iptables: No chain/target/match by that name.", fmt.Errorf("exit status 1")
	}
	switch op {
	case "-N":
		if f.made[key] {
			return "iptables: Chain already exists.", fmt.Errorf("exit status 1")
		}
		f.made[key], f.chains[key] = true, nil
		return "", nil
	case "-F":
		f.chains[key] = nil
		return "", nil
	case "-X":
		if len(f.chains[key]) > 0 {
			return "iptables: Directory not empty.", fmt.Errorf("exit status 1")
		}
		delete(f.made, key)
		return "", nil
	case "-S":
		lines := []string{"-P " + chain + " ACCEPT"}
		if user {
			lines = []string{"-N " + chain}
		}
		counted := map[string]bool{} // a rule's hits sit on its first spec
		for _, r := range f.chains[key] {
			line := "-A " + chain + " " + r
			if verbose {
				id, n := netcfg.FwRuleID(strings.Fields(r)), int64(0)
				if !counted[id] {
					counted[id], n = true, f.Hits[id]
				}
				line = strings.Replace(line, " -j ", fmt.Sprintf(" -c %d 0 -j ", n), 1)
			}
			lines = append(lines, line)
		}
		return strings.Join(lines, "\n"), nil
	case "-I":
		rest = rest[1:] // position
		f.chains[key] = append([]string{strings.Join(rest, " ")}, f.chains[key]...)
		return "", nil
	case "-A":
		f.chains[key] = append(f.chains[key], strings.Join(rest, " "))
		return "", nil
	}
	spec := strings.Join(rest, " ")
	for i, r := range f.chains[key] {
		if r == spec {
			if op == "-D" {
				f.chains[key] = append(f.chains[key][:i], f.chains[key][i+1:]...)
			}
			return "", nil
		}
	}
	return "iptables: Bad rule (does a matching rule exist in that chain?).", fmt.Errorf("exit status 1")
}

// Chain returns a table's chain as "table chain" rule specs; a
// container's tables are "<name>-filter" and "<name>-nat".
func (f *FakeHost) Chain(table, chain string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.chains[table+" "+chain]...)
}

// Route is the default route the fake holds in a table.
func (f *FakeHost) Route(table string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.routes[table]
}

// UnitActive says whether the fake runs a unit.
func (f *FakeHost) UnitActive(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.units[name]
}

// RunDistroDnsmasq starts the dnsmasq package's own service in the fake
// (enabled and holding port 53) and stops Cortex's, like `killall dnsmasq`
// followed by `apt install dnsmasq` did on the server.
func (f *FakeHost) RunDistroDnsmasq() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.units["dnsmasq.service"], f.enabled["dnsmasq.service"] = true, true
	delete(f.units, netcfg.DnsmasqUnitName)
}

// ForwardRules returns the DOCKER-USER specs the fake holds.
func (f *FakeHost) ForwardRules() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.fw...)
}

// fakeAvahiConf is the [server] part of Ubuntu 24.04's avahi-daemon.conf.
const fakeAvahiConf = `[server]
#host-name=foo
#domain-name=local
#browse-domains=0pointer.de, zeroconf.org
use-ipv4=yes
use-ipv6=yes
#allow-interfaces=eth0
#deny-interfaces=eth1
ratelimit-interval-usec=1000000
ratelimit-burst=1000

[wide-area]
enable-wide-area=yes

[publish]
#publish-addresses=yes
`

// SeedAvahiConf writes the stock avahi config under dir once and returns
// its path.
func SeedAvahiConf(dir string) string {
	p := filepath.Join(dir, "avahi-daemon.conf")
	if _, err := os.Stat(p); err != nil {
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(p, []byte(fakeAvahiConf), 0o644)
	}
	return p
}
