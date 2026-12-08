package cluster

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"google.golang.org/grpc"

	"cortex/api/internal/agentsrv"
	"cortex/api/internal/capability"
	"cortex/api/internal/types"
	"cortex/api/pkg/shared/node"
	"cortex/api/pkg/shared/rpc"
)

// streamGone reports a daemon's stream handler that ended on a hang-up.
var streamGone = make(chan string, 4)

// inProcess "provisions" an agent by serving it in this test process on the
// unix socket the master dials (Agent.Socket): real gRPC, no certificate.
type inProcess struct {
	t       *testing.T
	servers map[string]*grpc.Server
	stopped []string
}

func (p *inProcess) Start(_ context.Context, a Agent, _ string) error {
	spec, _ := node.Parse("agent", strings.Join(a.Capabilities, ","))
	gin.SetMode(gin.TestMode)
	h := gin.New()
	h.GET("/api/gateway/lan", func(c *gin.Context) { c.JSON(200, gin.H{"servedBy": a.Name, "q": c.Query("x")}) })
	// A live stream: three events, then either it ends (?n=3) or it waits
	// for the master to hang up and reports that on streamGone.
	h.GET("/api/gateway/events/stream", func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		c.Status(200)
		for i := 1; i <= 3; i++ {
			_, _ = c.Writer.Write([]byte("data: " + strconv.Itoa(i) + "\n\n"))
			c.Writer.Flush()
		}
		if c.Query("n") == "3" {
			return
		}
		<-c.Request.Context().Done()
		streamGone <- a.Name
	})
	h.POST("/api/gateway/echo", func(c *gin.Context) {
		b, _ := c.GetRawData()
		c.Data(201, "text/plain", b)
	})
	p.servers[a.Name] = serveLocal(p.t, a.Socket, &agentsrv.Server{Name: a.Name, Hostname: "testhost", Self: spec, Handler: h, Started: time.Now(),
		Telemetry: func() types.ResourceSnapshot {
			var s types.ResourceSnapshot
			s.Cpu.OverallPct, s.Mem.UsedBytes, s.Mem.TotalBytes, s.CpuTempC = 12, 100, 400, 47
			return s
		}})
	return nil
}

// tmpDir is a fresh directory under /tmp: macOS caps a unix socket path
// near 104 bytes, and t.TempDir() is too long for <dir>/run/<name>.sock.
func tmpDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "cl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// serveLocal serves srv on the unix socket at sock, as a daemon of the
// master's host does (rpc.NewLocalServer).
func serveLocal(t *testing.T, sock string, srv rpc.AgentServer) *grpc.Server {
	t.Helper()
	ln, err := rpc.ListenLocal(sock)
	if err != nil {
		t.Fatal(err)
	}
	g := rpc.NewLocalServer(srv)
	go func() { _ = g.Serve(ln) }()
	t.Cleanup(g.Stop)
	return g
}

func (p *inProcess) Stop(_ context.Context, a Agent) error {
	p.stopped = append(p.stopped, a.Name)
	if s := p.servers[a.Name]; s != nil {
		s.Stop()
	}
	return nil
}

