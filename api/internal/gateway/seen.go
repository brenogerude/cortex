package gateway

import (
	"context"
	"net"
	"net/netip"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/netcfg"
)

// The kernel only learns that a device is still there when something talks to
// it: a TV or an access point left alone goes quiet in its neighbour table
// after about 30 seconds, though it is on. So the router sends every listed
// device one packet a minute, which makes the kernel ask for its address
// again, and a device counts as online for onlineFor after its last answer: a
// sleeping phone skips a few.
const (
	nudgeEvery = time.Minute
	onlineFor  = 5 * time.Minute
)

// nudge sends one empty datagram to the discard port. Whether something
// listens there does not matter: the address lookup before it is the check.
func nudge(ip string) {
	c, err := net.Dial("udp4", net.JoinHostPort(ip, "9"))
	if err != nil {
		return
	}
	defer c.Close()
	_, _ = c.Write([]byte{0})
}

// nudgeClients reads who answered since the last pass, then nudges every
// listed device.
func (s *Service) nudgeClients(ctx context.Context) {
	s.mu.Lock()
	var list []types.GatewayClient
	if s.cfg.Lan != nil {
		list = s.clients(ctx, *s.cfg.Lan)
	}
	s.mu.Unlock()
	for _, c := range list {
		for _, ip := range []string{c.IP, c.CurrentIP} {
			if a, err := netip.ParseAddr(ip); err == nil {
				s.d.Nudge(a.String())
			}
		}
	}
}

func answerKey(ip, mac string) string {
	if m, ok := netcfg.NormalizeMAC(mac); ok {
		mac = m
	}
	return ip + " " + mac
}

// noteAnswer records when a neighbour last answered.
func (s *Service) noteAnswer(n netcfg.Neighbor) {
	if n.Quiet < 0 {
		return
	}
	if s.answered == nil {
		s.answered = map[string]time.Time{}
	}
	now := s.d.Now()
	for k, at := range s.answered {
		if now.Sub(at) >= onlineFor {
			delete(s.answered, k)
		}
	}
	if at, k := now.Add(-n.Quiet), answerKey(n.IP, n.MAC); at.After(s.answered[k]) {
		s.answered[k] = at
	}
}

// online tells whether the device answered at ip lately.
func (s *Service) online(ip, mac string) bool {
	at, ok := s.answered[answerKey(ip, mac)]
	return ok && s.d.Now().Sub(at) < onlineFor
}
