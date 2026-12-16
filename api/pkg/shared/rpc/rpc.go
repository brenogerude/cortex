// Package rpc is the node-to-node protocol: gRPC over mutual TLS (pkg/shared/pki)
// with JSON messages, so the Go structs below are the whole contract and no
// protoc step is needed. The master dials each agent; an agent accepts only
// the master's certificate (AllowPeers names more). A daemon beside its core
// serves a unix socket instead (NewLocalServer): the socket's file mode is the
// gate.
//
// Service cortex.Agent:
//
//	Hello   who the agent is (role, capabilities, version)
//	Status  liveness and load (CPU, memory, uptime)
//	Call    one HTTP API request of a capability the agent serves, run
//	        through the agent's own handlers: the master's remote driver
//	Stream  the same for a live (SSE) path, one chunk per flush
//	Attach  a path both sides talk on (a container's terminal)
//
// The master talks to a joined node's core only. A call meant for one of
// the node's modules carries the module's name in the PartKey metadata; the
// core relays it, unchanged, to the module on the module's unix socket
// (Relay, DialLocal). A core reaches the daemons of its own host the same
// way: NewLocalServer, no TLS.
package rpc

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/encoding"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"google.golang.org/grpc/codes"
)

// DefaultPort is where an agent listens for the master.
const DefaultPort = 9443

// MasterName is the common name of the master's certificate; agents accept
// calls only from it. It predates the cortex-core binary name and stays as is:
// it is baked into every certificate already issued to a node, so a rename
// would lock existing agents out until each one is re-linked.
const MasterName = "cortex-master"

// MaxMsg is the largest gRPC message either side accepts: a relayed body is
// capped at 8 MiB (cluster/proxy.go), plus JSON framing (base64 grows it by
// a third).
const MaxMsg = 16 << 20

// LocalNode names the master's own node: its embedded drivers, reached over
// a gRPC server on a unix socket like any agent of its host, so every node
// reports the same way.
const LocalNode = "local"

type HelloRequest struct {
	Master string `json:"master"`
	// Who the master is, so a node's own web UI can show it (Nodes): its
	// machine's hostname, specs and uptime at this Hello. Absent from older
	// masters.
	Hostname      string          `json:"hostname,omitempty"`
	Specs         json.RawMessage `json:"specs,omitempty"`
	HostUptimeSec int64           `json:"hostUptimeSec,omitempty"`
}

type HelloReply struct {
	Node         string   `json:"node"`
	Role         string   `json:"role"`
	Hostname     string   `json:"hostname"`
	Capabilities []string `json:"capabilities"`
	// Baseline lists the host basics this node manages for itself (every
	// node: "disks" when it drives real hardware).
	Baseline []string `json:"baseline,omitempty"`
	Version  string   `json:"version"`
	// Specs is the node's types.HostSpecs, carried as is: what its machine
	// is (OS, kernel, CPU, RAM, accelerators). Absent from older nodes.
	Specs json.RawMessage `json:"specs,omitempty"`
	// Build is the sha256 of the program the node runs, so the master can
	// tell whether it holds a newer one. Absent from older nodes.
	Build string `json:"build,omitempty"`
}

type StatusRequest struct{}

type StatusReply struct {
	Node          string   `json:"node"`
	Capabilities  []string `json:"capabilities"`
	CPUPct        int      `json:"cpuPct"`
	MemUsedBytes  int64    `json:"memUsedBytes"`
	MemTotalBytes int64    `json:"memTotalBytes"`
	UptimeSec     int64    `json:"uptimeSec"`
	// HostUptimeSec is how long the machine has been up (/proc/uptime), as
	// opposed to UptimeSec, this process's. 0: not reported (older Cortex).
	HostUptimeSec int64 `json:"hostUptimeSec,omitempty"`
	// CPUTempC is the CPU (or SoC) temperature in degrees C at the last
	// sample. 0: not reported (no sensor, or an older Cortex).
	CPUTempC int `json:"cpuTempC,omitempty"`
	// Net is each interface's traffic rate (the topology's moving lines).
	Net []NetRate `json:"net,omitempty"`
	// Datasets is the version of each dataset the node owns
	// (modules.SyncSet): a change pushes itself to the master, which
	// reconciles the node as soon as a version moves.
	Datasets map[string]int64 `json:"datasets,omitempty"`
}