func freePort(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func newMaster(t *testing.T, caps string) (*Service, *capability.Registry, *inProcess) {
	spec, _ := node.Parse("master", caps)
	reg := capability.New(spec, "nas")
	prov := &inProcess{t: t, servers: map[string]*grpc.Server{}}
	dir := tmpDir(t)
	s, err := New(Deps{Dir: dir, Root: dir, Caps: reg, Provision: prov, Poll: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	return s, reg, prov
}

func waitOnline(t *testing.T, s *Service, name string) types.AgentInfo {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s.pollOne(context.Background(), name)
		for _, a := range s.List().Agents {
			if a.Name == name && a.State == "online" {
				return a
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("agent %s never came online: %+v", name, s.List())
	return types.AgentInfo{}
}

func forward(s *Service, method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "text/plain")
	s.Forward(c)
	return rec
}

func TestLinkPollAndForward(t *testing.T) {
	s, reg, prov := newMaster(t, "storage")
	port := freePort(t)

	if rec := forward(s, "GET", "/api/gateway/lan", ""); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "none is linked") {
		t.Fatalf("before link: %d %s", rec.Code, rec.Body)
	}
	if !s.Owns("/api/gateway/x") || s.Owns("/api/disks") || s.Owns("/api/telemetry") {
		t.Fatal("Owns: network is remote, storage local, telemetry core")
	}
	if _, err := s.Link(context.Background(), types.AgentLinkRequest{Name: "gw", Host: "local", Port: port, Capabilities: []string{"network"}, Simulated: true}); err != nil {
		t.Fatal(err)
	}
	info := waitOnline(t, s, "gw")
	if info.CPUPct != 12 || info.MemTotalBytes != 400 || info.CPUTempC != 47 || info.Hostname != "testhost" || info.Version == "" || !info.Simulated {
		t.Fatalf("status = %+v", info)
	}
	for _, n := range s.Nodes().Nodes {
		if n.Name == "gw" && n.CPUTempC != 47 {
			t.Fatalf("summary temperature = %d, want 47", n.CPUTempC)
		}
	}
	if a, on := reg.Remote(node.Network); a != "gw" || !on {
		t.Fatalf("network binding = %q %v", a, on)
	}

	cases := []struct {
		given, when, then  string
		method, path, body string
		code               int
		want               string
	}{
		{"an online network agent", "GET /api/gateway/lan?x=1", "the agent answers", "GET", "/api/gateway/lan?x=1", "", 200, `"servedBy":"gw"`},
		{"an online network agent", "a body is posted", "it reaches the agent", "POST", "/api/gateway/echo", "hello", 201, "hello"},
		{"an online network agent", "a stream it does not have is asked", "the agent's own 404, relayed", "GET", "/api/gateway/stream", "", 404, "404"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			rec := forward(s, c.method, c.path, c.body)
			if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.want) {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
		})
	}

	// The agent goes away: offline, and requests say so.
	prov.servers["gw"].Stop()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s.pollOne(context.Background(), "gw")
		if s.List().Agents[0].State == "offline" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if rec := forward(s, "GET", "/api/gateway/lan", ""); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "offline") {
		t.Fatalf("offline: %d %s", rec.Code, rec.Body)
	}

	if _, err := s.Unlink(context.Background(), "gw"); err != nil {
		t.Fatal(err)
	}
	if len(s.List().Agents) != 0 || len(prov.stopped) != 1 {
		t.Fatalf("after unlink: %+v stopped=%v", s.List(), prov.stopped)
	}
	if a, _ := reg.Remote(node.Network); a != "" {
		t.Fatalf("binding kept after unlink: %q", a)
	}
	if _, err := s.Unlink(context.Background(), "gw"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second unlink: %v", err)
	}
}

func TestLinkValidation(t *testing.T) {
	s, _, _ := newMaster(t, "storage")
	port := freePort(t)
	if _, err := s.Link(context.Background(), types.AgentLinkRequest{Name: "gw", Port: port, Capabilities: []string{"network"}, Simulated: true}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		given, when, then string
		req               types.AgentLinkRequest
		want              string
	}{
		{"a name", "it has capitals", "refused", types.AgentLinkRequest{Name: "GW", Capabilities: []string{"network"}}, "lowercase"},
		{"a name", "it is the master's", "refused", types.AgentLinkRequest{Name: rpc.MasterName, Capabilities: []string{"network"}}, "lowercase"},
		{"another machine", "it is linked over SSH", "refused: it joins by itself", types.AgentLinkRequest{Name: "b", Host: "root@10.0.0.9", Capabilities: []string{"network"}}, "joins by itself"},
		{"a port", "it is privileged", "refused", types.AgentLinkRequest{Name: "b", Port: 22, Capabilities: []string{"network"}}, "port"},
		{"capabilities", "none", "refused", types.AgentLinkRequest{Name: "b"}, "at least one"},
		{"capabilities", "unknown", "refused", types.AgentLinkRequest{Name: "b", Capabilities: []string{"gpu"}}, "unknown"},
		{"a simulated agent", "it asks for storage", "refused", types.AgentLinkRequest{Name: "b", Port: port + 2, Capabilities: []string{"storage"}, Simulated: true}, "only network can run simulated"},
		{"a real agent on this machine", "it asks for storage", "refused: this host runs installed daemons", types.AgentLinkRequest{Name: "b", Port: port + 2, Capabilities: []string{"storage"}}, "installed units"},
		{"a real agent on this machine", "it asks for network", "refused: this host runs installed daemons", types.AgentLinkRequest{Name: "b", Port: port + 2, Capabilities: []string{"network"}}, "installed units"},
		{"a name", "it is the master's own node", "refused", types.AgentLinkRequest{Name: rpc.LocalNode, Capabilities: []string{"network"}}, "lowercase"},
		{"a linked agent", "its name is reused", "refused", types.AgentLinkRequest{Name: "gw", Port: port + 1, Capabilities: []string{"network"}, Simulated: true}, "already linked"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			_, err := s.Link(context.Background(), c.req)
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
		})
	}
}

