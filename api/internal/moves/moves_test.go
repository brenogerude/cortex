package moves_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/agentsrv"
	"cortex/api/internal/auth"
	"cortex/api/internal/containers"
	"cortex/api/internal/httpapi"
	"cortex/api/internal/moves"
	"cortex/api/internal/types"
	"cortex/api/pkg/shared/node"
	"cortex/api/pkg/shared/rpc"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "pipe" {
		os.Exit(containers.Pipe(os.Args[2:])) // started by rsync
	}
	gin.SetMode(gin.TestMode)
	containers.DemoPace = 2 * time.Millisecond
	os.Exit(m.Run())
}

// machine is one server: the real containers module on a fake engine, behind
// its real socket.
type machine struct {
	name string
	sv   *containers.Service
	sock string
	cl   *rpc.Client
	srv  interface{ Stop() }

	mu    sync.Mutex
	on    bool
	ran   []string     // commands
	after func(string) // told of each compose job that ended, by its verb
}

func (m *machine) start(t *testing.T) {
	t.Helper()
	ln, err := rpc.ListenLocal(m.sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := rpc.NewLocalServer(&agentsrv.Server{Name: m.name, Started: time.Now(),
		Self:    node.Spec{Role: node.Agent, Capabilities: []node.Capability{node.Containers}},
		Handler: httpapi.New(nil, auth.NewMemory(nil, auth.WithSkipAuth(true)), nil, nil, httpapi.WithContainers(m.sv))})
	go func(ln net.Listener) { _ = srv.Serve(ln) }(ln)
	m.mu.Lock()
	m.srv, m.on = srv, true
	m.mu.Unlock()
}

func (m *machine) cut() {
	m.mu.Lock()
	srv := m.srv
	m.on = false
	m.mu.Unlock()
	srv.Stop()
}

func (m *machine) commands() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return strings.Join(m.ran, "\n")
}

type runner struct {
	containers.Runner
	m *machine
}

func (r runner) Stream(ctx context.Context, key string, argv []string, line func(string), started func(int)) error {
	err := r.Runner.Stream(ctx, key, argv, line, started)
	verb := argv[len(argv)-1]
	for _, v := range []string{"--no-start", "-d", "pull", "down"} {
		if slices.Contains(argv, v) {
			verb = v
		}
	}
	r.m.mu.Lock()
	r.m.ran = append(r.m.ran, strings.Join(argv, " "))
	after := r.m.after
	r.m.mu.Unlock()
	if after != nil {
		after(verb)
	}
	return err
}

type rig struct {
	dir      string
	src, dst *machine
	s        *moves.Service
}

func (r *rig) Daemon(name string) (*rpc.Client, *types.AgentInfo, bool) {
	for _, m := range []*machine{r.src, r.dst} {
		if m.name == name {
			m.mu.Lock()
			defer m.mu.Unlock()
			return m.cl, &types.AgentInfo{Name: name, Hostname: name + "-host"}, m.on
		}
	}
	return nil, nil, false
}
func (r *rig) Serving(node.Capability) []string { return []string{r.src.name, r.dst.name} }

var fast = moves.Times{Poll: 5 * time.Millisecond, Steady: 30 * time.Millisecond, Wait: 3 * time.Second, Lost: 400 * time.Millisecond, Retry: 10 * time.Millisecond}

