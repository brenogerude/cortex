// internal/containers/containers.go - the Containers page: what runs in
// Docker on this machine, grouped by Compose project. lib/docker talks to
// the engine; control.go changes containers.
//
// Reading must never start Docker: where systemd socket-activates it
// (docker.socket), opening the socket starts a Docker that was stopped on
// purpose. So Deps.Stopped asks systemd before the socket is opened.
package containers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/hostfile"
	"cortex/api/internal/types"
	"cortex/api/lib/docker"
)

// ErrNotFound: no such container, or no such variable in it.
var ErrNotFound = errors.New("not found")

// Labels Compose puts on what it creates.
const (
	labelProject = "com.docker.compose.project"
	labelService = "com.docker.compose.service"
	labelDir     = "com.docker.compose.project.working_dir"
	labelDepends = "com.docker.compose.depends_on"
	labelHash    = "com.docker.compose.config-hash"
)

// portainerDir is where Portainer keeps the Compose files it deploys.
const portainerDir = "/data/compose/"

// Deps is what the service needs from the host.
type Deps struct {
	Client *docker.Client
	// Installed reports whether Docker is on this machine.
	Installed func() bool
	// Stopped reports a Docker service that systemd knows and is not running.
	Stopped func(ctx context.Context) bool
	// Grant gives this user access to the socket; it returns why it cannot.
	// nil: not attempted.
	Grant func(ctx context.Context) error
	// Dir is where settings, stacks and the audit log are kept.
	Dir string
	// Exec runs a command to its end.
	Exec func(ctx context.Context, argv []string) (stdout, stderr string, err error)
	// Runner runs deploys outside Cortex, so a restart does not stop them.
	Runner Runner
	// Host is what a deploy is checked against.
	Host Host
	// Root goes before a command that needs to be root.
	Root []string
	// Copier copies folders to another machine; nil: rsync.
	Copier Copier
	// CanCopy reports whether this machine can copy folders.
	CanCopy func() bool
	// Edit works on files of this machine as root; nil: it cannot.
	Edit func(ctx context.Context, q hostfile.Request) (hostfile.Answer, error)
	// Own are folders of Cortex, which the file editor never opens.
	Own []string
}

// Service reads the engine.
type Service struct {
	d Deps

	mu      sync.Mutex
	readers map[chan types.ContainersData]bool
	last    types.ContainersData // what the readers got last
	have    bool                 // last holds an answer of the running watch
	stop    context.CancelFunc
	wake    func() // reads the page again now; nil when nobody watches

	users   map[chan types.ContainerUsage]bool // who follows the usage
	stopUse context.CancelFunc
	sizes   map[string]sized
	files   sync.Mutex          // settings.json and audit.log
	jobs    map[string]*job     // the last one of each stack, by name
	crashes map[string]*crashes // by container id
	found   *found              // what the registries have; nil until read
	asking  sync.Mutex          // held while the registries are asked
	edits   sync.Mutex          // held while a file is changed
}

// UnitStopped reads `systemctl show docker.service` (LoadState and
// ActiveState): a unit systemd knows that is not running. A Docker systemd
// does not know (another package's unit) is asked on its socket instead.
func UnitStopped(show string) bool {
	loaded, down := false, false
	for _, l := range strings.Fields(show) {
		loaded = loaded || l == "LoadState=loaded"
		down = down || l == "ActiveState=inactive" || l == "ActiveState=failed"
	}
	return loaded && down
}

func New(d Deps) *Service {
	return &Service{d: d, readers: map[chan types.ContainersData]bool{}, users: map[chan types.ContainerUsage]bool{}, sizes: map[string]sized{}, jobs: map[string]*job{}}
}

// engine reads whether Docker answers; nil error only when it runs.
func (s *Service) engine(ctx context.Context) (types.ContainerEngine, error) {
	if !s.d.Installed() {
		return types.ContainerEngine{State: types.EngineMissing}, docker.ErrDown
	}
	if s.d.Stopped(ctx) {
		return types.ContainerEngine{State: types.EngineStopped}, docker.ErrDown
	}
	v, err := s.d.Client.Version(ctx)
	switch {
	case err == nil:
		return types.ContainerEngine{State: types.EngineRunning, Version: v.Version}, nil
	case errors.Is(err, docker.ErrDenied):
		e := types.ContainerEngine{State: types.EngineDenied}
		if s.d.Grant != nil {
			if gerr := s.d.Grant(ctx); gerr != nil {
				e.Error = gerr.Error()
			}
		}
		return e, err
	}
	return types.ContainerEngine{State: types.EngineStopped, Error: err.Error()}, err
}

