// internal/agentsrv/agentsrv.go - what an agent node answers the master: who
// it is, its load, and the API requests it serves (its core pages, its own
// disks, its capabilities), run through the agent's in-process handlers (the
// same routes the master serves locally). The master runs one too, on
// loopback, for its own node.
package agentsrv

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"cortex/api/internal/capability"
	"cortex/api/internal/types"
	"cortex/api/pkg/shared/node"
	"cortex/api/pkg/shared/rpc"
)

// Version is reported in Hello; set at build time when known.
var Version = "dev"

// Server implements rpc.AgentServer.
type Server struct {
	Name     string
	Hostname string
	// LiveHostname, when set, is read at each Hello instead of Hostname.
	LiveHostname func() (string, error)
	Self         node.Spec
	Baseline     []string                      // host basics it manages ("disks")
	Handler      http.Handler                  // the agent's API, without the session gate; nil: Call refused
	Telemetry    func() types.ResourceSnapshot // latest load sample
	Started      time.Time
	// Datasets reports the versions of the datasets this node owns; nil
	// when it owns none.
	Datasets func() map[string]int64
	// Specs reports what this machine is, sent once per Hello; nil: none.
	Specs func() types.HostSpecs
	// Build reports the sha256 of the running program; nil: none.
	Build func() string

	// MasterFile keeps who the master is (master.go); "": memory only.
	MasterFile string

	lastMaster   atomic.Int64 // unix nanos of the master's last request
	masterMu     sync.Mutex
	master       *MasterInfo
	masterLoaded bool
}

func (s *Server) caps() []string {
	out := make([]string, len(s.Self.Capabilities))
	for i, c := range s.Self.Capabilities {
		out[i] = string(c)
	}
	return out
}

// SinceMaster is how long the master has been silent (since this daemon
// started when it never called): a node's UI shows the master offline past
// a threshold (MasterSilentAfter).
func (s *Server) SinceMaster(now time.Time) time.Duration {
	if t := s.lastMaster.Load(); t != 0 {
		return now.Sub(time.Unix(0, t))
	}
	return now.Sub(s.Started)
}

func (s *Server) seen() { s.lastMaster.Store(time.Now().UnixNano()) }

func (s *Server) Hello(ctx context.Context, req *rpc.HelloRequest) (*rpc.HelloReply, error) {
	s.seen()
	s.noteMaster(ctx, req, time.Now())
	hostname := s.Hostname
	if s.LiveHostname != nil {
		if h, err := s.LiveHostname(); err == nil && h != "" {
			hostname = h // a rename shows without a restart
		}
	}
	r := &rpc.HelloReply{Node: s.Name, Role: string(s.Self.Role), Hostname: hostname, Capabilities: s.caps(), Baseline: s.Baseline, Version: Version}
	if s.Specs != nil {
		r.Specs, _ = json.Marshal(s.Specs())
	}
	if s.Build != nil {
		r.Build = s.Build()
	}
	return r, nil
}

func (s *Server) Status(context.Context, *rpc.StatusRequest) (*rpc.StatusReply, error) {
	s.seen()
	r := &rpc.StatusReply{Node: s.Name, Capabilities: s.caps(), UptimeSec: int64(time.Since(s.Started).Seconds()),
		HostUptimeSec: hostUptime()}
	if s.Datasets != nil {
		r.Datasets = s.Datasets()
	}
	if s.Telemetry != nil {
		t := s.Telemetry()
		r.CPUPct, r.MemUsedBytes, r.MemTotalBytes = t.Cpu.OverallPct, t.Mem.UsedBytes, t.Mem.TotalBytes
		r.CPUTempC = t.CpuTempC
		for _, n := range t.Net {
			r.Net = append(r.Net, rpc.NetRate{Iface: n.Iface, RxBps: n.RxBps, TxBps: n.TxBps})
		}
	}
	return r, nil
}

// Call runs one request of a capability this agent serves.
func (s *Server) Call(ctx context.Context, in *rpc.CallRequest) (*rpc.CallReply, error) {
	s.seen()
	if s.Handler == nil {
		return nil, status.Errorf(codes.Unavailable, "this node takes no forwarded requests")
	}
	if !capability.Serves(s.caps(), s.Baseline, pathOnly(in.Path)) {
		return nil, status.Errorf(codes.PermissionDenied, "this agent does not serve %s", in.Path)
	}
	req := httptest.NewRequest(in.Method, in.Path, bytes.NewReader(in.Body)).WithContext(ctx)
	if in.ContentType != "" {
		req.Header.Set("Content-Type", in.ContentType)
	}
	req.RemoteAddr = net.JoinHostPort(in.From, "0")
	rec := httptest.NewRecorder()
	s.Handler.ServeHTTP(rec, req)
	return &rpc.CallReply{Status: rec.Code, ContentType: rec.Header().Get("Content-Type"), Body: rec.Body.Bytes()}, nil
}

