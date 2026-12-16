// internal/cluster/cluster.go - the master's view of its agents. Linking a
// simulated agent starts it on this machine (Provisioner) and records it in
// agents.json; another machine joins by itself and gets its certificate from
// the master's CA (join.go, pkg/shared/pki). A poller asks every agent for
// its status over gRPC: mutual TLS to another machine, a unix socket to an
// agent of this host (LocalSocket); an online agent takes over the
// capabilities this master does not run, and their API requests are
// forwarded to it (Forward). Several agents may serve one capability: a
// request names its node (ForwardTo), else it goes to the first online one. The master's own node ("local") answers the same
// Status over a gRPC server on its own unix socket (StartLocal), so every
// node reports its pulse the same way.
package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/capability"
	"cortex/api/internal/modules"
	"cortex/api/internal/types"
	"cortex/api/pkg/shared/node"
	"cortex/api/pkg/shared/pki"
	"cortex/api/pkg/shared/rpc"
)

// Errors a caller maps to HTTP statuses.
var (
	ErrInvalid  = errors.New("invalid agent")
	ErrNotFound = errors.New("no such agent")
)

// Provisioner starts and stops an agent process on its host.
type Provisioner interface {
	// Start starts a on this host, its files under the directory holding
	// bundleDir (<storage>/agents/<name>).
	Start(ctx context.Context, a Agent, bundleDir string) error
	Stop(ctx context.Context, a Agent) error
}

// Agent is a stored agent record.
type Agent struct {
	Name         string   `json:"name"`
	Host         string   `json:"host"`
	Port         int      `json:"port"`
	Capabilities []string `json:"capabilities"`
	Simulated    bool     `json:"simulated"`
	// Daemon is the systemd unit of a daemon installed on this host
	// (EnsureDaemon); systemd runs it, not the Provisioner.
	Daemon string `json:"daemon,omitempty"`
	// Socket is the unix socket an agent of this host (a daemon, a
	// simulated agent) serves the master on (LocalSocket); "" in an
	// agents.json written before, where socketOf derives it.
	Socket   string `json:"socket,omitempty"`
	LinkedAt string `json:"linkedAt"`
	// Joined: the machine joined by itself (join.go) and runs this daemon as
	// its own unit; the master cannot stop it there. Node is that machine's
	// node name, shared by its daemons.
	Joined bool   `json:"joined,omitempty"`
	Node   string `json:"node,omitempty"`
	// Specs is what the agent's machine is, as it last reported it: kept so
	// the Nodes page shows it without asking, offline included.
	Specs *types.HostSpecs `json:"specs,omitempty"`
}

// HostKey groups an agent with the other processes of its machine (see
// types.NodeSummary.Host).
func (a Agent) HostKey() string {
	switch {
	case a.Simulated:
		return "sim:" + a.Name
	case a.Local():
		return "local"
	}
	h, _, _ := net.SplitHostPort(a.Address())
	return h
}

// Address is host:port the master dials; "local" for an agent of this
// host, reached on its unix socket instead (Socket).
func (a Agent) Address() string {
	if a.Local() {
		return "local"
	}
	h := "127.0.0.1"
	if a.Host != "local" {
		h = a.Host
		if i := strings.LastIndex(h, "@"); i >= 0 {
			h = h[i+1:]
		}
	}
	return net.JoinHostPort(h, strconv.Itoa(a.Port))
}

// Local reports whether the agent runs on this machine.
func (a Agent) Local() bool { return a.Host == "local" }

// LocalSocket is the unix socket the instance rooted at root (the directory
// of its setup.toml) named name serves its core on: a daemon of the master
// beside the core, a module of a joined node beside its core, the master's
// own node (rpc.LocalNode), a simulated agent under <storage>/agents/<name>.
func LocalSocket(root, name string) string { return filepath.Join(root, "run", name+".sock") }

// socketOf is where the master dials agent a of this host: its recorded
// Socket, else (an older agents.json) a daemon's under Root, a simulated
// agent's under its own directory (Exec.startLocal).
func (s *Service) socketOf(a Agent) string {
	switch {
	case a.Socket != "":
		return a.Socket
	case a.Daemon != "":
		return LocalSocket(s.d.Root, a.Name)
	}
	return LocalSocket(filepath.Dir(s.BundleDir(a.Name)), a.Name)
}

