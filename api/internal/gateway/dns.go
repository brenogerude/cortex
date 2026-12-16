// internal/gateway/dns.go - the LAN's upstream DNS when it is a container
// (AdGuard Home, Pi-hole) instead of fixed addresses. The container is stored
// by name: its Docker address changes when it is made again, so every minute
// FollowDNS looks the address up, asks it for a name and puts what works in
// the LAN's DNS: the container, or the backup servers while it does not
// answer. The two are never given to dnsmasq together: it would also send
// queries to the backup while the container is fine, past its filters.
//
// A container that itself asks this router would send every query around in
// circles. dnsmasq answers names under netcfg.LoopZone with an address nobody
// else gives, so a container that knows one asks us (dnsProblem).
package gateway

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/netcfg"
)

const (
	dnsWait  = 2 * time.Second
	dnsTries = 3
)

var containerName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

// lookupDNS asks one server for a name's IPv4 addresses.
func lookupDNS(ctx context.Context, server, name string) ([]netip.Addr, error) {
	r := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, net.JoinHostPort(server, "53"))
	}}
	return r.LookupNetIP(ctx, "ip4", name+".")
}

func randomLabel() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "cortex-" + hex.EncodeToString(b)
}

// dnsProblem says why server is no use as the LAN's upstream, or "". The name
// asked for is new each time, so a cached answer does not hide a server whose
// own upstream is gone; "no such name" is an answer.
func (s *Service) dnsProblem(ctx context.Context, server string) string {
	ask := func(name string) ([]netip.Addr, error) {
		c, cancel := context.WithTimeout(ctx, dnsWait)
		defer cancel()
		return s.d.LookupDNS(c, server, name)
	}
	ok := false
	for i := 0; i < dnsTries && !ok && ctx.Err() == nil; i++ {
		_, err := ask(randomLabel() + ".example.com")
		var de *net.DNSError
		ok = err == nil || errors.As(err, &de) && de.IsNotFound
	}
	if got, _ := ask(randomLabel() + "." + netcfg.LoopZone); slices.Contains(got, netcfg.LoopAnswer) {
		return "asks this router for names, which would send every query around in circles; give it another upstream"
	}
	if !ok {
		return "does not answer DNS"
	}
	return ""
}

type dnsContainer struct {
	State struct {
		Running bool
	}
	NetworkSettings struct {
		Networks map[string]struct {
			IPAddress string
		}
		Ports map[string][]struct {
			HostIP   string `json:"HostIp"`
			HostPort string
		}
	}
}

// addresses are the container's own, in the order of its networks' names.
func (c dnsContainer) addresses() []string {
	var nets, out []string
	for n := range c.NetworkSettings.Networks {
		nets = append(nets, n)
	}
	sort.Strings(nets)
	for _, n := range nets {
		if a := c.NetworkSettings.Networks[n].IPAddress; a != "" {
			out = append(out, a)
		}
	}
	return out
}

func (s *Service) inspectDNS(ctx context.Context, name string) (dnsContainer, error) {
	var c dnsContainer
	if !containerName.MatchString(name) {
		return c, fmt.Errorf("%q is not a container name", name)
	}
	out, err := s.d.Run(ctx, []string{"docker", "inspect", "--type", "container", "--format", "{{json .}}", name})
	if err != nil || json.Unmarshal([]byte(strings.TrimSpace(out)), &c) != nil {
		return c, fmt.Errorf("there is no container %s", name)
	}
	if !c.State.Running {
		return c, fmt.Errorf("%s is not running", name)
	}
	if len(c.addresses()) == 0 {
		return c, fmt.Errorf("%s has no address of its own (it uses the host's network)", name)
	}
	return c, nil
}

// containerDNS finds the container's address that answers DNS. With an error
// the address is its first one, "" when it has none.
func (s *Service) containerDNS(ctx context.Context, name string) (string, error) {
	c, err := s.inspectDNS(ctx, name)
	if err != nil {
		return "", err
	}
	all, why := c.addresses(), ""
	for _, a := range all {
		p := s.dnsProblem(ctx, a)
		if p == "" {
			return a, nil
		}
		if why == "" {
			why = p
		}
	}
	return all[0], fmt.Errorf("%s (%s) %s", name, all[0], why)
}

// pickDNS is what the LAN should ask now: its container, or the backup while
// that is no use. Without a backup it stays with the container.
func (s *Service) pickDNS(ctx context.Context, lan types.LanConfig) (use []string, backup bool, why string) {
	addr, err := s.containerDNS(ctx, lan.DNSContainer)
	switch {
	case err == nil:
		return []string{addr}, false, ""
	case len(lan.DNSBackup) > 0:
		return lan.DNSBackup, true, err.Error()
	case addr != "":
		return []string{addr}, false, err.Error()
	}
	return lan.DNS, false, err.Error()
}

// withContainerDNS fills the servers of a LAN request that names a container.
// A container that does not work is refused, except the one already in use:
// its being down must not block every other change to the LAN.
func (s *Service) withContainerDNS(ctx context.Context, in types.LanConfig) (types.LanConfig, error) {
	in.DNSContainer, in.DNSOnBackup = strings.TrimSpace(in.DNSContainer), false
	if in.DNSContainer == "" {
		in.DNSBackup = nil
		return in, nil
	}
	s.mu.Lock()
	cur := s.cfg.clone().Lan
	s.mu.Unlock()
	if cur != nil && cur.DNSContainer == in.DNSContainer {
		in.DNS = cur.DNS
		var why string
		in.DNS, in.DNSOnBackup, why = s.pickDNS(ctx, in)
		s.mu.Lock()
		s.dnsWhy = why
		s.mu.Unlock()
		return in, nil
	}
	addr, err := s.containerDNS(ctx, in.DNSContainer)
	if err != nil {
		return in, invalid("%v", err)
	}
	in.DNS = []string{addr}
	s.mu.Lock()
	s.dnsWhy = ""
	s.mu.Unlock()
	return in, nil
}