// NetRate is one interface's receive and transmit rate, bytes per second.
type NetRate struct {
	Iface string `json:"iface"`
	RxBps int64  `json:"rxBps"`
	TxBps int64  `json:"txBps"`
}

// CallRequest is one HTTP request against the agent's API.
type CallRequest struct {
	Method      string `json:"method"`
	Path        string `json:"path"` // with query string
	ContentType string `json:"contentType,omitempty"`
	Body        []byte `json:"body,omitempty"`
	// From is the address of the browser that asked, for audit logs.
	From string `json:"from,omitempty"`
}

type CallReply struct {
	Status      int    `json:"status"`
	ContentType string `json:"contentType,omitempty"`
	Body        []byte `json:"body,omitempty"`
}

// StreamChunk is one piece of a streamed answer (a live event stream, SSE):
// the first carries the status and content type, every one the bytes the
// handler flushed.
type StreamChunk struct {
	Status      int    `json:"status,omitempty"`
	ContentType string `json:"contentType,omitempty"`
	Data        []byte `json:"data,omitempty"`
}

// StreamSender is the agent's side of a Stream call.
type StreamSender interface {
	Context() context.Context
	Send(*StreamChunk) error
}

// AgentServer is what an agent implements.
type AgentServer interface {
	Hello(context.Context, *HelloRequest) (*HelloReply, error)
	Status(context.Context, *StatusRequest) (*StatusReply, error)
	Call(context.Context, *CallRequest) (*CallReply, error)
	// Stream runs a request whose answer is a live stream, sending what the
	// handler flushes until it ends or the master hangs up.
	Stream(*CallRequest, StreamSender) error
	// Attach runs a request both sides talk on until either hangs up.
	Attach(AttachStream) error
}

type streamSender struct{ grpc.ServerStream }

func (s streamSender) Send(c *StreamChunk) error { return s.ServerStream.SendMsg(c) }

func streamHandler(srv any, ss grpc.ServerStream) error {
	in := new(CallRequest)
	if err := ss.RecvMsg(in); err != nil {
		return err
	}
	return srv.(AgentServer).Stream(in, streamSender{ss})
}

// AttachFrame is one message of an Attach call. The caller's first one names
// the path (with its query) and who asks; after it, Data and the terminal's
// size go as they come. The agent's last one says why it ended.
type AttachFrame struct {
	Path string `json:"path,omitempty"`
	From string `json:"from,omitempty"`
	Data []byte `json:"data,omitempty"`
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
	End  string `json:"end,omitempty"`
	// Note is a word between the two daemons of a copy, beside its bytes.
	Note json.RawMessage `json:"note,omitempty"`
	// Raw sends Data alone and as it is, not as JSON: a copy of many files.
	// Only for an agent known to understand it.
	Raw bool `json:"-"`
}

// AttachStream is either side of an Attach call.
type AttachStream interface {
	Context() context.Context
	Send(*AttachFrame) error
	Recv() (*AttachFrame, error)
}

type attachStream struct{ grpc.Stream }

func (s attachStream) Send(f *AttachFrame) error { return s.Stream.SendMsg(f) }

func (s attachStream) Recv() (*AttachFrame, error) {
	f := new(AttachFrame)
	return f, s.Stream.RecvMsg(f)
}

func attachHandler(srv any, ss grpc.ServerStream) error {
	return srv.(AgentServer).Attach(attachStream{ss})
}

type attachKey struct{}

// WithAttach hands an Attach call to the HTTP handler that serves its path.
func WithAttach(ctx context.Context, s AttachStream) context.Context {
	return context.WithValue(ctx, attachKey{}, s)
}

// Attached is the call WithAttach put there; nil: a plain request.
func Attached(ctx context.Context) AttachStream {
	s, _ := ctx.Value(attachKey{}).(AttachStream)
	return s
}

// codec carries the messages as JSON (content-subtype "json").
type codec struct{}

func (codec) Marshal(v any) ([]byte, error) {
	if f, ok := v.(*AttachFrame); ok && f.Raw {
		return append([]byte{rawFrame}, f.Data...), nil
	}
	return json.Marshal(v)
}

func (codec) Unmarshal(b []byte, v any) error {
	if f, ok := v.(*AttachFrame); ok && len(b) > 0 && b[0] == rawFrame {
		f.Data, f.Raw = b[1:], true
		return nil
	}
	return json.Unmarshal(b, v)
}