type fileState struct {
	modules.Stamp
	Agents []Agent `json:"agents"`
	// Removed are the daemons of this host the user removed (Nodes > a
	// service > Remove): they stay installed but out of the cluster, and a
	// restart of the master does not record them again (EnsureDaemon).
	Removed []Agent `json:"removed,omitempty"`
}

type live struct {
	client *rpc.Client
	info   types.AgentInfo
	// datasets is the node's last reported dataset versions (Status); nil
	// until the first answer.
	datasets map[string]int64
}

// Deps wires the service.
type Deps struct {
	Dir string // <storage>: agents.json, pki/, agents/<name>/
	// Root is the directory of the master's setup.toml, shared with the
	// daemons of its host: their unix sockets live under it (LocalSocket).
	Root      string
	Caps      *capability.Registry
	Provision Provisioner
	// NodeBinary is the path of a daemon program (cortex-networkd,
	// cortex-storaged, cortex-containersd) built for a CPU type (GOARCH), served to joining
	// machines.
	NodeBinary func(unit, arch string) (string, error)
	Now        func() time.Time
	Poll       time.Duration
	OnSave     func() // agents.json changed (module version)
	OnChange   func() // an agent's state changed
	// Unit turns a systemd unit of this host on (enable --now) or off
	// (disable --now): adding or removing a daemon of this host. nil: the
	// master cannot, and says so.
	Unit func(ctx context.Context, unit string, on bool) error
	// Rename renames this host (hostname.Renamer). nil: the master cannot.
	Rename func(ctx context.Context, name string) error
	// RefreshSpecs probes this host's specs again and saves them. nil: the
	// master cannot.
	RefreshSpecs func(ctx context.Context) (types.HostSpecs, error)
	// Power prepares a power action on this host (httpapi.Power). nil: the
	// master cannot.
	Power func(ctx context.Context, action string) (func(), error)
}

// Service is the master's cluster.
type Service struct {
	d      Deps
	ca     *pki.CA
	mu     sync.Mutex
	st     fileState
	live   map[string]*live
	master struct {
		dir string
	}
	recMu  sync.Mutex
	syncMu sync.Mutex
	sync   map[string]types.NodeSync // reconciliation, by daemon
	joins  map[string]*joinTicket    // waiting join commands, by token (memory only)
}

var nameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)

// New loads agents.json, the CA (created on first use) and the master's own
// certificate, and connects to every stored agent.
func New(d Deps) (*Service, error) {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Poll == 0 {
		d.Poll = 5 * time.Second
	}
	ca, err := pki.EnsureCA(filepath.Join(d.Dir, "pki"))
	if err != nil {
		return nil, fmt.Errorf("cluster: %w", err)
	}
	s := &Service{d: d, ca: ca, live: map[string]*live{}, sync: map[string]types.NodeSync{}}
	s.master.dir = filepath.Join(d.Dir, "pki", "master")
	if err := ca.EnsureNode(s.master.dir, rpc.MasterName, nil); err != nil {
		return nil, fmt.Errorf("cluster: master certificate: %w", err)
	}
	if b, err := os.ReadFile(s.path()); err == nil {
		if err := json.Unmarshal(b, &s.st); err != nil {
			log.Printf("cluster: ignoring unreadable %s: %v", s.path(), err)
		}
	}
	for _, a := range s.st.Agents {
		s.connectLocked(a)
	}
	return s, nil
}

func (s *Service) path() string { return filepath.Join(s.d.Dir, "agents.json") }

// BundleDir is where an agent's certificate bundle is written on the master.
func (s *Service) BundleDir(name string) string { return filepath.Join(s.d.Dir, "agents", name, "pki") }

// Stamp is agents.json's version (the cluster module).
func (s *Service) Stamp() modules.Stamp {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.Stamp
}

