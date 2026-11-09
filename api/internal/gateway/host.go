// internal/gateway/host.go - the host network every node manages for itself
// (Deps.HostOnly): the .local announcement and the USB NIC's power settings.
// Its ports and DHCP leases go through the same SetIface and DhcpAction as on
// a router.
package gateway

import (
	"context"
	"time"
)

// HostOnly reports whether this node manages only its own host network.
func (s *Service) HostOnly() bool { return s.d.HostOnly }

// runHost keeps the .local name announced and the USB NIC awake until ctx
// ends.
func (s *Service) runHost(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if s.d.Yield == nil || !s.d.Yield() {
			s.ensureMdns(ctx)
			s.healHostNic()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// healHostNic runs the USB NIC repair on its own (the rest of auto-heal is
// the router's).
func (s *Service) healHostNic() {
	if !s.busy.TryLock() {
		return
	}
	defer s.busy.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending != nil || s.cfg.NoAutoHeal {
		return
	}
	s.healUsbNic()
}
