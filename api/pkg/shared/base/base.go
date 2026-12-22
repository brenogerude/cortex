// Package base is the shared foundation every Cortex binary is built from.
// Every binary carries the host baseline: health telemetry (CPU, RAM, load,
// uptime), the services, scheduler and package pages, the host's own disks
// (identity, SMART, spindown, kernel storage events) and its own network
// (ports, DHCP leases, the .local announcement, the USB NIC). The domain
// daemons layer their capability on top:
//
//	cortex-core         orchestrator: API, web UI, the node registry, host baseline
//	cortex-containersd  containers: what runs in Docker
//	cortex-networkd     network: router, NAT, DHCP/DNS, VPN policy, firewall, routes
//	cortex-storaged     storage: pools, bays, snapshots, scrub, shares, backups
//
// Each runs as its own systemd unit. A core reaches the daemons of its own
// host on their unix sockets (<root>/run/<name>.sock, cluster.LocalSocket);
// the master reaches another machine's core over gRPC with mutual TLS.
package base

import (
	"context"
	"cortex/api/internal/joinnode"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"cortex/api/internal/agentsrv"
	"cortex/api/internal/assets"
	"cortex/api/internal/auth"
	"cortex/api/internal/auth/sysauth"
	"cortex/api/internal/backup"
	"cortex/api/internal/capability"
	"cortex/api/internal/cluster"
	"cortex/api/internal/containers"
	"cortex/api/internal/gateway"
	"cortex/api/internal/health"
	"cortex/api/internal/hostfile"
	hostctl "cortex/api/internal/hostname"
	"cortex/api/internal/httpapi"
	"cortex/api/internal/kernlog"
	"cortex/api/internal/modules"
	"cortex/api/internal/moves"
	"cortex/api/internal/persist"
	"cortex/api/internal/power"
	"cortex/api/internal/procs"
	"cortex/api/internal/provider"
	"cortex/api/internal/storage"
	"cortex/api/internal/store"
	"cortex/api/internal/types"
	"cortex/api/internal/webserver"
	"cortex/api/lib/config"
	"cortex/api/lib/env"
	"cortex/api/pkg/shared/node"
	"cortex/api/pkg/shared/pki"
	"cortex/api/pkg/shared/rpc"

	"github.com/gin-gonic/gin"
	"google.golang.org/grpc"
)

// Binary is one of the Cortex executables.
type Binary struct {
	Unit string          // binary and systemd unit name
	Name string          // a daemon's default node name
	Cap  node.Capability // a daemon's capability ("" for the master)
	Port int             // a daemon's default gRPC port
}

// NodeHTTP is where cortex-core serves its web UI when it runs as a node:
// the master's port, on every interface, so each machine answers at
// http://<its address>:8080 alike.
const NodeHTTP = "0.0.0.0:8080"

var (
	// Core is the master by default; with [node] master = false in its
	// setup.toml it runs as a node instead: its own web UI on NodeHTTP, and
	// the host's core baseline exported to the master over gRPC (Name and
	// Port are its defaults there).
	Core     = Binary{Unit: "cortex-core", Name: "core", Port: 9440}
	Networkd = Binary{Unit: "cortex-networkd", Name: "networkd", Cap: node.Network, Port: 9441}
	Storaged = Binary{Unit: "cortex-storaged", Name: "storaged", Cap: node.Storage, Port: 9442}
	// Containersd leaves 9443 to rpc.DefaultPort, a joined node's core.
	Containersd = Binary{Unit: "cortex-containersd", Name: "containersd", Cap: node.Containers, Port: 9444}
	// Daemons are the domain daemons, in node.All order.
	Daemons = []Binary{Containersd, Networkd, Storaged}
)

// webUIAddr is where b serves its web UI by default when it runs on a node:
// cortex-core on NodeHTTP; a domain daemon never (its core serves the UI
// and reaches it over gRPC).
func (b Binary) webUIAddr() string {
	if b.Daemon() {
		return ""
	}
	return NodeHTTP
}

// Daemon reports whether b is a domain daemon.
func (b Binary) Daemon() bool { return b.Cap != "" }

