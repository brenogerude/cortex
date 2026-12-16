package containers

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/detach"
	"cortex/api/lib/host"
)

func demoService(t *testing.T) *Service {
	t.Helper()
	old := DemoPace
	DemoPace = 0
	t.Cleanup(func() { DemoPace = old })
	return New(DemoDeps(t.TempDir(), false))
}

// finish follows a stack's job to its end.
func finish(t *testing.T, s *Service, stack string) (types.StackJob, []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var j types.StackJob
	var lines []string
	if err := s.FollowJob(ctx, stack, func(f types.StackJobFrame) { j = f.Job; lines = append(lines, f.Lines...) }); err != nil {
		t.Fatal(err)
	}
	if j.State == "running" {
		t.Fatalf("still running after %v", lines)
	}
	return j, lines
}

func TestCheck(t *testing.T) {
	s := demoService(t)
	mnt := []string{"/", "/mnt/pool"}
	s.d.Host = Host{
		Listening: func() []host.Listener {
			return []host.Listener{{Proto: "tcp", Addr: netip.MustParseAddr("127.0.0.1"), Port: 22}}
		},
		Mounts:    func() ([]string, []string) { return mnt, []string{"/mnt/usb"} },
		Addresses: func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("10.0.0.2")} },
	}
	one := func(rest string) string { return "services:\n  app:\n    image: nginx\n" + rest }
	for _, c := range []struct{ given, when, compose, env, then string }{
		{"a plain file", "checked", one(""), "", "[{app nginx create}]"},
		{"broken YAML", "checked", "services:\n  app:\n    image: nginx\n   bad: 1\n", "", "line"},
		{"a port another container publishes", "checked", one("    ports: ['3000:80']\n"), "", "port 3000/tcp is published by grafana."},
		{"a port published on another address than the taken one", "checked", one("    ports: ['10.0.0.2:22:80']\n"), "", "[{app nginx create}]"},
		{"a port the server listens on", "checked", one("    ports: ['22:80']\n"), "", "port 22/tcp is in use on this server."},
		{"an address the server does not have", "checked", one("    ports: ['10.0.0.9:80:80']\n"), "", "not an address of this server"},
		{"a folder on a mounted pool", "checked", one("    volumes: ['/mnt/pool/x:/x']\n"), "", "does not exist"},
		{"a folder on a pool fstab mounts and is not mounted", "checked", one("    volumes: ['/mnt/usb/x:/x']\n"), "", "STOP app keeps data in /mnt/usb"},
		{"a folder beside the file", "checked", one("    volumes: ['./data:/x']\n"), "", "stacks/new/data)"},
		{"the Docker socket", "checked", one("    volumes: ['/var/run/docker.sock:/s']\n"), "", "gets the Docker socket"},
		{"privileged, set by a variable", "checked", one("    privileged: ${P}\n"), "P=true", "runs privileged"},
		{"a name another container has", "checked", one("    container_name: grafana\n"), "", "STOP app the name grafana is taken"},
	} {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			v, err := s.Check(context.Background(), types.StackDraft{Name: "new", Compose: c.compose, Env: c.env})
			if err != nil {
				t.Fatal(err)
			}
			got := v.Error
			if v.Line > 0 {
				got = fmt.Sprint("line ", v.Line, got)
			}
			for _, n := range v.Notes {
				if n.Stop {
					got += "STOP "
				}
				got += n.Service + " " + n.Text + "\n"
			}
			if got == "" {
				got = fmt.Sprint(v.Services)
			}
			if !strings.Contains(got, c.then) {
				t.Fatalf("got %s", got)
			}
		})
	}
	if _, err := s.Check(context.Background(), types.StackDraft{Name: "../x", Compose: one("")}); !errors.Is(err, ErrName) {
		t.Fatalf("a path as name: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(s.d.Dir, "check-*")); len(left) > 0 {
		t.Fatalf("copies left: %v", left)
	}
}