// newRig is two machines; realFiles has them copy with rsync between real
// folders.
func newRig(t *testing.T, realFiles bool) *rig {
	t.Helper()
	r := &rig{dir: t.TempDir()}
	for i, name := range []string{"one", "two"} {
		m := &machine{name: name}
		d := containers.DemoDeps(filepath.Join(r.dir, name), i == 1)
		d.Runner = runner{d.Runner, m}
		demo := d.Exec
		d.Exec = func(ctx context.Context, argv []string) (string, string, error) {
			m.mu.Lock()
			m.ran = append(m.ran, strings.Join(argv, " "))
			m.mu.Unlock()
			if realFiles && argv[0] != "env" {
				// The rm of a Mac lacks it.
				argv = slices.DeleteFunc(slices.Clone(argv), func(a string) bool { return a == "--one-file-system" })
				out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).Output()
				return string(out), "", err
			}
			return demo(ctx, argv)
		}
		if realFiles {
			d.Copier = nil
		}
		m.sv = containers.New(d)
		run, err := os.MkdirTemp("/tmp", "mv") // a socket's path is short
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(run) })
		m.sock = filepath.Join(run, "s")
		m.start(t)
		if m.cl, err = rpc.DialLocal(m.sock); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { m.cl.Close(); m.cut() })
		if i == 0 {
			r.src = m
		} else {
			r.dst = m
		}
	}
	r.s = moves.New(filepath.Join(r.dir, "moves"), r, fast)
	t.Cleanup(func() { r.s.Close() })
	return r
}

const secret = "hunter2-very-secret"