func (codec) Name() string { return "json" }

// rawFrame starts an AttachFrame that is only data; JSON never starts so.
const rawFrame = 0

func init() { encoding.RegisterCodec(codec{}) }

const service = "cortex.Agent"

func unary[Req, Rep any](name string, call func(AgentServer, context.Context, *Req) (*Rep, error)) grpc.MethodDesc {
	return grpc.MethodDesc{
		MethodName: name,
		Handler: func(srv any, ctx context.Context, dec func(any) error, ic grpc.UnaryServerInterceptor) (any, error) {
			in := new(Req)
			if err := dec(in); err != nil {
				return nil, err
			}
			h := func(ctx context.Context, req any) (any, error) { return call(srv.(AgentServer), ctx, req.(*Req)) }
			if ic == nil {
				return h(ctx, in)
			}
			return ic(ctx, in, &grpc.UnaryServerInfo{Server: srv, FullMethod: "/" + service + "/" + name}, h)
		},
	}
}

var desc = grpc.ServiceDesc{
	ServiceName: service,
	HandlerType: (*AgentServer)(nil),
	Methods: []grpc.MethodDesc{
		unary("Hello", AgentServer.Hello),
		unary("Status", AgentServer.Status),
		unary("Call", AgentServer.Call),
	},
	Streams: []grpc.StreamDesc{
		{StreamName: "Stream", Handler: streamHandler, ServerStreams: true},
		{StreamName: "Attach", Handler: attachHandler, ServerStreams: true, ClientStreams: true},
	},
	Metadata: "cortex/agent",
}

// PartKey is the metadata naming the module of a node a call is for; absent:
// the node's core itself.
const PartKey = "cortex-part"

// ServerOption tunes NewServer.
type ServerOption func(*serverOpts)

type serverOpts struct {
	peers []string
	relay func(part string) (*Client, error)
	// local: a unix-socket peer is let in without a certificate
	// (NewLocalServer).
	local bool
}

// AllowPeers lets these certificate names call too, beside the master's (a
// module lets its node's core relay the master's calls).
func AllowPeers(names ...string) ServerOption {
	return func(o *serverOpts) { o.peers = append(o.peers, names...) }
}

// Relay sends a call naming a module (PartKey) to the client resolve returns
// for it: a node's core reaching its modules on their unix sockets.
func Relay(resolve func(part string) (*Client, error)) ServerOption {
	return func(o *serverOpts) { o.relay = resolve }
}

// NewServer is an agent's gRPC server: mutual TLS with cfg, and every call
// refused unless the peer's certificate is the master's (or one AllowPeers
// names).
func NewServer(cfg *tls.Config, srv AgentServer, opts ...ServerOption) *grpc.Server {
	o := serverOpts{peers: []string{MasterName}}
	for _, f := range opts {
		f(&o)
	}
	return newServer(o, grpc.Creds(credentials.NewTLS(cfg)), srv)
}

// NewLocalServer is NewServer without transport security, for a unix
// socket only the owning user can open (ListenLocal). Peer checks are
// skipped for a unix peer: the file mode is the gate. Any other peer still
// needs a verified certificate the allowlist names.
func NewLocalServer(srv AgentServer, opts ...ServerOption) *grpc.Server {
	o := serverOpts{peers: []string{MasterName}, local: true}
	for _, f := range opts {
		f(&o)
	}
	return newServer(o, nil, srv)
}

func newServer(o serverOpts, creds grpc.ServerOption, srv AgentServer) *grpc.Server {
	so := []grpc.ServerOption{
		grpc.UnaryInterceptor(o.unary),
		grpc.StreamInterceptor(o.stream),
		grpc.MaxRecvMsgSize(MaxMsg),
		grpc.MaxSendMsgSize(MaxMsg),
		// A peer that vanished (cable pulled, node powered off) is noticed
		// within 40s instead of when the kernel's TCP timeout fires.
		grpc.KeepaliveParams(keepalive.ServerParameters{Time: 30 * time.Second, Timeout: 10 * time.Second}),
		// Clients ping every 30s even when idle; the default policy (5m, no
		// idle pings) would answer that with GOAWAY too_many_pings.
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 15 * time.Second, PermitWithoutStream: true}),
	}
	if creds != nil {
		so = append(so, creds)
	}
	s := grpc.NewServer(so...)
	s.RegisterService(&desc, srv)
	return s
}