// A simulated agent of this host serves the master on its unix socket only:
// no certificate is issued, its old TCP port stays closed, the socket is
// its owner's alone.
func TestLocalAgentServesSocketOnly(t *testing.T) {
	s, _, _ := newMaster(t, "storage")
	port := freePort(t)
	if _, err := s.Link(context.Background(), types.AgentLinkRequest{Name: "gw", Port: port, Capabilities: []string{"network"}, Simulated: true}); err != nil {
		t.Fatal(err)
	}
	info := waitOnline(t, s, "gw")
	sock := LocalSocket(filepath.Dir(s.BundleDir("gw")), "gw")
	cases := []struct {
		given, when, then string
		check             func(t *testing.T)
	}{
		{"a linked simulated agent", "it is listed", "its address is local", func(t *testing.T) {
			if info.Address != "local" {
				t.Fatalf("address %q", info.Address)
			}
		}},
		{"a linked simulated agent", "its bundle is looked for", "none was written", func(t *testing.T) {
			if _, err := os.Stat(s.BundleDir("gw")); !os.IsNotExist(err) {
				t.Fatalf("bundle dir: %v", err)
			}
		}},
		{"a linked simulated agent", "its socket is checked", "it is 0600", func(t *testing.T) {
			fi, err := os.Stat(sock)
			if err != nil || fi.Mode()&os.ModeSocket == 0 || fi.Mode().Perm() != 0o600 {
				t.Fatalf("socket %v %v", fi, err)
			}
		}},
		{"a linked simulated agent", "its port is dialed", "nothing listens", func(t *testing.T) {
			if c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", itoa(port)), time.Second); err == nil {
				c.Close()
				t.Fatal("the agent opened a TCP port")
			}
		}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, c.check)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func forwardTo(s *Service, name, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(method, path, nil)
	s.ForwardTo(name, c)
	return rec
}

// Two agents serve network: the default is the first online one, and a
// request naming a node reaches that one.
func TestTwoAgentsOneCapability(t *testing.T) {
	s, reg, _ := newMaster(t, "storage")
	for _, n := range []string{"gw-a", "gw-b"} {
		if _, err := s.Link(context.Background(), types.AgentLinkRequest{Name: n, Port: freePort(t), Capabilities: []string{"network"}, Simulated: true}); err != nil {
			t.Fatal(err)
		}
		waitOnline(t, s, n)
	}
	if a, on := reg.Remote(node.Network); a != "gw-a" || !on {
		t.Fatalf("default = %q %v", a, on)
	}
	cases := []struct {
		given, when, then string
		node, path        string
		code              int
		want              string
	}{
		{"two network agents", "no node is named", "the default answers", "", "/api/gateway/lan", 200, `"servedBy":"gw-a"`},
		{"two network agents", "gw-b is named", "gw-b answers", "gw-b", "/api/gateway/lan?node=gw-b&x=2", 200, `{"q":"2","servedBy":"gw-b"}`},
		{"two network agents", "a path gw-b does not serve", "404", "gw-b", "/api/pools", 404, "does not serve"},
		{"two network agents", "an unknown node", "404", "nope", "/api/gateway/lan", 404, "no node named"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			var rec *httptest.ResponseRecorder
			if c.node == "" {
				rec = forward(s, "GET", c.path, "")
			} else {
				rec = forwardTo(s, c.node, "GET", c.path)
			}
			if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.want) {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
		})
	}
	targets := []struct {
		name, path string
		want       bool
	}{{"gw-b", "/api/gateway/lan", true}, {"gw-b", "/api/gateway", true}, {"gw-b", "/api/disks", true}, {"gw-b", "/api/agents", false}, {rpc.LocalNode, "/api/gateway/lan", false}, {"", "/api/gateway/lan", false}}
	for _, c := range targets {
		if got := s.Targets(c.name, c.path); got != c.want {
			t.Fatalf("Targets(%q, %q) = %v", c.name, c.path, got)
		}
	}
}