func TestDeploy(t *testing.T) {
	s, ctx := demoService(t), context.Background()
	const secret = "hunter2-secret"
	d := types.StackDraft{Name: "web", Compose: "services:\n  app:\n    image: nginx\n    environment:\n      DB_PASSWORD: ${DB_PASSWORD}\n  side:\n    image: redis\n", Env: "DB_PASSWORD=" + secret + "\n"}
	step := func(want string) {
		t.Helper()
		v, err := s.Check(ctx, d)
		if err != nil || fmt.Sprint(v.Services) != want {
			t.Fatalf("check: %v %v, want %s", v.Services, err, want)
		}
	}
	step("[{app nginx create} {side redis create}]")
	if _, err := s.Deploy(ctx, d, "10.0.0.5"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Deploy(ctx, d, "10.0.0.5"); err != nil && !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	if j, lines := finish(t, s, "web"); j.State != "done" || len(lines) == 0 {
		t.Fatalf("job %+v %v", j, lines)
	}
	step("[{app nginx same} {side redis same}]")
	d.Env = "DB_PASSWORD=" + secret + "-2\n"
	step("[{app nginx recreate} {side redis same}]")
	d.Compose = strings.Split(d.Compose, "  side:")[0]
	step("[{app nginx recreate} {side  remove}]")

	f, err := s.Files("web")
	if err != nil || !strings.Contains(f.Env, secret) || strings.Contains(f.Env, "-2") {
		t.Fatalf("a check changed the files: %v %v", f, err)
	}
	for _, p := range []string{".env", "compose.yaml"} {
		if st, err := os.Stat(filepath.Join(s.stackDir("web"), p)); err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v", p, st, err)
		}
	}
	h, err := s.History("web")
	if err != nil || len(h.Versions) == 0 {
		t.Fatalf("history %v %v", h, err)
	}
	if v, err := s.Version("web", h.Versions[0].ID); err != nil || v.Compose == "" || len(v.Log) == 0 {
		t.Fatalf("version %v %v", v, err)
	}
	if _, err := s.Version("web", "../../x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a path as version: %v", err)
	}

	// What the user keeps beside the file outlives the stack.
	data := filepath.Join(s.stackDir("web"), "data")
	if err := os.Mkdir(data, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RemoveStack(ctx, "web", types.StackRemoval{Files: true}, "10.0.0.5"); err != nil {
		t.Fatal(err)
	}
	if j, _ := finish(t, s, "web"); j.State != "done" {
		t.Fatalf("removal %+v", j)
	}
	if _, err := os.Stat(data); err != nil || s.managed("web") {
		t.Fatalf("after removal: %v, managed %v", err, s.managed("web"))
	}
	for _, st := range s.Data(ctx).Stacks {
		if st.Name == "web" {
			t.Fatal("the stack is still listed")
		}
	}
	if b, _ := os.ReadFile(filepath.Join(s.d.Dir, auditFile)); strings.Contains(string(b), secret) || !strings.Contains(string(b), `"deploy"`) {
		t.Fatalf("audit: %s", b)
	}
}

// TestResume: a deploy Cortex was not there to see end is followed again; one
// it never began is reported.
func TestResume(t *testing.T) {
	for _, c := range []struct{ given, log, exit, then string }{
		{"a deploy that ended meanwhile", "Container x Started\n", "0\n", "done "},
		{"one that failed meanwhile", "no space left\n", "1\n", "failed no space left"},
		{"one that never began", "", "", "failed Cortex restarted before it began: deploy it again"},
	} {
		t.Run("GIVEN "+c.given+": WHEN Cortex starts -> THEN "+c.then, func(t *testing.T) {
			s := demoService(t)
			runs := filepath.Join(s.d.Dir, "runs")
			s.d.Runner = &detach.Runner{Dir: runs, Poll: 5 * time.Millisecond}
			v := types.StackJob{ID: "20260102-030405-006", Stack: "web", Action: "deploy", State: "running"}
			if err := s.save("web", v.ID, types.StackFiles{Compose: "services: {app: {image: x}}"}); err != nil {
				t.Fatal(err)
			}
			s.writeJob(v)
			if c.log != "" {
				_ = os.MkdirAll(runs, 0o700)
				_ = os.WriteFile(filepath.Join(runs, runID(v)+"-0.log"), []byte(c.log), 0o600)
				_ = os.WriteFile(filepath.Join(runs, runID(v)+"-0.exit"), []byte(c.exit), 0o600)
			}
			s.Resume()
			if j, _ := finish(t, s, "web"); j.State+" "+j.Error != c.then {
				t.Fatalf("got %+v", j)
			}
		})
	}
}

// keeps is the Runner of a Cortex that dies before it can clean up.
type keeps struct{ *detach.Runner }

func (keeps) Forget(string) {}