// Data reads the engine and every container. An engine that cannot be read
// is an answer (Engine.State), not an error.
func (s *Service) Data(ctx context.Context) types.ContainersData {
	out := types.ContainersData{Stacks: []types.ContainerStack{}, Containers: []types.Container{}}
	var err error
	if out.Engine, err = s.engine(ctx); err != nil {
		return out
	}
	list, err := s.d.Client.Containers(ctx)
	if err != nil {
		out.Engine.Error = err.Error()
		return out
	}
	names := map[string]string{}
	for _, c := range list {
		names[c.ID] = name(c)
	}
	stacks := s.kept()
	marked := s.settings().Protected
	update, back := s.newer(ctx, list)
	out.UpdatesAt, out.UpdatesFailed = s.newest().At, s.newest().Failed
	away := s.away()
	for _, c := range list {
		v := view(c, names)
		v.MovedTo = away[c.ID]
		v.Protected = protected(marked, v)
		v.Attention = s.attention(ctx, v)
		v.Image, v.Update = s.imageName(ctx, c), update[c.ID]
		if v.Stack != "" {
			st := stacks[v.Stack]
			other := c.Labels[labelDir] != s.stackDir(v.Stack) && !deployedSince(st.Job, c.Created)
			st.Portainer = st.Portainer || other && strings.HasPrefix(c.Labels[labelDir]+"/", portainerDir)
			st.Outside = st.Outside || st.Managed && other
			stacks[v.Stack] = st
		}
		out.Containers = append(out.Containers, v)
	}
	for n, st := range stacks {
		st.Name, st.Back = n, back[n]
		if st.Job == nil {
			st.Job = s.jobOf(n)
		}
		out.Stacks = append(out.Stacks, st)
	}
	sort.Slice(out.Stacks, func(i, j int) bool { return out.Stacks[i].Name < out.Stacks[j].Name })
	sort.Slice(out.Containers, func(i, j int) bool { return out.Containers[i].Name < out.Containers[j].Name })
	return out
}

// deployedSince: Cortex deployed the stack after this container was made, and
// Compose found nothing to change in it. Its labels still name the old tool.
func deployedSince(j *types.StackJob, created int64) bool {
	if j == nil || !deploys(j.Action) || j.State != "done" {
		return false
	}
	at, err := time.Parse(time.RFC3339, j.At)
	return err == nil && created > 0 && created < at.Unix()
}

func name(c docker.Container) string {
	// Names also holds link aliases (/other/alias); its own has one slash.
	for _, n := range c.Names {
		if n = strings.TrimPrefix(n, "/"); n != "" && !strings.Contains(n, "/") {
			return n
		}
	}
	return short(c.ID)
}