// deploy puts a stack with a folder and a variable on the first machine.
func (r *rig) deploy(t *testing.T, folder string) {
	t.Helper()
	_, err := r.src.sv.Deploy(t.Context(), types.StackDraft{Name: "notes", Env: "DB_PASSWORD=" + secret + "\n",
		Compose: "services:\n  app:\n    image: notes/app:1\n    ports: [\"8090:80\"]\n    environment:\n      DB_PASSWORD: ${DB_PASSWORD}\n    volumes:\n      - " + folder + ":/data # the notes\n"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	wait(t, "the source to run", func() bool {
		v, err := r.src.sv.JobNow("notes")
		return err == nil && v.Job.State == "done"
	})
}

// plan is what the page sends once everything was chosen.
func (r *rig) plan(t *testing.T, what types.MoveWhat, choose func(types.MoveMount) types.MoveChoice) types.MovePlan {
	t.Helper()
	p := types.MovePlan{From: "one", To: "two", What: what}
	src, err := r.s.Look(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	p.Name, p.Compose, p.Env, p.Ports, p.Auto = src.Name, src.Compose, src.Env, src.Ports, true
	if src.Confirm {
		p.Confirm = src.Name
	}
	for _, m := range src.Mounts {
		if !m.System {
			c := choose(m)
			c.Source, c.Volume, c.File = m.Source, m.Volume, m.File
			p.Choices = append(p.Choices, c)
		}
	}
	return p
}

func copyAll(m types.MoveMount) types.MoveChoice {
	return types.MoveChoice{How: "copy", Path: "/mnt/pool/apps/" + filepath.Base(m.Source)}
}

func wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(3 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("waited too long for %s", what)
}

func (r *rig) move(id string) types.Move {
	for _, m := range r.s.List().Moves {
		if m.ID == id {
			return m
		}
	}
	return types.Move{}
}

func (r *rig) until(t *testing.T, id, state string) types.Move {
	t.Helper()
	var m types.Move
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(3 * time.Millisecond) {
		if m = r.move(id); m.State == state {
			return m
		}
	}
	t.Fatalf("not %s but %s at %s: %s\n%s", state, m.State, m.Step, m.Error+m.Waits, strings.Join(m.Lines, "\n"))
	return m
}

// states is every container of a stack on m, by name.
func states(m *machine, stack string) string {
	var out []string
	for _, c := range m.sv.Data(context.Background()).Containers {
		if c.Stack == stack {
			out = append(out, c.State)
		}
	}
	return strings.Join(slices.Compact(out), ",")
}

func TestMove(t *testing.T) {
	notes := types.MoveWhat{Stack: "notes"}
	for _, tc := range []struct {
		given, when, then string
		auto              bool
		hook              func(t *testing.T, r *rig)            // before it starts
		act               func(t *testing.T, r *rig, id string) // once it runs
		state             string
		src, dst          string // the containers' states at the end
		err               string
	}{
		{given: "two machines that answer", when: "it moves", then: "it runs on the second and is gone from the first", auto: true, state: "finished", dst: "running"},
		{given: "a move that waits for a click", when: "it gets one", then: "it switches over", state: "finished", dst: "running",
			act: func(t *testing.T, r *rig, id string) {
				r.until(t, id, "ready")
				if s := states(r.src, "notes"); s != "running" {
					t.Errorf("the source is %s before the click", s)
				}
				act(t, r, id, "switch")
			}},
		{given: "a move that waits for a click", when: "it is canceled", then: "nothing changed on the first", state: "canceled", src: "running",
			act: func(t *testing.T, r *rig, id string) { r.until(t, id, "ready"); act(t, r, id, "cancel") }},
		{given: "a target where it crashes", when: "it switches over", then: "the first runs again", auto: true, state: "failed", src: "running", err: "does not stay up",
			hook: func(t *testing.T, r *rig) {
				r.dst.after = func(verb string) {
					if verb != "-d" {
						return
					}
					for _, c := range r.dst.sv.Data(context.Background()).Containers {
						if c.Stack == "notes" {
							_ = r.dst.sv.Act(context.Background(), c.ID, "kill", "", "test")
						}
					}
				}
			}},
		{given: "a target that goes dark for a moment while copying", when: "it is back", then: "the move goes on", auto: true, state: "finished", dst: "running",
			hook: func(t *testing.T, r *rig) {
				var once sync.Once
				r.dst.after = func(verb string) {
					if verb == "pull" {
						once.Do(func() { go func() { r.dst.cut(); time.Sleep(700 * time.Millisecond); r.dst.start(t) }() })
					}
				}
			}},
		{given: "a target that dies once the source is stopped", when: "it stays away", then: "the first runs again, and the second's part goes when it is back", auto: true, state: "failed", src: "running", err: "does not answer",
			hook: func(t *testing.T, r *rig) {
				var once sync.Once
				r.dst.after = func(verb string) {
					if verb == "-d" {
						once.Do(func() { go r.dst.cut() })
					}
				}
			},
			act: func(t *testing.T, r *rig, id string) {
				wait(t, "the source to run again", func() bool {
					m := r.move(id)
					return m.DownAt != "" && m.State == "returning" && states(r.src, "notes") == "running"
				})
				r.dst.start(t)
			}},
	} {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			r := newRig(t, false)
			r.deploy(t, "/mnt/pool/notes")
			if tc.hook != nil {
				tc.hook(t, r)
			}
			p := r.plan(t, notes, copyAll)
			p.Auto = tc.auto
			m, err := r.s.Start(t.Context(), p)
			if err != nil {
				t.Fatal(err)
			}
			if tc.act != nil {
				tc.act(t, r, m.ID)
			}
			m = r.until(t, m.ID, tc.state)
			if !strings.Contains(m.Error, tc.err) || tc.err == "" && m.Error != "" {
				t.Errorf("error %q", m.Error)
			}
			if s, d := states(r.src, "notes"), states(r.dst, "notes"); s != tc.src || d != tc.dst {
				t.Errorf("source %q, target %q\n%s", s, d, strings.Join(m.Lines, "\n"))
			}
			if _, err := r.src.sv.Files("notes"); (err == nil) != (tc.src != "") {
				t.Errorf("the source's files: %v", err)
			}
			if tc.dst != "" {
				f, err := r.dst.sv.Files("notes")
				if err != nil || !strings.Contains(f.Compose, "- /mnt/pool/apps/notes:/data # the notes") || !strings.Contains(f.Env, secret) {
					t.Errorf("the target's files: %v\n%s", err, f.Compose)
				}
			}
			noSecret(t, filepath.Join(r.dir, "moves"))
			if log := strings.Join(m.Lines, "\n"); !strings.Contains(log, "Copied the folders in ") || strings.Contains(log, "in 0") {
				t.Errorf("the log does not say how long the files took:\n%s", log)
			}
		})
	}
}

// TestPortTaken: a port the user said they would free keeps the source
// running until it is free.
func TestPortTaken(t *testing.T) {
	r := newRig(t, false)
	r.deploy(t, "/mnt/pool/notes")
	if _, err := r.dst.sv.Deploy(t.Context(), types.StackDraft{Name: "web", Compose: "services:\n  web:\n    image: web:1\n    ports: [\"3000:80\"]\n"}, "test"); err != nil {
		t.Fatal(err)
	}
	wait(t, "the other stack to run", func() bool { return states(r.dst, "web") == "running" })
	p := r.plan(t, types.MoveWhat{Stack: "notes"}, copyAll)
	p.Ports[0].To = "3000"
	if _, err := r.s.Start(t.Context(), p); err == nil || !strings.Contains(err.Error(), "port 3000/tcp is published by") {
		t.Fatalf("it started: %v", err)
	}
	p.Ports[0].Wait = true
	m, err := r.s.Start(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.until(t, m.ID, "ready"); !strings.Contains(got.Blocked, "port 3000") || got.DownAt != "" || states(r.src, "notes") != "running" {
		t.Errorf("%+v", got)
	}
	if _, err := r.dst.sv.RemoveStack(t.Context(), "web", types.StackRemoval{}, "test"); err != nil {
		t.Fatal(err)
	}
	wait(t, "the other stack to go", func() bool { return states(r.dst, "web") == "" })
	act(t, r, m.ID, "switch")
	if got := r.until(t, m.ID, "finished"); got.Blocked != "" {
		t.Errorf("still blocked: %s", got.Blocked)
	}
	if f, _ := r.dst.sv.Files("notes"); !strings.Contains(f.Compose, `- "3000:80"`) {
		t.Errorf("the target's file:\n%s", f.Compose)
	}
}

func act(t *testing.T, r *rig, id, verb string) {
	t.Helper()
	if _, err := r.s.Act(t.Context(), id, verb); err != nil {
		t.Fatal(err)
	}
}

// noSecret fails when a file of the master has a value of the stack.
func noSecret(t *testing.T, dir string) {
	t.Helper()
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		b, _ := os.ReadFile(p)
		if strings.Contains(string(b), secret) {
			t.Errorf("%s has a secret", p)
		}
		return nil
	})
}