// The master's own node reports over gRPC on its unix socket, carries no
// certificate, and leads the node list.
func TestLocalNode(t *testing.T) {
	s, reg, _ := newMaster(t, "storage")
	reg.WithBaseline(capability.BaselineDisks)
	if err := s.StartLocal(&agentsrv.Server{Name: rpc.LocalNode, Hostname: "nas", Self: reg.Self(), Baseline: reg.Baseline(), Started: time.Now(),
		Telemetry: func() types.ResourceSnapshot { var t types.ResourceSnapshot; t.Cpu.OverallPct = 7; return t }}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var n types.NodeSummary
	for time.Now().Before(deadline) {
		s.pollOne(context.Background(), rpc.LocalNode)
		if n = s.Nodes().Nodes[0]; n.State == "online" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !n.Self || n.State != "online" || n.CPUPct != 7 || n.Hostname != "nas" || n.Role != "master" ||
		len(n.Capabilities) != 1 || n.Capabilities[0] != "storage" || len(n.Baseline) != 1 {
		t.Fatalf("local node = %+v", n)
	}
	if len(s.List().Agents) != 0 {
		t.Fatal("the local node is not an agent")
	}
	if a, _ := reg.Remote(node.Storage); a != "" {
		t.Fatal("the local node never binds a capability")
	}
	if rec := forwardTo(s, rpc.LocalNode, "GET", "/api/disks"); rec.Code != 404 {
		t.Fatalf("forward to local: %d", rec.Code)
	}
	if n.Address != "local" {
		t.Fatalf("local node address %q", n.Address)
	}
	if _, err := os.Stat(LocalSocket(s.d.Root, rpc.LocalNode)); err != nil {
		t.Fatalf("local node socket: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.d.Dir, "pki", rpc.LocalNode)); !os.IsNotExist(err) {
		t.Fatalf("local node bundle: %v", err)
	}
}

// A daemon installed on the master's host is recorded with its unix socket,
// served there without a certificate, grouped under the master's host,
// never unlinked from here, and reported stopped when it is.
func TestDaemonsOfThisHost(t *testing.T) {
	reg := capability.New(node.Spec{Role: node.Master}, "nas")
	prov := &inProcess{t: t, servers: map[string]*grpc.Server{}}
	dir := tmpDir(t)
	s, err := New(Deps{Dir: dir, Root: dir, Caps: reg, Provision: prov, Poll: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	port := freePort(t)
	if err := s.EnsureDaemon("networkd", "cortex-networkd", node.Network, port); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureDaemon("networkd", "cortex-networkd", node.Network, port); err != nil {
		t.Fatalf("second EnsureDaemon: %v", err)
	}
	if n := len(s.List().Agents); n != 1 {
		t.Fatalf("agents = %d, want 1 (EnsureDaemon is idempotent)", n)
	}
	a := Agent{Name: "networkd", Host: "local", Port: port, Capabilities: []string{"network"}, Daemon: "cortex-networkd", Socket: LocalSocket(dir, "networkd")}
	if err := prov.Start(context.Background(), a, ""); err != nil {
		t.Fatalf("serve on the socket EnsureDaemon recorded: %v", err)
	}

	cases := []struct {
		given, when, then string
		check             func(t *testing.T)
	}{
		{"the network daemon is up", "the master polls it", "it serves network on this host", func(t *testing.T) {
			info := waitOnline(t, s, "networkd")
			if info.Daemon != "cortex-networkd" || !s.LocalServes(node.Network) || s.LocalServes(node.Storage) {
				t.Fatalf("info %+v, serves network %v", info, s.LocalServes(node.Network))
			}
			if got, _ := reg.Remote(node.Network); got != "networkd" {
				t.Fatalf("default network node = %q", got)
			}
		}},
		{"the network daemon is up", "the nodes are listed", "it is grouped under the master's host", func(t *testing.T) {
			var found bool
			for _, n := range s.Nodes().Nodes {
				if n.Name == "networkd" {
					found = n.Host == "local" && n.Daemon == "cortex-networkd" && n.Hostname == "testhost"
				}
			}
			if !found {
				t.Fatalf("nodes = %+v", s.Nodes().Nodes)
			}
		}},
		{"the network daemon is up", "the master reads from it", "the daemon answers on its socket", func(t *testing.T) {
			body, ok, err := s.Get(context.Background(), node.Network, "/api/gateway/lan")
			if err != nil || !ok || !strings.Contains(string(body), `"servedBy":"networkd"`) {
				t.Fatalf("Get = %q, %v, %v", body, ok, err)
			}
			if _, ok, err := s.Get(context.Background(), node.Storage, "/api/state"); ok || err != nil {
				t.Fatalf("no storage daemon: ok %v, err %v", ok, err)
			}
		}},
		{"a daemon of this host", "it is unlinked", "it is refused", func(t *testing.T) {
			if _, err := s.Unlink(context.Background(), "networkd"); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v", err)
			}
		}},
		{"the network daemon was stopped", "the master polls it", "it no longer serves network", func(t *testing.T) {
			prov.servers["networkd"].Stop()
			deadline := time.Now().Add(5 * time.Second)
			for s.LocalServes(node.Network) && time.Now().Before(deadline) {
				s.pollOne(context.Background(), "networkd")
				time.Sleep(20 * time.Millisecond)
			}
			if s.LocalServes(node.Network) {
				t.Fatal("still serving after the stop")
			}
		}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, c.check)
	}
}

// TestLocalDaemonUsesSocket: EnsureDaemon records the daemon's unix socket
// under Root, writes no certificate bundle (and removes one an older master
// wrote), records an older agents.json entry again with its socket, and the
// master's Status reaches a NewLocalServer there.
func TestLocalDaemonUsesSocket(t *testing.T) {
	cases := []struct {
		given, when, then string
		staleBundle       bool // a bundle an older master wrote
		oldRecord         bool // agents.json written before sockets
	}{
		{given: "a fresh master", when: "it records networkd", then: "the socket is recorded and dialed, no bundle"},
		{given: "an older master's bundle", when: "it records networkd", then: "the bundle is removed", staleBundle: true},
		{given: "an agents.json without a socket", when: "the master restarts", then: "the record gains its socket", oldRecord: true},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			dir := tmpDir(t)
			bundle := filepath.Join(dir, "agents", "networkd", "pki")
			if c.staleBundle {
				if err := os.MkdirAll(bundle, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(bundle, "node.key"), []byte("old"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if c.oldRecord {
				old := `{"agents":[{"name":"networkd","host":"local","port":9441,"capabilities":["network"],"simulated":false,"daemon":"cortex-networkd","linkedAt":"x"}]}`
				if err := os.WriteFile(filepath.Join(dir, "agents.json"), []byte(old), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			reg := capability.New(node.Spec{Role: node.Master}, "nas")
			s, err := New(Deps{Dir: dir, Root: dir, Caps: reg, Poll: time.Hour})
			if err != nil {
				t.Fatal(err)
			}
			if err := s.EnsureDaemon("networkd", "cortex-networkd", node.Network, 9441); err != nil {
				t.Fatal(err)
			}
			sock := LocalSocket(dir, "networkd")
			if want := filepath.Join(dir, "run", "networkd.sock"); sock != want {
				t.Fatalf("socket %s, want %s", sock, want)
			}
			s.mu.Lock()
			rec := s.st.Agents[0]
			s.mu.Unlock()
			if rec.Socket != sock || rec.Address() != "local" {
				t.Fatalf("record %+v", rec)
			}
			if _, err := os.Stat(filepath.Dir(bundle)); !os.IsNotExist(err) {
				t.Fatalf("bundle dir: %v", err)
			}
			serveLocal(t, sock, &agentsrv.Server{Name: "networkd", Self: node.Spec{Role: node.Agent, Capabilities: []node.Capability{node.Network}}, Started: time.Now()})
			info := waitOnline(t, s, "networkd")
			if info.Address != "local" || !s.LocalServes(node.Network) {
				t.Fatalf("info %+v", info)
			}
		})
	}
}

// A daemon's live stream reaches the browser through the master chunk by
// chunk, and a browser hanging up ends the daemon's handler.
func TestStreamForwarding(t *testing.T) {
	s, _, _ := newMaster(t, "storage")
	port := freePort(t)
	if _, err := s.Link(context.Background(), types.AgentLinkRequest{Name: "gw", Port: port, Capabilities: []string{"network"}, Simulated: true}); err != nil {
		t.Fatal(err)
	}
	waitOnline(t, s, "gw")

	t.Run("GIVEN a daemon stream of three events: WHEN forwarded -> THEN the browser gets them as SSE", func(t *testing.T) {
		rec := forward(s, http.MethodGet, "/api/gateway/events/stream?n=3", "")
		if rec.Code != 200 || rec.Header().Get("Content-Type") != "text/event-stream" || rec.Body.String() != "data: 1\n\ndata: 2\n\ndata: 3\n\n" {
			t.Fatalf("%d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
		}
	})

	t.Run("GIVEN an open stream: WHEN the browser hangs up -> THEN the daemon's handler ends", func(t *testing.T) {
		gin.SetMode(gin.TestMode)
		r := gin.New()
		r.GET("/api/*any", s.Forward)
		srv := httptest.NewServer(r)
		defer srv.Close()
		ctx, cancel := context.WithCancel(context.Background())
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/gateway/events/stream", nil)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 9)
		if _, err := io.ReadFull(res.Body, buf); err != nil || string(buf) != "data: 1\n\n" {
			t.Fatalf("first event: %q %v", buf, err)
		}
		cancel()
		res.Body.Close()
		select {
		case name := <-streamGone:
			if name != "gw" {
				t.Fatalf("gone: %s", name)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the daemon's handler kept running after the browser left")
		}
	})
}