func (s *Service) saveLocked() error {
	next := s.st
	next.Bump(s.d.Now())
	b, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path()); err != nil {
		return err
	}
	s.st.Stamp = next.Stamp
	if s.d.OnSave != nil {
		s.d.OnSave()
	}
	return nil
}

func (s *Service) connectLocked(a Agent) {
	pair, pool, err := pki.Load(s.master.dir)
	info := types.AgentInfo{Name: a.Name, Host: a.Host, Address: a.Address(), Capabilities: a.Capabilities,
		Simulated: a.Simulated, Daemon: a.Daemon, LinkedAt: a.LinkedAt, State: "starting", Specs: a.Specs}
	if a.Joined {
		info.Uninstall = Uninstall(a.Name)
	}
	l := &live{info: info}
	if a.Local() {
		// An agent of this host: no certificate, its socket's file mode is
		// the gate.
		l.client, err = rpc.DialLocal(s.socketOf(a))
	} else if err == nil {
		if addr, core, ok := relayVia(a); ok {
			// Only the node's core is reached: it relays to this module.
			l.client, err = rpc.DialPart(addr, pki.ClientConfig(pair, pool, core), a.Name)
		} else {
			l.client, err = rpc.Dial(a.Address(), pki.ClientConfig(pair, pool, a.Name))
		}
	}
	if err != nil {
		l.info.State, l.info.Error = "offline", err.Error()
	}
	s.live[a.Name] = l
	for _, c := range a.Capabilities {
		s.d.Caps.Link(node.Capability(c), a.Name, false)
	}
}

// List returns every agent with its last known state, by name.
func (s *Service) List() types.AgentsData {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := types.AgentsData{Agents: []types.AgentInfo{}}
	for _, a := range s.st.Agents {
		if l := s.live[a.Name]; l != nil {
			out.Agents = append(out.Agents, l.info)
		}
	}
	sort.Slice(out.Agents, func(i, j int) bool { return out.Agents[i].Name < out.Agents[j].Name })
	return out
}

// Link validates req, starts the agent on this host and records it. It
// gets no certificate: a local agent serves the master on its unix socket
// (Socket), under its own directory.
func (s *Service) Link(ctx context.Context, req types.AgentLinkRequest) (types.AgentsData, error) {
	a, err := s.validate(req)
	if err != nil {
		return types.AgentsData{}, err
	}
	if err := os.MkdirAll(filepath.Dir(s.BundleDir(a.Name)), 0o700); err != nil {
		return types.AgentsData{}, fmt.Errorf("agent directory: %w", err)
	}
	if err := s.d.Provision.Start(ctx, a, s.BundleDir(a.Name)); err != nil {
		return types.AgentsData{}, fmt.Errorf("start agent: %w", err)
	}
	s.mu.Lock()
	a.LinkedAt = s.d.Now().UTC().Format(time.RFC3339)
	s.st.Agents = append(s.st.Agents, a)
	err = s.saveLocked()
	s.connectLocked(a)
	s.mu.Unlock()
	log.Printf("cluster: linked agent %s at %s (%s)", a.Name, a.Address(), strings.Join(a.Capabilities, ", "))
	go s.pollOne(context.Background(), a.Name)
	return s.List(), err
}