// TestRestart stops the master again and again, so a move is picked up from
// many places, and it still ends with exactly one side running.
func TestRestart(t *testing.T) {
	for _, pause := range []time.Duration{3, 11, 23, 41, 67} {
		t.Run(fmt.Sprintf("GIVEN a master that restarts every %d ms: WHEN a stack moves -> THEN it arrives once", pause), func(t *testing.T) {
			r := newRig(t, false)
			r.deploy(t, "/mnt/pool/notes")
			m, err := r.s.Start(t.Context(), r.plan(t, types.MoveWhat{Stack: "notes"}, copyAll))
			if err != nil {
				t.Fatal(err)
			}
			for range 8 {
				time.Sleep(pause * time.Millisecond)
				r.s.Close()
				r.s = moves.New(filepath.Join(r.dir, "moves"), r, fast)
				r.s.Run()
			}
			r.until(t, m.ID, "finished")
			if s, d := states(r.src, "notes"), states(r.dst, "notes"); s != "" || d != "running" {
				t.Errorf("source %q, target %q", s, d)
			}
		})
	}
}

func TestRefused(t *testing.T) {
	for _, tc := range []struct {
		given, then string
		what        types.MoveWhat
		choose      func(types.MoveMount) types.MoveChoice
		edit        func(*types.MovePlan)
		want        string
	}{
		{given: "a folder nothing was chosen for", then: "it asks", what: types.MoveWhat{Stack: "notes"}, choose: func(types.MoveMount) types.MoveChoice { return types.MoveChoice{} }, want: "choose what happens to /mnt/pool/notes"},
		{given: "a target folder with files", then: "it is not touched", what: types.MoveWhat{Stack: "notes"}, choose: func(types.MoveMount) types.MoveChoice { return types.MoveChoice{How: "copy", Path: "/mnt/pool/backup"} }, want: "has files already"},
		{given: "a protected container without its name typed", then: "it asks for it", what: types.MoveWhat{Stack: "monitoring"}, choose: copyAll, edit: func(p *types.MovePlan) { p.Confirm = "" }, want: "type monitoring"},
		{given: "an image for another CPU", then: "it says which", what: types.MoveWhat{Stack: "monitoring"}, choose: copyAll, want: "not made for this machine's CPU"},
		{given: "the machine it is on", then: "it asks for another", what: types.MoveWhat{Stack: "notes"}, choose: copyAll, edit: func(p *types.MovePlan) { p.To = p.From }, want: "another machine"},
	} {
		t.Run("GIVEN "+tc.given+": WHEN started -> THEN "+tc.then, func(t *testing.T) {
			r := newRig(t, false)
			r.deploy(t, "/mnt/pool/notes")
			if tc.what.Stack == "monitoring" {
				if err := r.src.sv.Protect(t.Context(), containerOf(r.src, "monitoring-db"), true, "test"); err != nil {
					t.Fatal(err)
				}
			}
			p := r.plan(t, tc.what, tc.choose)
			if tc.edit != nil {
				tc.edit(&p)
			}
			_, err := r.s.Start(t.Context(), p)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v", err)
			}
			if n := len(r.s.List().Moves); n != 0 {
				t.Errorf("%d moves are left", n)
			}
			if s := states(r.dst, tc.what.Stack); s != "" {
				t.Errorf("the target has %s", s)
			}
		})
	}
}