func pathOnly(p string) string {
	for i := 0; i < len(p); i++ {
		if p[i] == '?' {
			return p[:i]
		}
	}
	return p
}

// Stream runs a live-stream request (an SSE endpoint) and sends what the
// handler flushes, chunk by chunk, until the handler returns or the master
// hangs up (the stream's context ends, which ends the handler's).
func (s *Server) Stream(in *rpc.CallRequest, out rpc.StreamSender) error {
	s.seen()
	if s.Handler == nil {
		return status.Errorf(codes.Unavailable, "this node takes no forwarded requests")
	}
	if !capability.Serves(s.caps(), s.Baseline, pathOnly(in.Path)) {
		return status.Errorf(codes.PermissionDenied, "this agent does not serve %s", in.Path)
	}
	ctx := out.Context()
	req := httptest.NewRequest(in.Method, in.Path, bytes.NewReader(in.Body)).WithContext(ctx)
	req.RemoteAddr = net.JoinHostPort(in.From, "0")
	w := &streamWriter{out: out, header: http.Header{}, gone: make(chan bool, 1)}
	go func() { <-ctx.Done(); w.gone <- true }()
	s.Handler.ServeHTTP(w, req)
	w.Flush()
	return w.err
}

// Attach runs the request a call both sides talk on names; its handler takes
// the call from the context (rpc.Attached). A refusal is its last frame.
func (s *Server) Attach(st rpc.AttachStream) error {
	s.seen()
	in, err := st.Recv()
	if err != nil {
		return err
	}
	if s.Handler == nil {
		return status.Errorf(codes.Unavailable, "this node takes no forwarded requests")
	}
	if !capability.Serves(s.caps(), s.Baseline, pathOnly(in.Path)) {
		return status.Errorf(codes.PermissionDenied, "this agent does not serve %s", in.Path)
	}
	req, err := http.NewRequestWithContext(rpc.WithAttach(st.Context(), st), http.MethodGet, in.Path, nil)
	if err != nil {
		return status.Error(codes.InvalidArgument, err.Error())
	}
	req.RemoteAddr = net.JoinHostPort(in.From, "0")
	rec := httptest.NewRecorder()
	s.Handler.ServeHTTP(rec, req)
	if rec.Code < http.StatusBadRequest {
		return nil
	}
	var b struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(rec.Body.Bytes(), &b) != nil || b.Error == "" {
		b.Error = http.StatusText(rec.Code)
	}
	return st.Send(&rpc.AttachFrame{End: b.Error})
}

// streamWriter is an http.ResponseWriter that sends each flush as a chunk.
type streamWriter struct {
	out    rpc.StreamSender
	header http.Header
	status int
	sent   bool // the first chunk (status, content type) went out
	buf    bytes.Buffer
	err    error
	gone   chan bool
}

func (w *streamWriter) Header() http.Header { return w.header }

func (w *streamWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
}

func (w *streamWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if w.err != nil {
		return 0, w.err
	}
	return w.buf.Write(b)
}

// Flush sends what was written since the last flush (and, the first time,
// the status and content type, even with no data yet).
func (w *streamWriter) Flush() {
	if w.err != nil || (w.sent && w.buf.Len() == 0) {
		return
	}
	if w.status == 0 {
		w.status = http.StatusOK
	}
	c := &rpc.StreamChunk{Data: append([]byte(nil), w.buf.Bytes()...)}
	if !w.sent {
		c.Status, c.ContentType = w.status, w.header.Get("Content-Type")
	}
	w.buf.Reset()
	w.sent = true
	w.err = w.out.Send(c)
}

// CloseNotify is what gin's Context.Stream waits on: the master hung up.
func (w *streamWriter) CloseNotify() <-chan bool { return w.gone }

// hostUptime is how long this machine has been up, from /proc/uptime (0
// where there is none).
func hostUptime() int64 {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0
	}
	sec, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0
	}
	return int64(sec)
}