func (s *Service) validate(req types.AgentLinkRequest) (Agent, error) {
	bad := func(f string, args ...any) (Agent, error) {
		return Agent{}, fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(f, args...))
	}
	a := Agent{Name: strings.TrimSpace(req.Name), Host: strings.TrimSpace(req.Host), Port: req.Port, Simulated: req.Simulated}
	if !nameRe.MatchString(a.Name) || a.Name == rpc.MasterName || a.Name == rpc.LocalNode {
		return bad("name must be 1-32 lowercase letters, digits or dashes")
	}
	if a.Host == "" {
		a.Host = "local"
	}
	if a.Host != "local" {
		return bad("another machine joins by itself: create its join command (POST /api/agents/join)")
	}
	if a.Port == 0 {
		a.Port = rpc.DefaultPort
	}
	if a.Port < 1024 || a.Port > 65535 {
		return bad("port must be between 1024 and 65535")
	}
	seen := map[string]bool{}
	for _, c := range req.Capabilities {
		c = strings.ToLower(strings.TrimSpace(c))
		if _, err := node.Parse("agent", c); err != nil || seen[c] {
			return bad("unknown or repeated capability %q", c)
		}
		seen[c] = true
		a.Capabilities = append(a.Capabilities, c)
	}
	if len(a.Capabilities) == 0 {
		return bad("pick at least one capability")
	}
	for _, c := range a.Capabilities {
		// Only the network capability has a fake host; storage always drives
		// the real disks, pools and kernel log.
		if a.Simulated && c != string(node.Network) {
			return bad("only network can run simulated; %s always manages real hardware", c)
		}
	}
	// This machine's daemons are installed units (Services > Cortex): a
	// second, linked process must never manage the same hardware.
	if a.Local() && !a.Simulated {
		return bad("this host's daemons are installed units, started in Services > Cortex; link a node on another host, or a simulated one here")
	}
	sort.Strings(a.Capabilities)
	a.Socket = LocalSocket(filepath.Dir(s.BundleDir(a.Name)), a.Name)
	s.mu.Lock()
	defer s.mu.Unlock()
	// Its socket is named after it, so the name is all two agents of this
	// host can share.
	for _, o := range s.st.Agents {
		if o.Name == a.Name {
			return bad("an agent named %s is already linked", a.Name)
		}
	}
	return a, nil
}