// TestRealStack deploys stacks named cortex-test-* with the real Compose.
func TestRealStack(t *testing.T) {
	s, run := realDocker(t)
	ctx := context.Background()
	runner := &detach.Runner{Dir: filepath.Join(s.d.Dir, "runs"), Poll: 50 * time.Millisecond}
	s.d.Runner = keeps{runner}
	const name, secret = "cortex-test-stack", "s3cret-value-123"
	t.Cleanup(func() { run("compose", "-p", name, "down", "--volumes", "--remove-orphans") })
	d := types.StackDraft{Name: name, Env: "DB_PASSWORD=" + secret + "\nCOLOR=red\n", Compose: `services:
  db:
    image: alpine:3
    command: sleep 300
    init: true
    env_file: stack.env
    volumes: ["./data:/data", "keep:/keep"]
  web:
    image: alpine:3
    command: sleep 300
    init: true
    environment: {COLOR: "${COLOR}", FIXED: "yes"}
    depends_on: [db]
  side:
    image: alpine:3
    command: sleep 300
    init: true
volumes: {keep: {}}
`}
	changes := func(want string) {
		t.Helper()
		v, err := s.Check(ctx, d)
		var got []string
		for _, x := range v.Services {
			got = append(got, x.Name+" "+x.Change)
		}
		if err != nil || v.Error != "" || strings.Join(got, ", ") != want {
			t.Fatalf("check: %v %q %v, want %s", got, v.Error, err, want)
		}
	}
	deploy := func() []string {
		t.Helper()
		if _, err := s.Deploy(ctx, d, "test"); err != nil {
			t.Fatal(err)
		}
		j, lines := finish(t, s, name)
		if j.State != "done" {
			t.Fatalf("%+v\n%s", j, strings.Join(lines, "\n"))
		}
		return lines
	}
	changes("db create, side create, web create")
	t.Logf("first deploy:\n%s", strings.Join(deploy(), "\n"))
	changes("db same, side same, web same")
	ids := func(sv string) string {
		return run("ps", "-q", "--no-trunc", "--filter", "label=com.docker.compose.project="+name, "--filter", "label=com.docker.compose.service="+sv)
	}
	side, web := ids("side"), ids("web")

	d.Compose = strings.Replace(d.Compose, `"yes"`, `"no"`, 1)
	changes("db same, side same, web recreate")
	// Cortex restarts in the middle of it.
	if _, err := s.Deploy(ctx, d, "test"); err != nil {
		t.Fatal(err)
	}
	for !runner.Has(runID(*s.lastJob(name)) + "-0") {
		time.Sleep(5 * time.Millisecond)
	}
	again := New(s.d)
	again.d.Runner = runner
	again.Resume()
	if j, lines := finish(t, again, name); j.State != "done" {
		t.Fatalf("after a restart: %+v %v", j, lines)
	}
	if ids("side") != side || ids("web") == web {
		t.Fatal("only web should have been replaced")
	}
	finish(t, s, name)

	_ = filepath.Walk(s.d.Dir, func(p string, st os.FileInfo, _ error) error {
		b, _ := os.ReadFile(p)
		if strings.Contains(string(b), secret) && filepath.Base(p) != envFile && filepath.Base(p) != envAlias {
			t.Errorf("the secret is in %s", p)
		}
		return nil
	})

	for _, c := range []struct{ given, compose, then string }{
		{"a wrong indent", "services:\n  a:\n    image: x\n   b: 1\n", "line"},
		{"an unknown key", "services:\n  a:\n    imag: x\n", "imag"},
	} {
		v, err := s.Check(ctx, types.StackDraft{Name: name, Compose: c.compose})
		t.Logf("%s: line %d, %s", c.given, v.Line, v.Error)
		if err != nil || v.Error == "" || strings.Contains(v.Error, s.d.Dir) || c.then == "line" && v.Line == 0 {
			t.Fatalf("%s: %+v %v", c.given, v, err)
		}
	}
	bad := types.StackDraft{Name: name, Compose: "services:\n  db:\n    image: cortex-test/nope:1\n"}
	if _, err := s.Deploy(ctx, bad, "test"); err != nil {
		t.Fatal(err)
	}
	j, _ := finish(t, s, name)
	t.Logf("missing image: %+v", j)
	if j.State != "failed" || j.Error == "" {
		t.Fatalf("a missing image: %+v", j)
	}
	if _, err := s.RemoveStack(ctx, name, types.StackRemoval{Volumes: true, Files: true}, "test"); err != nil {
		t.Fatal(err)
	}
	if j, lines := finish(t, s, name); j.State != "done" {
		t.Fatalf("%+v %v", j, lines)
	}
	if left := run("ps", "-aq", "--filter", "label=com.docker.compose.project="+name); left != "" {
		t.Fatalf("left %s", left)
	}
}