func containerOf(m *machine, name string) string {
	for _, c := range m.sv.Data(context.Background()).Containers {
		if c.Name == name {
			return c.ID
		}
	}
	return ""
}

// TestHeld: while a move is open neither side can be started by hand.
func TestHeld(t *testing.T) {
	r := newRig(t, false)
	r.deploy(t, "/mnt/pool/notes")
	p := r.plan(t, types.MoveWhat{Stack: "notes"}, copyAll)
	p.Auto = false
	m, err := r.s.Start(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	r.until(t, m.ID, "ready")
	if err := r.dst.sv.ActStack(t.Context(), "notes", "start", "", "test"); err == nil || !strings.Contains(err.Error(), "on its way") {
		t.Errorf("the target could be started: %v", err)
	}
	if _, err := r.s.Start(t.Context(), p); err == nil || !strings.Contains(err.Error(), "has not ended") {
		t.Errorf("a second move began: %v", err)
	}
	if err := r.s.Forget(m.ID); err == nil {
		t.Error("an open move was taken off the list")
	}
	var once sync.Once
	r.dst.after = func(verb string) {
		if verb == "-d" {
			once.Do(func() {
				if err := r.src.sv.ActStack(context.Background(), "notes", "start", "", "test"); err == nil || !strings.Contains(err.Error(), "moving to") {
					t.Errorf("the source could be started: %v", err)
				}
			})
		}
	}
	act(t, r, m.ID, "switch")
	r.until(t, m.ID, "finished")
	if err := r.s.Forget(m.ID); err != nil {
		t.Error(err)
	}
}

// TestOneService moves grafana out of its stack, with its volume. The file
// goes whole, and what stays does not start there.
func TestOneService(t *testing.T) {
	r := newRig(t, false)
	p := r.plan(t, types.MoveWhat{Stack: "monitoring", Services: []string{"grafana"}}, func(types.MoveMount) types.MoveChoice { return types.MoveChoice{How: "copy"} })
	p.Name = "grafana"
	m, err := r.s.Start(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	r.until(t, m.ID, "finished")
	if states(r.dst, "grafana") != "running" {
		t.Errorf("target %s", states(r.dst, "grafana"))
	}
	if f, err := r.dst.sv.Files("grafana"); err != nil || !strings.Contains(f.Compose, "prometheus:") || !strings.Contains(f.Compose, "it stayed on") {
		t.Errorf("the file there: %v\n%s", err, f.Compose)
	}
	var left []string
	for _, c := range r.src.sv.Data(t.Context()).Containers {
		if c.Stack == "monitoring" {
			left = append(left, c.Name+" "+c.State)
		}
	}
	if got := strings.Join(left, ", "); got != "monitoring-db running, prometheus exited" {
		t.Errorf("left on the source: %s", got)
	}
}

// TestRealCopy moves real files with the real rsync through both daemons.
func TestRealCopy(t *testing.T) {
	for _, clean := range []bool{false, true} {
		t.Run(fmt.Sprintf("GIVEN real files: WHEN they move, and deleting them is %v -> THEN they arrive as they were", clean), func(t *testing.T) { realCopy(t, clean) })
	}
}

func realCopy(t *testing.T, clean bool) {
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("no rsync")
	}
	r := newRig(t, true)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	from, to := filepath.Join(root, "from"), filepath.Join(root, "to", "deep", "with space")
	write(t, filepath.Join(from, "a.txt"), "one", 0o640)
	write(t, filepath.Join(from, "sub dir", "big"), strings.Repeat("0123456789abcdef", 3<<16), 0o600)
	write(t, filepath.Join(from, ".snapshots", "old"), "old", 0o600)
	if err := errors.Join(os.Link(filepath.Join(from, "a.txt"), filepath.Join(from, "b.txt")), os.Symlink("a.txt", filepath.Join(from, "link")),
		os.Chtimes(filepath.Join(from, "a.txt"), time.Unix(1e9, 0), time.Unix(1e9, 0))); err != nil {
		t.Fatal(err)
	}
	r.deploy(t, from)
	p := r.plan(t, types.MoveWhat{Stack: "notes"}, func(types.MoveMount) types.MoveChoice { return types.MoveChoice{How: "copy", Path: to} })
	p.Auto, p.Clean = false, clean
	m, err := r.s.Start(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	got := r.until(t, m.ID, "ready")
	if got.Copies[0].Bytes == 0 && got.Pass == 0 && !got.Copies[0].Once {
		t.Errorf("no progress: %+v", got.Copies)
	}
	// What changes while it waits arrives too, and what goes leaves.
	write(t, filepath.Join(from, "late"), "late", 0o644)
	if err := os.Remove(filepath.Join(from, "link")); err != nil {
		t.Fatal(err)
	}
	act(t, r, m.ID, "switch")
	r.until(t, m.ID, "finished")
	if _, err := os.Stat(from); (err == nil) == clean {
		t.Errorf("the old folder, when asked to delete it is %v: %v", clean, err)
	}

	a, err := os.Stat(filepath.Join(to, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.Stat(filepath.Join(to, "b.txt"))
	if !os.SameFile(a, b) || a.Mode().Perm() != 0o640 || a.ModTime().Unix() != 1e9 {
		t.Errorf("a.txt: %v %v, hard link %v", a.Mode(), a.ModTime(), os.SameFile(a, b))
	}
	if big, _ := os.ReadFile(filepath.Join(to, "sub dir", "big")); len(big) != 16*3<<16 {
		t.Errorf("big has %d bytes", len(big))
	}
	for name, want := range map[string]bool{"late": true, "link": false, ".snapshots": false} {
		if _, err := os.Lstat(filepath.Join(to, name)); (err == nil) != want {
			t.Errorf("%s: %v", name, err)
		}
	}
	noSecret(t, filepath.Join(r.dir, "moves"))
}

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(text), mode)); err != nil {
		t.Fatal(err)
	}
}