// Unlink stops the agent on its host and forgets it.
func (s *Service) Unlink(ctx context.Context, name string) (types.AgentsData, error) {
	s.mu.Lock()
	idx := -1
	for i, a := range s.st.Agents {
		if a.Name == name {
			idx = i
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return types.AgentsData{}, ErrNotFound
	}
	a := s.st.Agents[idx]
	s.mu.Unlock()
	if a.Daemon != "" {
		return types.AgentsData{}, fmt.Errorf("%w: %s is a daemon of this host; stop it or turn off its start at boot in Services > Cortex", ErrInvalid, a.Daemon)
	}
	if a.Joined {
		log.Printf("cluster: %s joined by itself; remove it there with: %s", name, Uninstall(name))
	} else if err := s.d.Provision.Stop(ctx, a); err != nil {
		log.Printf("cluster: stop agent %s: %v (forgetting it anyway)", name, err)
	}
	err := s.forget(name, nil)
	log.Printf("cluster: unlinked agent %s", name)
	return s.List(), err
}

// forget drops agent name from the cluster: its record, connection, module
// routes and certificates. edit, when set, changes the state in the same
// save (under s.mu).
func (s *Service) forget(name string, edit func()) error {
	s.mu.Lock()
	for i, a := range s.st.Agents {
		if a.Name == name {
			s.st.Agents = append(s.st.Agents[:i:i], s.st.Agents[i+1:]...)
			break
		}
	}
	if edit != nil {
		edit()
	}
	if l := s.live[name]; l != nil && l.client != nil {
		_ = l.client.Close()
	}
	delete(s.live, name)
	s.d.Caps.Unlink(name)
	err := s.saveLocked()
	s.mu.Unlock()
	_ = os.RemoveAll(filepath.Dir(s.BundleDir(name)))
	s.changed()
	return err
}

// nodeOf is the instance an agent belongs to (types.NodeSummary.Node): ""
// for a daemon of this host.
func nodeOf(a Agent) string {
	switch {
	case a.Daemon != "":
		return ""
	case a.Node != "":
		return a.Node
	}
	return a.Name
}

// UnlinkNode unlinks a whole instance: every agent of node, its core and
// its module daemons together.
func (s *Service) UnlinkNode(ctx context.Context, node string) (types.AgentsData, error) {
	s.mu.Lock()
	var names []string
	for _, a := range s.st.Agents {
		if a.Daemon != "" && a.Name == node {
			s.mu.Unlock()
			return types.AgentsData{}, fmt.Errorf("%w: %s is a daemon of this host; stop it or turn off its start at boot in Services > Cortex", ErrInvalid, a.Daemon)
		}
		if nodeOf(a) == node {
			names = append(names, a.Name)
		}
	}
	s.mu.Unlock()
	if len(names) == 0 {
		return types.AgentsData{}, ErrNotFound
	}
	var first error
	for _, n := range names {
		if _, err := s.Unlink(ctx, n); err != nil && !errors.Is(err, ErrNotFound) && first == nil {
			first = err
		}
	}
	log.Printf("cluster: unlinked node %s (%s)", node, strings.Join(names, ", "))
	return s.List(), first
}

// Run polls every agent until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(s.d.Poll)
	defer t.Stop()
	every := int(time.Minute / s.d.Poll)
	if every < 1 {
		every = 1
	}
	for tick := 1; ; tick++ {
		if tick%every == 0 {
			go s.reconcileAll(ctx)
		}
		s.mu.Lock()
		names := make([]string, 0, len(s.st.Agents)+1)
		if s.live[rpc.LocalNode] != nil {
			names = append(names, rpc.LocalNode)
		}
		for _, a := range s.st.Agents {
			names = append(names, a.Name)
		}
		s.mu.Unlock()
		for _, n := range names {
			s.pollOne(ctx, n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// helloLocked is the master's Hello: who it is, so a node's own web UI can
// show its master (hostname, specs, uptime as its own node last reported).
func (s *Service) helloLocked() *rpc.HelloRequest {
	req := &rpc.HelloRequest{Master: rpc.MasterName, Hostname: s.d.Caps.Info().Hostname}
	if l := s.live[rpc.LocalNode]; l != nil {
		req.HostUptimeSec = l.info.HostUptimeSec
		if l.info.Specs != nil {
			req.Specs, _ = json.Marshal(l.info.Specs)
		}
	}
	return req
}

func (s *Service) pollOne(ctx context.Context, name string) {
	s.mu.Lock()
	l := s.live[name]
	s.mu.Unlock()
	if l == nil || l.client == nil {
		return
	}
	s.mu.Lock()
	needHello := l.info.Version == ""
	var req *rpc.HelloRequest
	if needHello {
		req = s.helloLocked()
	}
	s.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	t0 := time.Now()
	st, err := l.client.Status(cctx)
	rtt := time.Since(t0)
	if err == nil && l.client.Part() != "" && st.Node != name {
		// A core older than the relay answers for itself.
		err = fmt.Errorf("%s answered instead of %s: its core does not relay to its modules yet (update the node)", st.Node, name)
	}
	var hello *rpc.HelloReply
	if err == nil && needHello {
		hello, _ = l.client.Hello(cctx, req)
	}
	s.mu.Lock()
	if s.live[name] != l {
		s.mu.Unlock()
		return
	}
	prev := l.info.State
	// A restart quicker than one poll never shows offline: its uptime going
	// back is the tell.
	restarted := err == nil && prev == "online" && st.UptimeSec < l.info.UptimeSec
	if restarted && hello == nil {
		// Ask who it is again: an update or a restart brings another build
		// (and maybe other modules) without ever showing offline.
		l.info.Version = ""
	}
	// pushed: a dataset changed on the node since the last poll (an edit in
	// its own web UI, a change made on that host): pull it now.
	pushed := false
	if err != nil {
		l.client.Retry()
		if l.info.State != "starting" || time.Since(parseTime(l.info.LinkedAt)) > 30*time.Second {
			l.info.State = "offline"
			// Ask who it is again when it is back: it may come back
			// with other modules.
			l.info.Version = ""
		}
		l.info.Error = err.Error()
	} else {
		pushed = l.datasets != nil && datasetsMoved(l.datasets, st.Datasets)
		l.datasets = st.Datasets
		if l.datasets == nil {
			l.datasets = map[string]int64{}
		}
		l.info.State, l.info.Error = "online", ""
		l.info.LastSeen = s.d.Now().UTC().Format(time.RFC3339)
		l.info.CPUPct, l.info.MemUsedBytes, l.info.MemTotalBytes, l.info.UptimeSec = st.CPUPct, st.MemUsedBytes, st.MemTotalBytes, st.UptimeSec
		l.info.HostUptimeSec, l.info.CPUTempC = st.HostUptimeSec, st.CPUTempC
		l.info.LatencyMs = int((rtt + 500*time.Microsecond) / time.Millisecond)
		l.info.Net = nil
		for _, n := range st.Net {
			l.info.Net = append(l.info.Net, types.NetIface{Iface: n.Iface, RxBps: n.RxBps, TxBps: n.TxBps})
		}
		if hello != nil {
			l.info.Version, l.info.Hostname, l.info.Baseline = hello.Version, hello.Hostname, hello.Baseline
			l.info.Build = hello.Build
			if len(hello.Specs) > 0 {
				var sp types.HostSpecs
				if json.Unmarshal(hello.Specs, &sp) == nil {
					l.info.Specs = &sp
					s.keepSpecsLocked(name, sp)
				}
			}
			if name != rpc.LocalNode {
				s.discoverLocked(name, l, hello.Capabilities)
			}
		}
	}
	online := l.info.State == "online"
	if name != rpc.LocalNode {
		for _, c := range l.info.Capabilities {
			s.d.Caps.Link(node.Capability(c), name, online)
		}
	}
	state := l.info.State
	s.mu.Unlock()
	if prev != state {
		log.Printf("cluster: agent %s is %s", name, state)
		s.changed()
	}
	// A daemon that (re)connects is reconciled at once: the master's start,
	// a daemon restart, a node back from an outage.
	if restarted && hello == nil {
		go s.pollOne(context.Background(), name) // Hello at once, not a poll later
	}
	if state == "online" && name != rpc.LocalNode && (prev != state || restarted || pushed) {
		if pushed && prev == state && !restarted {
			log.Printf("cluster: %s changed its state on the node; pulling it", name)
		}
		go s.Reconcile(context.Background(), name)
	}
}

// datasetsMoved reports whether any dataset's version differs between two
// Status answers (one added or dropped counts).
func datasetsMoved(before, now map[string]int64) bool {
	if len(before) != len(now) {
		return true
	}
	for k, v := range now {
		if w, ok := before[k]; !ok || w != v {
			return true
		}
	}
	return false
}

// discoverLocked takes the modules a node says it exports (Hello) as the
// truth: the record the master keeps follows the node, not what was
// recorded when it was linked. A change is saved and re-linked at once.
func (s *Service) discoverLocked(name string, l *live, reported []string) {
	got := append([]string{}, reported...)
	sort.Strings(got)
	if strings.Join(got, ",") == strings.Join(l.info.Capabilities, ",") {
		return
	}
	log.Printf("cluster: %s exports %v (was %v)", name, got, l.info.Capabilities)
	l.info.Capabilities = got
	s.d.Caps.Unlink(name)
	for i := range s.st.Agents {
		if s.st.Agents[i].Name == name {
			s.st.Agents[i].Capabilities = got
		}
	}
	if err := s.saveLocked(); err != nil {
		log.Printf("cluster: save discovered modules of %s: %v", name, err)
	}
}

func (s *Service) changed() {
	if s.d.OnChange != nil {
		s.d.OnChange()
	}
}

// client returns the connection to the default online agent serving c.
func (s *Service) client(c node.Capability) (*rpc.Client, string, bool) {
	name, online := s.d.Caps.Remote(c)
	if name == "" || !online {
		return nil, name, false
	}
	cl, _, ok := s.clientFor(name)
	return cl, name, ok
}

// clientFor returns the connection to a named agent, what it serves, and
// whether it is online. The master's own node is never a forward target.
func (s *Service) clientFor(name string) (*rpc.Client, *types.AgentInfo, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.live[name]
	if l == nil || name == rpc.LocalNode {
		return nil, nil, false
	}
	info := l.info
	return l.client, &info, l.client != nil && info.State == "online"
}

// Daemon is the connection to a named daemon, what it is, and whether it is
// online.
func (s *Service) Daemon(name string) (*rpc.Client, *types.AgentInfo, bool) { return s.clientFor(name) }

// Serving names the daemons that serve c.
func (s *Service) Serving(c node.Capability) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for n, l := range s.live {
		if n != rpc.LocalNode && slices.Contains(l.info.Capabilities, string(c)) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

// StartLocal serves srv (the master's own node) on a gRPC server on its
// unix socket (LocalSocket under Root) and polls it like an agent: the
// master's pulse, load and uptime come back the same way an agent's do.
func (s *Service) StartLocal(srv rpc.AgentServer) error {
	sock := LocalSocket(s.d.Root, rpc.LocalNode)
	ln, err := rpc.ListenLocal(sock)
	if err != nil {
		return err
	}
	g := rpc.NewLocalServer(srv)
	go func() {
		if err := g.Serve(ln); err != nil {
			log.Printf("cluster: local node: %v", err)
		}
	}()
	client, err := rpc.DialLocal(sock)
	if err != nil {
		return err
	}
	// A bundle written by an older master, no longer read.
	_ = os.RemoveAll(filepath.Join(s.d.Dir, "pki", rpc.LocalNode))
	s.mu.Lock()
	s.live[rpc.LocalNode] = &live{client: client, info: types.AgentInfo{Name: rpc.LocalNode, Host: "local",
		Address: "local", State: "starting", LinkedAt: s.d.Now().UTC().Format(time.RFC3339)}}
	s.mu.Unlock()
	go s.pollOne(context.Background(), rpc.LocalNode)
	return nil
}

// Nodes lists the master's own node first, then every agent by name.
func (s *Service) Nodes() types.NodesData {
	caps := s.d.Caps.Info()
	out := types.NodesData{Nodes: []types.NodeSummary{}}
	self := types.NodeSummary{Name: rpc.LocalNode, Hostname: caps.Hostname, Role: string(node.Master), Self: true, Host: "local",
		Capabilities: []string{}, Baseline: s.d.Caps.Baseline(), State: "online", Net: []types.NetIface{}}
	if self.Baseline == nil {
		self.Baseline = []string{}
	}
	for _, c := range s.d.Caps.Self().Capabilities {
		self.Capabilities = append(self.Capabilities, string(c))
	}
	s.mu.Lock()
	if l := s.live[rpc.LocalNode]; l != nil {
		i := l.info
		self.Address, self.State, self.LatencyMs, self.LastSeen, self.Error = i.Address, i.State, i.LatencyMs, i.LastSeen, i.Error
		self.CPUPct, self.MemUsedBytes, self.MemTotalBytes, self.UptimeSec = i.CPUPct, i.MemUsedBytes, i.MemTotalBytes, i.UptimeSec
		self.HostUptimeSec, self.CPUTempC = i.HostUptimeSec, i.CPUTempC
		self.Specs = i.Specs
		if i.Net != nil {
			self.Net = i.Net
		}
	}
	s.mu.Unlock()
	out.Nodes = append(out.Nodes, self)
	hostKey := map[string]string{}
	nodeName := map[string]string{}
	joined := map[string][]string{}  // node -> its joined daemons, for one uninstall command
	program := map[string]string{}   // joined daemon -> its program (cortex-core, ...)
	present := map[string][]string{} // node -> the modules it serves
	s.mu.Lock()
	for _, r := range s.st.Removed {
		out.Nodes[0].Addable = append(out.Nodes[0].Addable, r.Capabilities...)
	}
	for _, a := range s.st.Agents {
		present[nodeOf(a)] = append(present[nodeOf(a)], a.Capabilities...)
		hostKey[a.Name] = a.HostKey()
		nodeName[a.Name] = nodeOf(a)
		if a.Joined {
			joined[nodeOf(a)] = append(joined[nodeOf(a)], a.Name)
			program[a.Name] = programOf(a)
		}
	}
	s.mu.Unlock()
	coreBuild := map[string]string{} // joined node -> the build its core runs
	for _, a := range s.List().Agents {
		if nodeName[a.Name] == a.Name {
			coreBuild[a.Name] = a.Build
		}
	}
	for _, a := range s.List().Agents {
		b := a.Baseline
		if b == nil {
			b = []string{}
		}
		net := a.Net
		if net == nil {
			net = []types.NetIface{}
		}
		hostname := a.Hostname
		if a.Daemon != "" && hostname == "" {
			hostname = caps.Hostname
		}
		uninstall := ""
		if names := joined[nodeName[a.Name]]; len(names) > 0 {
			uninstall = NodeUninstall(names)
		}
		// A daemon of this host or a module of a joined node that can take
		// orders (a build that knows them) is removed alone; the core of a
		// node goes only with the whole instance (UnlinkNode).
		n := nodeName[a.Name]
		_, isJoined := program[a.Name]
		removable := a.Daemon != "" || (isJoined && n != a.Name && coreBuild[n] != "")
		var addable []string
		if isJoined && n == a.Name && a.Build != "" {
			addable = missingModules(present[n])
		}
		out.Nodes = append(out.Nodes, types.NodeSummary{Name: a.Name, Hostname: hostname, Role: string(node.Agent),
			Removable: removable, Addable: addable,
			Host: hostKey[a.Name], Node: nodeName[a.Name], Daemon: a.Daemon, Uninstall: uninstall, Build: a.Build,
			UpdateAvailable: program[a.Name] != "" && s.updateAvailable(program[a.Name], a.Specs, a.Build),
			Address:         a.Address, Capabilities: a.Capabilities, Baseline: b, Simulated: a.Simulated, State: a.State,
			LatencyMs: a.LatencyMs, LastSeen: a.LastSeen, Error: a.Error, CPUPct: a.CPUPct,
			MemUsedBytes: a.MemUsedBytes, MemTotalBytes: a.MemTotalBytes, UptimeSec: a.UptimeSec, HostUptimeSec: a.HostUptimeSec, CPUTempC: a.CPUTempC, Net: net, Specs: a.Specs})
	}
	return out
}

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

// EnsureDaemon records a daemon installed on this host (unit, e.g.
// cortex-networkd) serving capability c on its unix socket under Root
// (LocalSocket). systemd starts and stops it; the master only dials it. No
// certificate: the socket's file mode is the gate, and the bundle an older
// master wrote (BundleDir) is removed. port is unused for a local daemon; it
// stays recorded so AddService brings the record back as it was.
func (s *Service) EnsureDaemon(name, unit string, c node.Capability, port int) error {
	_ = os.RemoveAll(filepath.Dir(s.BundleDir(name)))
	want := Agent{Name: name, Host: "local", Port: port, Capabilities: []string{string(c)}, Daemon: unit, Socket: LocalSocket(s.d.Root, name)}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.st.Removed {
		if r.Name == name {
			return nil // the user removed it from the cluster (AddService brings it back)
		}
	}
	for i, a := range s.st.Agents {
		if a.Name != name {
			continue
		}
		if a.Daemon == unit && a.Port == port && a.Socket == want.Socket && len(a.Capabilities) == 1 && a.Capabilities[0] == string(c) && !a.Simulated && a.Local() {
			return nil
		}
		if a.Daemon == "" {
			return fmt.Errorf("daemon %s: the name is taken by a linked agent", name)
		}
		want.LinkedAt = a.LinkedAt
		s.st.Agents[i] = want
		if l := s.live[name]; l != nil && l.client != nil {
			_ = l.client.Close()
		}
		s.d.Caps.Unlink(name)
		s.connectLocked(want)
		return s.saveLocked()
	}
	want.LinkedAt = s.d.Now().UTC().Format(time.RFC3339)
	s.st.Agents = append(s.st.Agents, want)
	s.connectLocked(want)
	log.Printf("cluster: daemon %s (%s) on %s", name, unit, want.Socket)
	return s.saveLocked()
}

// LocalModules are the modules of the master's own daemons on its host,
// whether or not they run right now.
func (s *Service) LocalModules() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, a := range s.st.Agents {
		if a.Daemon != "" && a.Local() && !a.Simulated {
			out = append(out, a.Capabilities...)
		}
	}
	return out
}

// LocalServes reports whether a daemon on this host serving c answered its
// last poll.
func (s *Service) LocalServes(c node.Capability) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.st.Agents {
		if a.Daemon == "" || !a.Local() {
			continue
		}
		if l := s.live[a.Name]; l != nil && l.info.State == "online" {
			for _, x := range a.Capabilities {
				if x == string(c) {
					return true
				}
			}
		}
	}
	return false
}
