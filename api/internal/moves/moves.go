// Package moves moves a stack from one machine of the cluster to another.
// It runs on the master, which is the only one both machines know. Each
// machine's containers module does its part when asked
// (containers/move_*.go); this decides what comes next, carries the copy
// between them and goes back when something fails.
//
// A move is kept in <dir>/<id>.json after every step, so it goes on where it
// was when Cortex restarts. Every step can run twice. Neither the Compose
// file nor a variable is in it: the target has them from the start.
package moves

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/types"
	"cortex/api/pkg/shared/node"
	"cortex/api/pkg/shared/rpc"
)

var (
	ErrNotFound = errors.New("no such move")
	ErrConfirm  = errors.New("needs confirmation")
)

// Cluster reaches the machines (cluster.Service).
type Cluster interface {
	Daemon(name string) (*rpc.Client, *types.AgentInfo, bool)
	Serving(c node.Capability) []string
}

// Times is how long things may take; tests use short ones.
type Times struct {
	Poll   time.Duration // between two questions about a job
	Steady time.Duration // how long a started stack must stay healthy
	Wait   time.Duration // how long it may take to get there
	Lost   time.Duration // how long a machine may be away with the source stopped
	Retry  time.Duration // the first pause before trying again
}

// DefaultTimes are the real ones.
var DefaultTimes = Times{Poll: time.Second, Steady: 8 * time.Second, Wait: 3 * time.Minute, Lost: 5 * time.Minute, Retry: 2 * time.Second}

// Service holds every move.
type Service struct {
	dir string
	c   Cluster
	t   Times

	mu   sync.Mutex
	list map[string]*move
}

// move is one move and what runs it.
type move struct {
	kept
	stop  context.CancelFunc // nil: nothing runs
	ended chan struct{}      // closed when what stop ends has ended
	wake  chan struct{}      // the user said to switch over
	fresh time.Time          // when the last pass ended
}

// kept is the file of a move.
type kept struct {
	types.Move
	Confirm bool `json:"confirm,omitempty"` // the user typed the name
	// Then is the state after going back: failed or canceled.
	Then string `json:"then,omitempty"`
	Job  string `json:"job,omitempty"` // the target's job of this step
}

// New reads the moves in dir. Run goes on with them.
func New(dir string, c Cluster, t Times) *Service {
	s := &Service{dir: dir, c: c, t: t, list: map[string]*move{}}
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		m := &move{wake: make(chan struct{}, 1)}
		if err == nil {
			err = json.Unmarshal(b, &m.kept)
		}
		if err != nil || m.ID == "" {
			log.Printf("moves: %s: %v", f, err)
			continue
		}
		s.list[m.ID] = m
	}
	return s
}

// Run goes on with the moves a restart interrupted.
func (s *Service) Run() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.list {
		if active(m.State) {
			s.goLocked(m)
		}
	}
}

// active: something runs, or waits for the user with a copy that gets old.
func active(state string) bool {
	return slices.Contains([]string{"copying", "ready", "switching", "finishing", "returning"}, state)
}