func short(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

var (
	exitRe   = regexp.MustCompile(`^(?:Exited|Restarting) \((\d+)\)`)
	healthRe = regexp.MustCompile(`\((healthy|unhealthy|health: starting)\)`)
)

// view turns the engine's list entry into ours. names maps ids to names.
func view(c docker.Container, names map[string]string) types.Container {
	v := types.Container{
		ID: c.ID, Name: name(c), Image: c.Image, Stack: c.Labels[labelProject], Service: c.Labels[labelService],
		State: c.State, Status: c.Status, Ports: ports(c.Ports), Mounts: []types.ContainerMount{}, Networks: []types.ContainerNetwork{},
		HostNetwork: c.HostConfig.NetworkMode == "host",
	}
	if m := exitRe.FindStringSubmatch(c.Status); m != nil {
		v.ExitCode, _ = strconv.Atoi(m[1])
	}
	if m := healthRe.FindStringSubmatch(c.Status); m != nil {
		v.Health = strings.TrimPrefix(m[1], "health: ")
	}
	if id, ok := strings.CutPrefix(c.HostConfig.NetworkMode, "container:"); ok {
		if v.NetworkOf = names[id]; v.NetworkOf == "" {
			v.NetworkOf = short(id) // a container that is gone
		}
	}
	for _, m := range c.Mounts {
		src := m.Source
		if m.Type == "volume" {
			src = m.Name
		}
		v.Mounts = append(v.Mounts, types.ContainerMount{Kind: m.Type, Source: src, Target: m.Destination, ReadOnly: !m.RW})
	}
	sort.Slice(v.Mounts, func(i, j int) bool { return v.Mounts[i].Target < v.Mounts[j].Target })
	if !v.HostNetwork && v.NetworkOf == "" {
		for n, e := range c.NetworkSettings.Networks {
			v.Networks = append(v.Networks, types.ContainerNetwork{Name: n, Address: e.IPAddress})
		}
		sort.Slice(v.Networks, func(i, j int) bool { return v.Networks[i].Name < v.Networks[j].Name })
	}
	return v
}

// ports lists the published ports once each: the engine reports one entry
// for IPv4 and one for IPv6.
func ports(in []docker.Port) []types.ContainerPort {
	out := []types.ContainerPort{}
	for _, p := range in {
		if p.PublicPort == 0 {
			continue
		}
		addr := p.IP
		switch addr {
		case "0.0.0.0", "::":
			addr = ""
		case "::1":
			addr = "127.0.0.1"
		}
		v := types.ContainerPort{Address: addr, Host: p.PublicPort, Container: p.PrivatePort, Proto: p.Type}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Host != b.Host {
			return a.Host < b.Host
		}
		return a.Proto+a.Address < b.Proto+b.Address
	})
	return out
}

// Exit codes of a container told to stop: 143 ended on SIGTERM; 137 was
// killed, by docker stop after its grace period or for memory.
const (
	exitTerm = 143
	exitKill = 137
)

// endpointRe is how Docker opens a network error: which endpoint of which
// container failed, before the reason.
var endpointRe = regexp.MustCompile(`^.*\([0-9a-f]{64}\): `)

// attention says what is wrong with a container, "" when nothing is.
func (s *Service) attention(ctx context.Context, c types.Container) string {
	switch {
	case c.MovedTo != "":
		return ""
	case c.State == "restarting":
		return "Keeps restarting, last exit code " + strconv.Itoa(c.ExitCode)
	case c.State == "dead":
		return "Docker could not remove it completely"
	case c.State == "running" && s.looping(c) != "":
		return s.looping(c)
	case c.State == "running" && c.Health == "unhealthy":
		return "Runs, but its health check fails"
	case c.State == "created":
		// Made and never ran. Only Docker's record tells one it could not
		// start from one nobody started.
		rec, _, err := s.record(ctx, c.ID)
		if err != nil || rec.State.Error == "" {
			return ""
		}
		return "Could not start: " + endpointRe.ReplaceAllString(rec.State.Error, "")
	case c.State != "exited" || c.ExitCode == 0 || c.ExitCode == exitTerm:
		return ""
	case c.ExitCode == exitKill:
		if rec, _, err := s.record(ctx, c.ID); err != nil || !rec.State.OOMKilled {
			return ""
		}
		return "Killed: it ran out of memory"
	}
	return "Stopped with exit code " + strconv.Itoa(c.ExitCode)
}

// record is the part of an inspect answer Cortex reads.
type record struct {
	ID    string `json:"Id"`
	Path  string
	Args  []string
	State struct {
		OOMKilled             bool
		StartedAt, FinishedAt string
		Error                 string // why its last start failed
		Running               bool
		ExitCode              int
	}
	RestartCount int
	Config       struct {
		Image      string
		Tty        bool
		Env        []string
		User       string
		Cmd        []string
		Entrypoint []string
	}
	HostConfig struct {
		Privileged    bool
		RestartPolicy struct {
			Name              string
			MaximumRetryCount int
		}
	}
}

func (s *Service) record(ctx context.Context, id string) (record, json.RawMessage, error) {
	raw, err := s.d.Client.Inspect(ctx, id)
	if err != nil {
		if errors.Is(err, docker.ErrNotFound) {
			err = ErrNotFound
		}
		return record{}, nil, err
	}
	var r record
	return r, raw, json.Unmarshal(raw, &r)
}