// ListenLocal opens the unix socket at path for a core's local hop: its
// directory is created 0700, a stale socket left by a crash is removed, the
// socket is 0600.
func ListenLocal(path string) (net.Listener, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// MkdirAll leaves an existing directory's mode alone.
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}

func (o serverOpts) allowed(ctx context.Context) bool {
	if o.local {
		if p, ok := peer.FromContext(ctx); ok && p.Addr != nil && p.Addr.Network() == "unix" {
			return true
		}
	}
	name := PeerName(ctx)
	for _, p := range o.peers {
		if name == p {
			return true
		}
	}
	return false
}

func (o serverOpts) target(ctx context.Context) (*Client, error) {
	part := IncomingPart(ctx)
	if part == "" {
		return nil, nil
	}
	if o.relay == nil {
		return nil, status.Errorf(codes.NotFound, "this node relays to no module (asked for %s)", part)
	}
	cl, err := o.relay(part)
	if err != nil {
		return nil, status.Errorf(codes.NotFound, "%s: %v", part, err)
	}
	return cl, nil
}

func (o serverOpts) unary(ctx context.Context, req any, info *grpc.UnaryServerInfo, h grpc.UnaryHandler) (any, error) {
	if !o.allowed(ctx) {
		return nil, status.Error(codes.PermissionDenied, "only the master may call an agent")
	}
	cl, err := o.target(ctx)
	if err != nil {
		return nil, err
	}
	if cl == nil {
		return h(ctx, req)
	}
	switch in := req.(type) {
	case *HelloRequest:
		return relayed(cl.Hello(ctx, in))
	case *StatusRequest:
		return relayed(cl.Status(ctx))
	case *CallRequest:
		return relayed(cl.Call(ctx, in))
	}
	return nil, status.Errorf(codes.Unimplemented, "cannot relay %s", info.FullMethod)
}

// relayed hands a module's answer back as is; a module that does not answer
// is Unavailable to the master, like an agent down.
func relayed[T any](rep *T, err error) (any, error) {
	if err != nil {
		if _, ok := status.FromError(err); !ok {
			err = status.Error(codes.Unavailable, err.Error())
		}
		return nil, err
	}
	return rep, nil
}

func (o serverOpts) stream(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, h grpc.StreamHandler) error {
	if !o.allowed(ss.Context()) {
		return status.Error(codes.PermissionDenied, "only the master may call an agent")
	}
	cl, err := o.target(ss.Context())
	if err != nil {
		return err
	}
	if cl == nil {
		return h(srv, ss)
	}
	if info.IsClientStream {
		return relayAttach(ss, cl)
	}
	in := new(CallRequest)
	if err := ss.RecvMsg(in); err != nil {
		return err
	}
	rs, err := cl.Stream(ss.Context(), in)
	if err != nil {
		return err
	}
	for {
		ch, err := rs.Recv()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if err := ss.SendMsg(ch); err != nil {
			return err
		}
	}
}

// relayAttach passes an Attach call on, both ways, until either side ends.
func relayAttach(ss grpc.ServerStream, cl *Client) error {
	ctx, cancel := context.WithCancel(ss.Context())
	defer cancel()
	up := attachStream{ss}
	down, err := cl.Attach(ctx)
	if err != nil {
		return err
	}
	go func() {
		defer cancel() // the caller hung up: so does this
		for {
			f, err := up.Recv()
			if err != nil || down.Send(f) != nil {
				return
			}
		}
	}()
	for {
		f, err := down.Recv()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if err := up.Send(f); err != nil {
			return err
		}
	}
}

// IncomingPart is the module a received call names (PartKey); "": none.
func IncomingPart(ctx context.Context) string {
	md, _ := metadata.FromIncomingContext(ctx)
	if v := md.Get(PartKey); len(v) > 0 {
		return strings.TrimSpace(v[0])
	}
	return ""
}

// PeerName is the common name of the verified client certificate.
func PeerName(ctx context.Context) string {
	p, ok := peer.FromContext(ctx)
	if !ok {
		return ""
	}
	ti, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok || len(ti.State.VerifiedChains) == 0 || len(ti.State.VerifiedChains[0]) == 0 {
		return ""
	}
	return ti.State.VerifiedChains[0][0].Subject.CommonName
}