// List is every move, newest first.
func (s *Service) List() types.Moves {
	out := types.Moves{Moves: []types.Move{}, Machines: []types.MoveMachine{}}
	for _, n := range s.c.Serving(node.Containers) {
		_, _, on := s.c.Daemon(n)
		out.Machines = append(out.Machines, types.MoveMachine{Name: n, Host: s.host(n), Online: on})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.list {
		out.Moves = append(out.Moves, clone(m.Move))
	}
	slices.SortFunc(out.Moves, func(a, b types.Move) int { return strings.Compare(b.At+b.ID, a.At+a.ID) })
	return out
}

func clone(m types.Move) types.Move {
	m.Copies, m.Lines = append([]types.MoveCopy{}, m.Copies...), append([]string{}, m.Lines...)
	return m
}

// ---- before a move ---------------------------------------------------------

// Look asks the source what would move.
func (s *Service) Look(ctx context.Context, p types.MovePlan) (types.MoveSource, error) {
	var v types.MoveSource
	err := s.ask(ctx, p.From, "POST", "/look", p.What, &v)
	var no refusal
	if len(p.What.Services) > 0 && errors.As(err, &no) && no.code == http.StatusBadRequest {
		return v, s.old(p.From) // see types.MoveWhat
	}
	return v, err
}

// Sizes asks the source how large folders are.
func (s *Service) Sizes(ctx context.Context, from string, p types.MovePaths) (types.MoveSizes, error) {
	var v types.MoveSizes
	return v, s.ask(ctx, from, "POST", "/sizes", p, &v)
}

// Check asks the target whether the plan works there.
func (s *Service) Check(ctx context.Context, p types.MovePlan) (types.MoveCheck, error) {
	var v types.MoveCheck
	return v, s.ask(ctx, p.To, "POST", "/check", p, &v)
}

// Pointers asks every machine who uses the old address.
func (s *Service) Pointers(ctx context.Context, p types.MovePlan) (types.MovePointers, error) {
	out := types.MovePointers{Pointers: []types.MovePointer{}}
	var ports []int
	for _, v := range p.Ports {
		a, b, span := strings.Cut(v.Published, "-")
		first, _ := strconv.Atoi(a)
		last := first
		if span {
			last, _ = strconv.Atoi(b)
		}
		for n := first; n > 0 && n <= last && len(ports) < 500; n++ {
			ports = append(ports, n)
		}
	}
	for _, n := range s.c.Serving(node.Containers) {
		hosts := slices.Clone(p.Old)
		if n == p.From {
			hosts = append(hosts, "host.docker.internal", "172.17.0.1")
		}
		var v types.MovePointers
		if err := s.ask(ctx, n, "POST", "/pointers", types.MoveLookup{Hosts: hosts, Ports: ports}, &v); err != nil {
			if lost(err) {
				continue // a machine that is off is not a reason to stop
			}
			return out, err
		}
		for _, q := range v.Pointers {
			q.Node = n
			out.Pointers = append(out.Pointers, q)
		}
	}
	return out, nil
}

// Start begins a move. The target has the files when it returns.
func (s *Service) Start(ctx context.Context, p types.MovePlan) (types.Move, error) {
	if p.From == p.To {
		return types.Move{}, errors.New("pick another machine")
	}
	src, err := s.Look(ctx, p)
	if err != nil {
		return types.Move{}, err
	}
	for _, n := range src.Notes {
		if n.Stop {
			return types.Move{}, errors.New(strings.TrimSpace(n.Service + " " + n.Text))
		}
	}
	if src.Confirm && p.Confirm != src.Name {
		return types.Move{}, fmt.Errorf("%w: type %s to move a protected container", ErrConfirm, src.Name)
	}
	if !slices.ContainsFunc(src.Services, func(v types.MoveService) bool { return !v.Moves }) {
		p.What.Services = nil // all of them: its networks and files go too
	}
	m := &move{wake: make(chan struct{}, 1)}
	m.Copies = []types.MoveCopy{}
	for _, v := range src.Mounts {
		if v.System {
			continue
		}
		i := slices.IndexFunc(p.Choices, func(c types.MoveChoice) bool { return c.Source == v.Source })
		if i < 0 || p.Choices[i].How == "" {
			return types.Move{}, fmt.Errorf("choose what happens to %s", cmp.Or(v.Volume, v.Source))
		}
		c := &p.Choices[i]
		c.Volume, c.File = v.Volume, v.File
		if c.How != "copy" {
			continue
		}
		switch {
		case !src.CanCopy:
			return types.Move{}, fmt.Errorf("%s has no rsync, which copies the files: install it in Dependencies", src.Hostname)
		case v.NoCopy != "" || v.Missing:
			return types.Move{}, fmt.Errorf("%s cannot be copied", cmp.Or(v.Volume, v.Source))
		}
		w := types.MoveCopy{Source: v.Source, Path: c.Path, Volume: v.Volume, File: v.File}
		if v.Volume != "" {
			w.Path = ""
		}
		m.Copies = append(m.Copies, w)
	}
	p.Choices = slices.DeleteFunc(p.Choices, func(c types.MoveChoice) bool {
		return !slices.ContainsFunc(src.Mounts, func(v types.MoveMount) bool { return v.Source == c.Source && !v.System })
	})
	p.Sick = src.Sick

	s.mu.Lock()
	for _, o := range s.list {
		same := o.From == p.From && o.What.Stack == p.What.Stack && o.What.Container == p.What.Container
		if active(o.State) && (same || o.To == p.To && o.Name == p.Name) {
			s.mu.Unlock()
			return types.Move{}, fmt.Errorf("%s is in a move to %s that has not ended", o.Source, o.ToHost)
		}
	}
	var b [8]byte
	_, _ = rand.Read(b[:])
	m.ID, m.From, m.To, m.What, m.Source, m.Name = hex.EncodeToString(b[:]), p.From, p.To, p.What, src.Name, p.Name
	m.FromHost, m.ToHost = s.host(p.From), s.host(p.To)
	m.Clean, m.Auto, m.Wait, m.Sick = p.Clean && len(m.Copies) > 0, p.Auto, p.Wait, src.Sick
	m.Confirm = src.Confirm
	m.State, m.Step, m.At, m.Lines = "copying", stepPull, now(), []string{}
	s.list[m.ID] = m // holds the place while the target takes the files
	s.mu.Unlock()

	if err := s.ask(ctx, p.To, "POST", "/receive", types.MoveBegin{ID: m.ID, Plan: p, Images: src.Images}, nil); err != nil {
		s.mu.Lock()
		delete(s.list, m.ID)
		s.mu.Unlock()
		return types.Move{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sayLocked(m, "%s has the Compose file and the variables", m.ToHost)
	if err := s.saveLocked(m); err != nil {
		return types.Move{}, err
	}
	s.goLocked(m)
	return clone(m.Move), nil
}

// host is what people call the machine of a daemon. Two machines that were
// given the same name are told apart by their daemon's.
func (s *Service) host(name string) string {
	_, info, _ := s.c.Daemon(name)
	if info == nil || info.Hostname == "" {
		return name
	}
	for _, o := range s.c.Serving(node.Containers) {
		if _, other, _ := s.c.Daemon(o); o != name && other != nil && other.Hostname == info.Hostname {
			return info.Hostname + " (" + name + ")"
		}
	}
	return info.Hostname
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// ---- what the user decides -------------------------------------------------

// Act carries out a verb of the user on a move.
func (s *Service) Act(_ context.Context, id, verb string) (types.Move, error) {
	s.mu.Lock()
	m := s.list[id]
	if m == nil {
		s.mu.Unlock()
		return types.Move{}, ErrNotFound
	}
	wrong := func(why string) (types.Move, error) {
		s.mu.Unlock()
		return types.Move{}, errors.New(why)
	}
	switch verb {
	case "switch":
		if m.State != "copying" && m.State != "ready" {
			return wrong("it has switched over already")
		}
		m.Auto, m.Blocked = true, ""
		select {
		case m.wake <- struct{}{}:
		default:
		}
		err := s.saveLocked(m)
		v := clone(m.Move)
		s.mu.Unlock()
		return v, err
	case "cancel":
		if m.State != "copying" && m.State != "ready" {
			return wrong("it has switched over already")
		}
		m.Then, m.Error, m.Blocked = "canceled", "", ""
	case "retry":
		// What a failed end left: see finishing and returning in run.go.
		if m.State != "finishing" && m.State != "returning" {
			return wrong("there is nothing to try again")
		}
	}
	stop, ended := m.stop, m.ended
	s.mu.Unlock()
	if stop != nil {
		stop()
		<-ended
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if m.ended != ended {
		return types.Move{}, errors.New("it is doing that already") // a second click
	}
	if verb == "cancel" {
		m.State, m.Step = "returning", stepDrop
	}
	if err := s.saveLocked(m); err != nil {
		return types.Move{}, err
	}
	s.goLocked(m)
	return clone(m.Move), nil
}

// Forget takes an ended move off the list.
func (s *Service) Forget(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.list[id]
	if m == nil {
		return ErrNotFound
	}
	if active(m.State) {
		return errors.New("it has not ended")
	}
	delete(s.list, id)
	return os.Remove(s.file(id))
}

// ---- keeping ---------------------------------------------------------------

func (s *Service) file(id string) string { return filepath.Join(s.dir, id+".json") }

func (s *Service) saveLocked(m *move) error {
	b, err := json.Marshal(m.kept)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	tmp := s.file(m.ID) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.file(m.ID))
}

// change edits a move and keeps it.
func (s *Service) change(m *move, f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
	if err := s.saveLocked(m); err != nil {
		log.Printf("moves: %s: %v", m.ID, err)
	}
}

// linesKept is how many lines a move keeps.
const linesKept = 300

func (s *Service) sayLocked(m *move, format string, a ...any) {
	m.Lines = append(m.Lines, time.Now().UTC().Format(time.RFC3339)+" "+fmt.Sprintf(format, a...))
	if n := len(m.Lines) - linesKept; n > 0 {
		m.Lines = slices.Delete(m.Lines, 0, n)
	}
}

func (s *Service) say(m *move, format string, a ...any) {
	s.change(m, func() { s.sayLocked(m, format, a...) })
}

// goLocked starts running a move from the step it is at.
func (s *Service) goLocked(m *move) {
	ctx, cancel := context.WithCancel(context.Background())
	m.stop, m.ended = cancel, make(chan struct{})
	ended := m.ended
	go func() {
		defer close(ended)
		defer cancel()
		s.run(ctx, m)
	}()
}

// Close stops what runs here, as a restart would. Nothing is undone.
func (s *Service) Close() {
	s.mu.Lock()
	var wait []chan struct{}
	for _, m := range s.list {
		if m.stop != nil {
			m.stop()
			wait = append(wait, m.ended)
		}
	}
	s.mu.Unlock()
	for _, w := range wait {
		<-w
	}
}