// runs reads whether a container runs, and has a terminal, from its record.
func runs(raw json.RawMessage) (running, tty bool) {
	var r record
	_ = json.Unmarshal(raw, &r)
	return r.State.Running, r.Config.Tty
}

// readable is an error when Docker cannot be read without starting it.
func (s *Service) readable(ctx context.Context) error {
	_, err := s.engine(ctx)
	return err
}

// Detail is one container's full record, secrets taken out.
func (s *Service) Detail(ctx context.Context, id string) (types.ContainerDetail, error) {
	if err := s.readable(ctx); err != nil {
		return types.ContainerDetail{}, err
	}
	r, raw, err := s.record(ctx, id)
	if err != nil {
		return types.ContainerDetail{}, err
	}
	return detail(r, raw)
}

// Secret is the value of one environment variable of container id.
func (s *Service) Secret(ctx context.Context, id, variable string) (types.ContainerSecret, error) {
	if err := s.readable(ctx); err != nil {
		return types.ContainerSecret{}, err
	}
	r, _, err := s.record(ctx, id)
	if err != nil {
		return types.ContainerSecret{}, err
	}
	for _, e := range r.Config.Env {
		if k, v, _ := strings.Cut(e, "="); k == variable {
			return types.ContainerSecret{Value: v}, nil
		}
	}
	return types.ContainerSecret{}, ErrNotFound
}

// ---- live --------------------------------------------------------------

const (
	// settle groups a burst of events (a stack starting) into one read.
	settle = 300 * time.Millisecond
	// refresh rereads the sentences that age ("Up 3 minutes"), and notices
	// an engine that came back.
	refresh = 20 * time.Second
	// rewatch is the pause before following the events again.
	rewatch = 5 * time.Second
	// readTimeout bounds one read of the engine.
	readTimeout = 15 * time.Second
)

// Subscribe follows the page: the channel gets the current data, then every
// change. The engine is watched only while someone is subscribed.
func (s *Service) Subscribe() (<-chan types.ContainersData, func()) {
	ch := make(chan types.ContainersData, 1)
	s.mu.Lock()
	s.readers[ch] = true
	if s.have {
		ch <- s.last
	}
	if s.stop == nil {
		ctx, cancel := context.WithCancel(context.Background())
		s.stop = cancel
		go s.watch(ctx)
	}
	s.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			delete(s.readers, ch)
			if len(s.readers) == 0 {
				s.stop()
				s.stop, s.have = nil, false
			}
		})
	}
}

func (s *Service) watch(ctx context.Context) {
	poke := make(chan struct{}, 1)
	wake := func() {
		select {
		case poke <- struct{}{}:
		default:
		}
	}
	s.mu.Lock()
	s.wake = wake
	s.mu.Unlock()
	watching := make(chan struct{}, 1) // holds a token while events are followed
	t := time.NewTicker(refresh)
	defer t.Stop()
	for {
		rctx, cancel := context.WithTimeout(ctx, readTimeout)
		data := s.Data(rctx)
		cancel()
		if !s.publish(ctx, data) {
			return
		}
		if data.Engine.State == types.EngineRunning {
			select {
			case watching <- struct{}{}:
				go func() {
					err := s.d.Client.Watch(ctx, wake)
					if ctx.Err() == nil {
						log.Printf("containers: events: %v", err)
						wake() // the engine hung up: show it now
						select {
						case <-ctx.Done():
						case <-time.After(rewatch):
						}
					}
					<-watching
					wake() // follow it again if it is back
				}()
			default:
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-poke:
			select {
			case <-ctx.Done():
				return
			case <-time.After(settle):
			}
			select { // what came meanwhile is in the next read
			case <-poke:
			default:
			}
		}
	}
}

// reread has the page read again: for a change Docker sends no event for.
func (s *Service) reread() {
	s.mu.Lock()
	wake := s.wake
	s.mu.Unlock()
	if wake != nil {
		wake()
	}
}

// publish hands data to every reader, replacing one it has not read yet.
// false: this watch ended.
func (s *Service) publish(ctx context.Context, data types.ContainersData) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return false
	}
	s.last, s.have = data, true
	for ch := range s.readers {
		select {
		case <-ch:
		default:
		}
		ch <- data
	}
	return true
}