// Client is the master's connection to one agent.
type Client struct {
	cc *grpc.ClientConn
	// part: every call names this module of the node dialed (PartKey).
	part string
}

// Dial connects lazily (the first call opens the connection) to addr,
// expecting the agent's certificate to be named node.
func Dial(addr string, cfg *tls.Config) (*Client, error) {
	if cfg == nil {
		return nil, errors.New("rpc: no TLS config")
	}
	return dial(addr, credentials.NewTLS(cfg))
}

// DialLocal dials the cortex.Agent service on the unix socket at path
// (NewLocalServer); no TLS, the socket's file mode is the gate.
func DialLocal(path string) (*Client, error) {
	return dial("unix://"+path, insecure.NewCredentials())
}

func dial(target string, creds credentials.TransportCredentials) (*Client, error) {
	cc, err := grpc.NewClient(target, grpc.WithTransportCredentials(creds),
		grpc.WithDefaultCallOptions(grpc.CallContentSubtype(codec{}.Name()),
			grpc.MaxCallRecvMsgSize(MaxMsg), grpc.MaxCallSendMsgSize(MaxMsg)),
		// Pings the server's enforcement policy (MinTime 15s) accepts.
		grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: 30 * time.Second, Timeout: 10 * time.Second, PermitWithoutStream: true}))
	if err != nil {
		return nil, err
	}
	return &Client{cc: cc}, nil
}

// DialPart connects to a node's core (addr, its certificate named by cfg)
// for one of its modules: every call names part, and the core relays it.
func DialPart(addr string, cfg *tls.Config, part string) (*Client, error) {
	c, err := Dial(addr, cfg)
	if err != nil {
		return nil, err
	}
	c.part = part
	return c, nil
}

// Part is the module this client's calls name; "": the node dialed itself.
func (c *Client) Part() string { return c.part }

func (c *Client) out(ctx context.Context) context.Context {
	if c.part == "" {
		return ctx
	}
	return metadata.AppendToOutgoingContext(ctx, PartKey, c.part)
}

func (c *Client) Close() error { return c.cc.Close() }

// Retry drops the reconnect backoff so the next call dials at once: a
// daemon restarted by systemd answers on the next poll, not minutes later.
func (c *Client) Retry() { c.cc.ResetConnectBackoff() }

func (c *Client) Hello(ctx context.Context, in *HelloRequest) (*HelloReply, error) {
	out := new(HelloReply)
	return out, c.cc.Invoke(c.out(ctx), "/"+service+"/Hello", in, out)
}

func (c *Client) Status(ctx context.Context) (*StatusReply, error) {
	out := new(StatusReply)
	return out, c.cc.Invoke(c.out(ctx), "/"+service+"/Status", &StatusRequest{}, out)
}

func (c *Client) Call(ctx context.Context, in *CallRequest) (*CallReply, error) {
	out := new(CallReply)
	return out, c.cc.Invoke(c.out(ctx), "/"+service+"/Call", in, out)
}

// StreamReceiver is the master's side of a Stream call.
type StreamReceiver interface {
	Recv() (*StreamChunk, error)
}

type streamReceiver struct{ grpc.ClientStream }

func (r streamReceiver) Recv() (*StreamChunk, error) {
	c := new(StreamChunk)
	return c, r.ClientStream.RecvMsg(c)
}

// Stream opens a live stream on the agent; cancel ctx to hang up.
func (c *Client) Stream(ctx context.Context, in *CallRequest) (StreamReceiver, error) {
	cs, err := c.cc.NewStream(c.out(ctx), &desc.Streams[0], "/"+service+"/Stream")
	if err != nil {
		return nil, err
	}
	if err := cs.SendMsg(in); err != nil {
		return nil, err
	}
	if err := cs.CloseSend(); err != nil {
		return nil, err
	}
	return streamReceiver{cs}, nil
}

// Attach opens a call both sides talk on; cancel ctx to hang up.
func (c *Client) Attach(ctx context.Context) (AttachStream, error) {
	cs, err := c.cc.NewStream(c.out(ctx), &desc.Streams[1], "/"+service+"/Attach")
	if err != nil {
		return nil, err
	}
	return attachStream{cs}, nil
}
