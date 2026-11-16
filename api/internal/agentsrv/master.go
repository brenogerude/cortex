// internal/agentsrv/master.go - the master as a node knows it: who called
// Hello last (hostname, specs, uptime, the address it called from), kept on
// disk so the node's own web UI still names its master after a restart, and
// whether it is still calling (its polls).
package agentsrv

import (
	"context"
	"encoding/json"
	"log"
	"net"
	"os"
	"path/filepath"
	"time"

	"google.golang.org/grpc/peer"

	"cortex/api/internal/types"
	"cortex/api/pkg/shared/rpc"
)

// MasterSilentAfter is how long a master may stay silent before its node
// shows it offline: it polls every few seconds.
const MasterSilentAfter = 15 * time.Second

// MasterInfo is what a node knows of its master.
type MasterInfo struct {
	Hostname      string           `json:"hostname"`
	Host          string           `json:"host"` // the address it called from
	Specs         *types.HostSpecs `json:"specs,omitempty"`
	HostUptimeSec int64            `json:"hostUptimeSec,omitempty"` // at At
	At            time.Time        `json:"at"`
}

// noteMaster keeps who the master is from its Hello; an older master that
// says nothing of itself changes nothing.
func (s *Server) noteMaster(ctx context.Context, req *rpc.HelloRequest, now time.Time) {
	if req == nil || req.Hostname == "" {
		return
	}
	mi := &MasterInfo{Hostname: req.Hostname, HostUptimeSec: req.HostUptimeSec, At: now}
	if p, ok := peer.FromContext(ctx); ok && p.Addr != nil {
		if host, _, err := net.SplitHostPort(p.Addr.String()); err == nil {
			mi.Host = host
		}
	}
	if len(req.Specs) > 0 {
		var sp types.HostSpecs
		if json.Unmarshal(req.Specs, &sp) == nil {
			mi.Specs = &sp
		}
	}
	s.masterMu.Lock()
	s.master = mi
	s.masterLoaded = true
	s.masterMu.Unlock()
	if s.MasterFile == "" {
		return
	}
	b, _ := json.Marshal(mi)
	tmp := s.MasterFile + ".tmp"
	if err := os.MkdirAll(filepath.Dir(s.MasterFile), 0o700); err == nil {
		if err = os.WriteFile(tmp, b, 0o600); err == nil {
			err = os.Rename(tmp, s.MasterFile)
		}
		if err != nil {
			log.Printf("agent: keep master in %s: %v", s.MasterFile, err)
		}
	}
}

// Master is the master this node belongs to, from its last Hello (or the
// copy on disk); nil when none ever said who it is.
func (s *Server) Master() *MasterInfo {
	s.masterMu.Lock()
	defer s.masterMu.Unlock()
	if !s.masterLoaded {
		s.masterLoaded = true
		if s.MasterFile != "" {
			if b, err := os.ReadFile(s.MasterFile); err == nil {
				var mi MasterInfo
				if json.Unmarshal(b, &mi) == nil && mi.Hostname != "" {
					s.master = &mi
				}
			}
		}
	}
	if s.master == nil {
		return nil
	}
	c := *s.master
	return &c
}

// MasterSummary is the master as a read-only card of this node's Nodes page:
// online while it keeps calling, its uptime counted on from its last Hello.
func (s *Server) MasterSummary(now time.Time) *types.NodeSummary {
	mi := s.Master()
	if mi == nil {
		return nil
	}
	out := &types.NodeSummary{Name: rpc.MasterName, Hostname: mi.Hostname, Role: "master", Host: "master:" + mi.Host,
		Address: mi.Host, Capabilities: []string{}, Baseline: []string{}, Net: []types.NetIface{}, Specs: mi.Specs, State: "offline"}
	if s.lastMaster.Load() != 0 && s.SinceMaster(now) < MasterSilentAfter {
		out.State = "online"
		if mi.HostUptimeSec > 0 {
			out.HostUptimeSec = mi.HostUptimeSec + int64(now.Sub(mi.At)/time.Second)
		}
	}
	return out
}

// HostUptime is how long this machine has been up (/proc/uptime), 0 when
// unknown.
func HostUptime() int64 { return hostUptime() }