// Main runs b until it exits.
func Main(b Binary) {
	if len(os.Args) > 1 && os.Args[1] == "join" {
		// Run by a join command's install script on a new machine.
		os.Exit(joinnode.Main(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "pipe" {
		// Run by rsync in place of ssh, for a stack that moves.
		os.Exit(containers.Pipe(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "files" {
		// Run through sudo by this same program, for the file editor.
		os.Exit(hostfile.Main(os.Stdin, os.Stdout))
	}
	envPath := flag.String("env", "../.env", "path to the shared .env (relative to api/)")
	setupPath := flag.String("setup", "/srv/cortex/setup.toml", "path to setup.toml")
	var d daemonFlags
	// The node flags. cortex-core reads them only when its setup.toml says
	// [node] master = false (a node, which owns its host baseline and serves
	// its own web UI on NodeHTTP).
	httpAddr := b.webUIAddr()
	flag.StringVar(&d.name, "name", b.Name, "node name (the common name of its certificate)")
	flag.StringVar(&d.listen, "listen", "127.0.0.1:"+strconv.Itoa(b.Port), "gRPC address the master dials (0.0.0.0:port on another host); ignored by a domain daemon, which serves its core on <setup dir>/run/<name>.sock only (units written before still pass it)")
	flag.StringVar(&d.pki, "pki", "", "directory with ca.crt, node.crt and node.key from the master (default <storage>/agents/<name>/pki)")
	flag.StringVar(&d.http, "http", httpAddr, "serve the web UI on this address (cortex-core as a node: "+NodeHTTP+" by default); empty: none; a domain daemon never serves one")
	// cortex-core always owns its host baseline; it takes the flag only so a
	// node's units share one command line shape (cluster.AgentArgs).
	flag.BoolVar(&d.ownsHost, "baseline", true, "also manage this host's baseline (disks, host network, telemetry history); false beside a master, which owns it (cortex-core: always true)")
	flag.Parse()
	if err := env.Load(*envPath); err != nil {
		log.Fatalf("load env: %v", err)
	}
	if !b.Daemon() {
		d.ownsHost = true
	} else {
		// A module answers its core over gRPC on its unix socket only: no
		// web UI, and no TCP port (runDaemon).
		d.http = ""
	}
	d.root = filepath.Dir(*setupPath)
	run(b, *setupPath, d)
}

type daemonFlags struct {
	name, listen, pki, http string
	ownsHost                bool
	root                    string // the directory of its setup.toml
}

// instanceModules are the modules this instance runs: on the master, its own
// daemons; on a node's core, the modules installed beside it; a module
// daemon runs its own.
func instanceModules(master bool, cl *cluster.Service, d daemonFlags) []string {
	switch {
	case master && cl != nil:
		return cl.LocalModules()
	case !master && d.root != "":
		return moduleNames(filepath.Dir(d.root), d.name)
	}
	return nil
}

// IsMaster is the role of b under cfg: only cortex-core can be the master,
// and it is unless its setup.toml says [node] master = false.
func IsMaster(b Binary, cfg config.Config) bool { return !b.Daemon() && cfg.Master(true) }

func run(b Binary, setupPath string, d daemonFlags) {
	cfg, err := config.Load(setupPath)
	if err != nil {
		log.Fatalf("load setup.toml: %v", err)
	}
	master := IsMaster(b, cfg)
	if b.Daemon() && cfg.Master(false) {
		log.Printf("%s: [node] master = true ignored: only cortex-core can be the master", b.Unit)
	}
	self := node.Spec{Role: node.Master}
	if !master {
		self = node.Spec{Role: node.Agent}
		if b.Cap != "" {
			self.Capabilities = []node.Capability{b.Cap}
		}
	}
	hostname, _ := os.Hostname()
	addr := env.String("API_ADDR", "127.0.0.1:8080")
	skipAuth := env.Bool("SKIP_AUTH")
	// SKIP_AUTH opens every route to whoever can reach the port, so it is only
	// allowed where nobody else can: a loopback address.
	if skipAuth {
		uiAddr := addr
		if !master {
			uiAddr = d.http // a node serves its UI there; "" serves none
		}
		if uiAddr != "" && !isLoopback(uiAddr) {
			log.Fatalf("SKIP_AUTH is only allowed on a loopback address (UI on %s)", uiAddr)
		}
	}
	// Dashboard logins: host accounts in this group (sysauth).
	verifier := sysauth.System{Group: env.String("CORTEX_LOGIN_GROUP", "cortex")}
	mock := env.Bool("SYSTEM_MOCK")

	machineSpecs.Path = filepath.Join(cfg.StorageDir(), "specs.json")
	ps, err := persist.New(cfg.StorageDir(), cfg.Retention())
	if err != nil {
		log.Fatalf("persist: %v", err)
	}
	// The host's disks belong to whichever process owns the host baseline
	// (never a simulated daemon: it runs on a fake host). The network daemon
	// always serves the host network, as part of its router.
	hasDisks := d.ownsHost && !(b.Daemon() && mock)
	hostNet := d.ownsHost || b.Cap == node.Network
	caps := capability.New(self, hostname).WithLiveHostname(os.Hostname)
	var baselines []string
	if hasDisks {
		baselines = append(baselines, capability.BaselineDisks)
	}
	if hostNet {
		baselines = append(baselines, capability.BaselineNet)
	}
	caps.WithBaseline(baselines...)
	log.Printf("%s: %s, baseline %v", b.Unit, self, caps.Baseline())

	st := store.New()
	moduleChanged := func() { st.Notify(httpapi.ModulesEvent) }

	// The master's registry, set below; the Dependencies page reads it late.
	var cl *cluster.Service
	opts := []httpapi.Option{
		httpapi.WithHealth(health.NewSettings(ps), procs.New(procs.Deps{Self: os.Getpid()})),
		httpapi.WithSystem(newSystem(cfg.StorageDir(), b.Unit)), httpapi.WithDeps(newDeps(func() []string { return instanceModules(master, cl, d) })), httpapi.WithNode(caps),
	}
	// Restart or shut down this machine, and its accounts, updates and kernel: every core (master or node), on
	// its web UI and on the engine the master reaches; never a module.
	hostPower := powerOf(&power.Switch{Simulated: mock})
	if !b.Daemon() {
		opts = append(opts, httpapi.WithPower(hostPower), httpapi.WithAccounts(newAccounts(cfg.StorageDir())),
			httpapi.WithUpdates(newUpdates(cfg.StorageDir())), httpapi.WithKernel(newKernel(cfg.StorageDir())))
	}

	var extraCards []provider.Provider
	var bk *backup.Service
	var starts []func()
	// What this daemon owns and the master keeps a copy of.
	syncs := modules.NewSyncSet()
	var base baseline
	if hasDisks {
		var o []httpapi.Option
		o, base = newBaseline(st, ps, cfg, func(ev types.KernelEvent) {
			if bk != nil {
				bk.Note(kernlog.Note(ev))
			}
		})
		opts = append(opts, o...)
		extraCards = append(extraCards, base.ds)
		starts = append(starts, base.start)
	}
	if b.Cap == node.Storage {
		var o []httpapi.Option
		var start func()
		var sv *storage.Service
		o, bk, sv, start = newStorageCapability(st, ps, cfg, base, moduleChanged)
		opts = append(opts, o...)
		starts = append(starts, start)
		syncs.Add(modules.Backups, "backups", bk.Sync())
		syncs.Add(modules.Storage, "scrub-schedules", sv.SchedulesSync())
		syncs.Add(modules.Storage, "snapshot-policies", sv.PoliciesSync())
	}
	if b.Cap == node.Containers {
		o, start := newContainersCapability(mock, d.name != b.Name, filepath.Join(cfg.StorageDir(), "containers"))
		opts = append(opts, o)
		starts = append(starts, start)
	}

	// The master's node registry comes before the gateway: its host-only
	// loop stands back while a network daemon on this host runs the router.
	if master {
		cl = newMasterCluster(d.root, cfg.StorageDir(), caps, moduleChanged, func() { st.Notify("node") }, hostPower)
	}
	var gw *gateway.Service
	if hostNet {
		// The core's host-only loop stands back while a network daemon on
		// this host answers: on the master the cluster knows it; on a
		// joined node the core links its own modules (modproxy.go).
		var yield func() bool
		if cl != nil {
			yield = func() bool { return cl.LocalServes(node.Network) }
		} else if b.Unit == Core.Unit {
			yield = func() bool { return localModuleOnline(caps, node.Network) }
		}
		gw = newGateway(cfg.StorageDir(), b.Cap != node.Network, yield, moduleChanged)
		if b.Cap == node.Network {
			syncs.Add(modules.Network, "gateway", gw.Sync())
		}
		opts = append(opts, httpapi.WithGateway(gw))
		go gw.Run(context.Background(), time.Minute)
	}
	kick := startCollectors(context.Background(), st, ps, cfg, d.ownsHost, hasDisks, b.Cap == node.Storage, extraCards...)
	for _, start := range starts {
		start()
	}
	opts = append(opts, httpapi.WithRefresh(kick.Now))

	spa, err := assets.FS()
	if err != nil {
		log.Fatalf("load embedded SPA: %v (run `make build` first)", err)
	}
	if !master {
		// A domain daemon (gRPC only, reached by its core) or cortex-core as
		// a node (its web UI on -http, reached by the master over gRPC).
		opts = append(opts, httpapi.WithModules(newModules(ps, gw, bk, nil, caps, moduleChanged)))
		runDaemon(b, self, caps, hostname, d, cfg.StorageDir(), st, ps, spa, verifier, skipAuth, opts, syncs)
		return
	}

	// The master's own host answers Status over gRPC on its unix socket like
	// a daemon.
	if err := cl.StartLocal(&agentsrv.Server{Name: rpc.LocalNode, Hostname: hostname, Self: self,
		Baseline: caps.Baseline(), Started: time.Now(), Telemetry: st.Telemetry, Specs: hostSpecs, LiveHostname: os.Hostname}); err != nil {
		log.Printf("cluster: local node: %v", err)
	}
	go cl.Run(context.Background())
	warmMirrored(st, ps, storageCards)
	go mirrorCards(context.Background(), func(ctx context.Context, path string) ([]byte, bool, error) {
		return cl.Get(ctx, node.Storage, path)
	}, st, storageCards, 15*time.Second)
	var served *webserver.Server // join commands pin its key (set before Serve)
	mv := moves.New(filepath.Join(cfg.StorageDir(), "moves"), cl, moves.DefaultTimes)
	mv.Run()
	opts = append(opts, httpapi.WithCluster(cl), httpapi.WithMoves(mv), httpapi.WithModules(newModules(ps, gw, bk, cl, caps, moduleChanged)),
		httpapi.WithCertPin(func() string {
			if served == nil {
				return ""
			}
			return served.CertPin()
		}),
		httpapi.WithWebServer(func() *webserver.Server { return served }))
	ws, err := serveUI(cfg.StorageDir(), verifier, skipAuth, func(am *auth.Manager) http.Handler {
		return httpapi.New(st, am, ps, spa, opts...)
	})
	if err != nil {
		log.Fatal(err)
	}
	served = ws
	log.Printf("%s: web UI on %s (skipAuth=%v)", b.Unit, addr, skipAuth)
	if err := ws.Serve(addr); err != nil {
		log.Fatal(err)
	}
}

// serveUI builds the browser-facing web server of a core: the auth manager
// (its cookie Secure as the browser sees the scheme), the engine from build,
// and the webserver around it (https by default, see package webserver).
// Gin trusts no forwarded header itself: in proxy mode the webserver puts the
// client address from a trusted proxy into RemoteAddr, so c.ClientIP() (the
// login limiter) cannot be spoofed.
func serveUI(storage string, verifier sysauth.Verifier, skipAuth bool, build func(*auth.Manager) http.Handler) (*webserver.Server, error) {
	if os.Getenv("GIN_MODE") == "" {
		gin.SetMode(gin.ReleaseMode)
	}
	var ws *webserver.Server
	am, err := auth.Open(filepath.Join(storage, "auth"), verifier, auth.WithSkipAuth(skipAuth),
		auth.WithSecure(func(r *http.Request) bool { return ws.Secure(r) }))
	if err != nil {
		return nil, fmt.Errorf("auth: %w", err)
	}
	h := build(am)
	if e, ok := h.(*gin.Engine); ok {
		if err := e.SetTrustedProxies(nil); err != nil {
			return nil, fmt.Errorf("trusted proxies: %w", err)
		}
	}
	ws, err = webserver.New(storage, h)
	if err != nil {
		return nil, err
	}
	return ws, nil
}

// newMasterCluster builds the master's node registry and records the domain
// daemons installed beside its binary (each reached on its unix socket under
// root, the directory of setup.toml it shares with them; systemd runs it).
func newMasterCluster(root, storage string, caps *capability.Registry, onSave, onChange func(), pw httpapi.Power) *cluster.Service {
	cl, err := newCluster(root, storage, caps, onSave, onChange, pw)
	if err != nil {
		log.Fatalf("cluster: %v", err)
	}
	if dir := installDir(); dir != "" {
		for _, dm := range Daemons {
			if _, err := os.Stat(filepath.Join(dir, dm.Unit)); err != nil {
				continue
			}
			if err := cl.EnsureDaemon(dm.Name, dm.Unit, dm.Cap, dm.Port); err != nil {
				log.Printf("cluster: %v", err)
			}
		}
	}
	return cl
}

// installDir is the directory holding this binary (and its sibling daemons).
func installDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Dir(exe)
}

// runDaemon serves gRPC: its API requests run through this daemon's own
// handlers (no session gate). A node's core takes the master's calls over
// mutual TLS (the caller's certificate is the credential), relays those
// naming one of its modules (daemonRPC) and, with -http, serves the web UI
// behind a login. A module takes only its core's calls, on its unix socket
// (the file mode is the credential), and serves no web page.
func runDaemon(b Binary, self node.Spec, caps *capability.Registry, hostname string, d daemonFlags, storage string, st *store.Store, ps *persist.Store, spa fs.FS, verifier sysauth.Verifier, skipAuth bool, opts []httpapi.Option, syncs *modules.SyncSet) {
	// The internal engine (the master's over mutual TLS, a module's core's on
	// its unix socket) also carries the reconciliation routes; the browser-facing ones never do.
	internalOpts := append(append([]httpapi.Option{}, opts...), httpapi.WithSync(syncs))
	if b.Unit == Core.Unit {
		// A joined node's core renames its machine when the master asks
		// (Nodes > Rename): a core feature, whatever modules the node serves.
		internalOpts = append(internalOpts, httpapi.WithRename((&hostctl.Renamer{}).Set), httpapi.WithRefreshSpecs(machineSpecs.Refresh))
		// The master updates the instance through it (Nodes > Update), every
		// program beside this one.
		if dir, err := joinnode.SelfDir(); err == nil {
			// A node installed when its units ran as root moves itself to
			// the service user.
			joinnode.DropRoot(context.Background(), d.name, dir, "/etc/systemd/system")
			uo := joinnode.UpdateOptions{Node: d.name, Dir: dir}
			internalOpts = append(internalOpts, httpapi.WithNodeModules(&joinnode.Modules{Node: d.name, Dir: dir, Log: log.Printf}))
			internalOpts = append(internalOpts, httpapi.WithSelfUpdate(func(ctx context.Context, req types.NodeUpdateRequest) (func(), error) {
				return joinnode.SelfUpdate(ctx, uo, req)
			}))
		}
	}
	if b.Daemon() {
		spa = nil // its engine answers RPC only
	}
	// The internal engine skips the session gate: the peer certificate (or the
	// socket's file mode) is the credential.
	internal := httpapi.New(st, auth.NewMemory(nil, auth.WithSkipAuth(true)), ps, spa, internalOpts...)
	as := &agentsrv.Server{
		Name: d.name, Hostname: hostname, Self: self, Baseline: caps.Baseline(), Handler: internal, Started: time.Now(), Telemetry: st.Telemetry,
		Datasets: syncs.Versions, Specs: hostSpecs, Build: selfBuild, LiveHostname: os.Hostname,
		MasterFile: filepath.Join(storage, "master.json"),
	}
	srv, ln, where, rl := serveRPC(b, d, storage, as)
	// A node's core is the master of its machine: it links the modules
	// installed beside it (the gateway yields to a running network module),
	// mirrors their cards into its state and, below, relays their pages.
	var mp *moduleProxy
	if rl != nil {
		if mods := moduleNames(filepath.Dir(d.root), d.name); len(mods) > 0 {
			mp = newModuleProxy(d.name, caps, mods, rl.client)
			go mp.watch(context.Background(), rl.status, moduleWatchEvery)
			if mp.mods[node.Storage] {
				go mirrorCards(context.Background(), mp.getter(node.Storage), st, storageCards, moduleWatchEvery)
			}
		}
	}
	if d.http != "" {
		uiOpts := append([]httpapi.Option{}, opts...)
		uiOpts = append(uiOpts, httpapi.WithMembership(func() types.Membership { return membership(as, d.name, caps, time.Now(), localModules(d, rl)) }))
		// A node's core serves the pages of the modules beside it too.
		if mp != nil {
			uiOpts = append(uiOpts, httpapi.WithLocalModules(mp))
		}
		var nodeWS *webserver.Server // the security page's server (set before Serve)
		uiOpts = append(uiOpts, httpapi.WithWebServer(func() *webserver.Server { return nodeWS }))
		ws, err := serveUI(storage, verifier, skipAuth, func(am *auth.Manager) http.Handler {
			return httpapi.New(st, am, ps, spa, uiOpts...)
		})
		if err != nil {
			log.Fatal(err)
		}
		nodeWS = ws
		go func() { log.Fatal(ws.Serve(d.http)) }()
		log.Printf("%s: web UI on %s", b.Unit, d.http)
	}
	log.Printf("%s %s: serving %s", b.Unit, d.name, where)
	log.Fatal(srv.Serve(ln))
}

// serveRPC is the gRPC server of daemon b and where it listens: a module on
// its unix socket under d.root (no certificate, never a TCP port, -listen
// ignored); a node's core on d.listen with mutual TLS, relaying to its
// modules (rl, nil for a module).
func serveRPC(b Binary, d daemonFlags, storage string, as rpc.AgentServer) (srv *grpc.Server, ln net.Listener, where string, rl *relay) {
	if b.Daemon() {
		sock := cluster.LocalSocket(d.root, d.name)
		ln, err := rpc.ListenLocal(sock)
		if err != nil {
			log.Fatalf("%s: listen %s: %v", b.Unit, sock, err)
		}
		return rpc.NewLocalServer(as), ln, "its core on " + sock, nil
	}
	pkiDir := d.pki
	if pkiDir == "" {
		pkiDir = filepath.Join(storage, "agents", d.name, "pki")
	}
	pair, pool, err := pki.Load(pkiDir)
	if err != nil {
		log.Fatalf("%s: certificates in %s: %v (the master writes them when the node joins)", b.Unit, pkiDir, err)
	}
	rpcOpts, rl := daemonRPC(b, d)
	ln, err = net.Listen("tcp", d.listen)
	if err != nil {
		log.Fatalf("%s: listen %s: %v", b.Unit, d.listen, err)
	}
	return rpc.NewServer(pki.ServerConfig(pair, pool), as, rpcOpts...), ln, "the master on " + d.listen + " (mutual TLS)", rl
}

// storageCards are the dashboard cards the storage daemon collects.
var storageCards = []types.CardId{types.CardFilesystems, types.CardScrub, types.CardSnapshots, types.CardMounts}

// mirrorCards keeps this core's copy of the cards a daemon collects (the
// storage daemon's pool cards), so the dashboard, System Health and the
// Storage pages read them from the core's own state: fetched with get (the
// daemon's GET, over gRPC) every interval. The master's core does it for the
// cluster's default storage daemon, a node's core for the module beside it.
// While no daemon answers (get reports !ok), the last copy stays, with its
// own timestamps.
func mirrorCards(ctx context.Context, get func(ctx context.Context, path string) ([]byte, bool, error), st *store.Store, ids []types.CardId, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		body, ok, err := get(cctx, "/api/state")
		cancel()
		if err != nil {
			log.Printf("cards: %v", err)
		}
		if ok {
			var state struct {
				Cards map[types.CardId]struct {
					Data    json.RawMessage `json:"data"`
					LastRun string          `json:"lastRun"`
					LastOK  string          `json:"lastOK"`
					LastErr string          `json:"lastErr,omitempty"`
				} `json:"cards"`
			}
			if json.Unmarshal(body, &state) == nil {
				for _, id := range ids {
					if slot, found := state.Cards[id]; found {
						st.SetCard(id, types.CardSlot{Data: slot.Data, LastRun: slot.LastRun, LastOK: slot.LastOK, LastErr: slot.LastErr})
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// warmMirrored seeds the mirrored cards from the datasets their daemon
// persists in the shared storage dir, so a restarted master shows them at
// once (read only: the daemon owns those files).
func warmMirrored(st *store.Store, ps *persist.Store, ids []types.CardId) {
	for _, id := range ids {
		if samples, _ := ps.ReadSamples(string(id)); len(samples) > 0 {
			last := samples[len(samples)-1]
			st.SetCard(id, types.CardSlot{Data: json.RawMessage(last.Data), LastRun: last.T, LastOK: last.T})
		} else if sm, ok, _ := ps.ReadState(string(id)); ok {
			st.SetCard(id, types.CardSlot{Data: json.RawMessage(sm.Data), LastRun: sm.T, LastOK: sm.T})
		}
	}
}

// isLoopback reports whether the listen address addr binds only a loopback
// interface. An empty host (":8080") binds every interface.
func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