// FollowDNS keeps the LAN's DNS on its container's address, or on the backup
// while the container does not answer. The asking is done outside the lock:
// a dead server takes seconds.
func (s *Service) FollowDNS(ctx context.Context) {
	s.mu.Lock()
	lan, waiting := s.cfg.clone().Lan, s.pending != nil
	s.mu.Unlock()
	if lan == nil || lan.DNSContainer == "" || waiting {
		return
	}
	use, backup, why := s.pickDNS(ctx, *lan)
	if ctx.Err() != nil || !s.busy.TryLock() {
		return
	}
	defer s.busy.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.cfg.Lan
	if s.pending != nil || cur == nil || cur.DNSContainer != lan.DNSContainer || !slices.Equal(cur.DNSBackup, lan.DNSBackup) {
		return // changed meanwhile
	}
	s.dnsWhy = why
	if slices.Equal(cur.DNS, use) && cur.DNSOnBackup == backup {
		return
	}
	prev, next := s.cfg, s.cfg.clone()
	next.Lan.DNS, next.Lan.DNSOnBackup = slices.Clone(use), backup
	files, err := s.render(next)
	if err == nil {
		_, err = s.applyLocked(ctx, prev, next, files)
	}
	to := strings.Join(use, ", ")
	switch {
	case err != nil:
		s.healEvent(false, "could not change the LAN's DNS to %s: %v", to, err)
	case backup:
		s.healEvent(true, "%s: the LAN's DNS is now its backup, %s", why, to)
	case cur.DNSOnBackup:
		s.healEvent(true, "%s answers DNS again: the LAN is back on it (%s)", lan.DNSContainer, to)
	default:
		s.healEvent(true, "%s has a new address: the LAN's DNS is now %s", lan.DNSContainer, to)
	}
}

// dnsWarning is what the page says while the LAN's container is no use.
func (s *Service) dnsWarning(lan types.LanConfig) string {
	switch {
	case lan.DNSContainer == "" || s.dnsWhy == "" && !lan.DNSOnBackup:
		return ""
	case lan.DNSOnBackup:
		why := s.dnsWhy
		if why == "" {
			why = lan.DNSContainer + " does not answer DNS"
		}
		return fmt.Sprintf("%s. The LAN uses its backup DNS (%s), so nothing is filtered until it is back.", why, strings.Join(lan.DNS, ", "))
	}
	return s.dnsWhy + ". The LAN has no backup DNS, so its devices cannot look up names."
}

// DnsServers lists what on this machine could be the LAN's upstream DNS:
// running containers with port 53, published or not, and programs listening
// on it. Cortex's own dnsmasq is left out. Each one is asked for a name.
func (s *Service) DnsServers(ctx context.Context) types.DnsServers {
	out := []types.DnsServer{}
	published := map[string]bool{}
	names, err := s.d.Run(ctx, []string{"docker", "ps", "--filter", "expose=53/udp", "--format", "{{.Names}}"})
	if err != nil {
		log.Printf("gateway: DNS containers: %s", firstLine(names, err))
		names = ""
	}
	for _, name := range strings.Fields(names) {
		c, err := s.inspectDNS(ctx, name)
		for _, p := range c.NetworkSettings.Ports["53/udp"] {
			if p.HostPort == "53" {
				published[p.HostIP] = true
			}
		}
		if err == nil {
			out = append(out, types.DnsServer{Name: name, Container: true, Address: c.addresses()[0]})
		}
	}
	s.mu.Lock()
	router := ""
	if s.cfg.Lan != nil {
		router, _, _ = strings.Cut(s.cfg.Lan.Address, "/")
	}
	s.mu.Unlock()
	for _, a := range s.udp53() {
		if a == router || published[a] {
			continue
		}
		d := types.DnsServer{Name: "Service on port 53", Address: a}
		switch a {
		case "0.0.0.0":
			d.Address = "127.0.0.1"
		case "127.0.0.53", "127.0.0.54":
			d.Name = "systemd-resolved"
		}
		out = append(out, d)
	}
	var wg sync.WaitGroup
	for i := range out {
		wg.Add(1)
		go func(d *types.DnsServer) {
			defer wg.Done()
			if !d.Container {
				d.Problem = s.dnsProblem(ctx, d.Address)
				return
			}
			a, err := s.containerDNS(ctx, d.Name)
			if a != "" {
				d.Address = a
			}
			if err != nil {
				d.Problem = strings.TrimPrefix(err.Error(), fmt.Sprintf("%s (%s) ", d.Name, a))
			}
		}(&out[i])
	}
	wg.Wait()
	return types.DnsServers{Servers: out}
}

// udp53 reads the IPv4 addresses something listens on at UDP port 53.
func (s *Service) udp53() []string {
	b, err := s.d.ReadFile("/proc/net/udp")
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		ip, port, _ := strings.Cut(f[1], ":")
		n, err := strconv.ParseUint(ip, 16, 32)
		if port != "0035" || err != nil {
			continue
		}
		a := netip.AddrFrom4([4]byte{byte(n), byte(n >> 8), byte(n >> 16), byte(n >> 24)}).String()
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}
