package containers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/detach"
	"cortex/api/lib/docker"
	"cortex/api/lib/portainer"
)

func TestAbsolute(t *testing.T) {
	mine := []docker.Container{{Labels: map[string]string{labelService: "app"}, Mounts: []docker.Mount{{Type: "bind", Source: "/real/conf", Destination: "/conf"}}}}
	in := func(v string) string {
		return "# mine\nservices:\n  app: # the app\n    image: x:1\n    volumes:\n" + v
	}
	for _, c := range []struct{ given, when, text, want, note string }{
		{"a folder the container has", "read", in("      - ./conf:/conf:ro # keep\n"), in("      - /real/conf:/conf:ro # keep\n"), "is now /real/conf"},
		{"a folder of a container that is gone", "read", in("      - \"../x:/x\"\n"), in("      - \"/data/compose/x:/x\"\n"), "is now /data/compose/x"},
		{"the long form", "read", in("      - {type: bind, source: ./conf, target: /conf}\n"), in("      - {type: bind, source: /real/conf, target: /conf}\n"), "is now /real/conf"},
		{"full paths and volumes", "read", in("      - /a:/b\n      - data:/d\n"), in("      - /a:/b\n      - data:/d\n"), ""},
		{"a home folder nobody runs", "read", in("      - ~/x:/x\n"), in("      - ~/x:/x\n"), "write its full path"},
		{"a file of variables left behind", "read", "services:\n  app:\n    env_file: app.env\n", "services:\n  app:\n    env_file: app.env\n", "stays behind"},
		{"Portainer's own name for them", "read", "services:\n  app:\n    env_file: [stack.env]\n", "services:\n  app:\n    env_file: [stack.env]\n", ""},
		{"broken YAML", "read", "services:\n  a: [", "services:\n  a: [", ""},
	} {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.note, func(t *testing.T) {
			got, notes := absolute(c.text, "/data/compose/7", mine)
			if got != c.want || c.note == "" && len(notes) > 0 || !strings.Contains(fmt.Sprint(notes), c.note) {
				t.Fatalf("got %s\nnotes %v", got, notes)
			}
		})
	}
}

func TestPortainer(t *testing.T) {
	s := demoService(t)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "ptr_x" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/stacks":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"Id": 2, "Name": "Monitoring", "Type": 2, "ProjectPath": "/data/compose/2", "Env": []map[string]string{{"name": "PASS", "value": "a $b 'c"}, {"name": "TZ", "value": "UTC"}}},
				{"Id": 3, "Name": "swarm", "Type": 1}, {"Id": 4, "Name": "gone", "Type": 2, "ProjectPath": "/data/compose/4"}})
		case "/api/stacks/2/file", "/api/stacks/4/file":
			_ = json.NewEncoder(w).Encode(map[string]string{"StackFileContent": "services:\n  grafana:\n    image: grafana/grafana:12.4.0\n    volumes: ['./g:/g']\n"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	ctx := t.Context()
	if _, err := s.Portainer(ctx, types.PortainerLogin{URL: srv.URL, Token: "ptr_x"}); !errors.Is(err, portainer.ErrUntrusted) {
		t.Errorf("its own certificate: %v", err)
	}
	if _, err := s.Portainer(ctx, types.PortainerLogin{URL: srv.URL, Token: "no", Insecure: true}); err == nil || !strings.Contains(err.Error(), "refused the token") {
		t.Errorf("a bad token: %v", err)
	}
	got, err := s.Portainer(ctx, types.PortainerLogin{URL: srv.URL + "/", Token: " ptr_x\n", Insecure: true})
	if err != nil || len(got.Stacks) != 3 {
		t.Fatalf("%v %v", got, err)
	}
	gone, mon, swarm := got.Stacks[0], got.Stacks[1], got.Stacks[2]
	if gone.Here || !mon.Here || mon.Name != "monitoring" || !swarm.Notes[0].Stop || !strings.Contains(mon.Compose, "/data/compose/2/g:/g") {
		t.Errorf("read %+v", got.Stacks)
	}
	if mon.Env != "PASS=\"a \\$b 'c\"\nTZ=UTC\n" {
		t.Errorf("variables: %s", mon.Env)
	}

	before := s.Data(ctx)
	if err := s.Adopt(ctx, types.StackDraft{Name: mon.Name, Compose: mon.Compose, Env: mon.Env}, "test"); err != nil {
		t.Fatal(err)
	}
	after := s.Data(ctx)
	if fmt.Sprint(before.Containers) != fmt.Sprint(after.Containers) {
		t.Error("taking the files changed a container")
	}
	for _, st := range after.Stacks {
		if st.Name == "monitoring" && (!st.Managed || !st.Outside || !st.Portainer || st.Job != nil) {
			t.Errorf("after: %+v", st)
		}
	}
	if err := s.Adopt(ctx, types.StackDraft{Name: mon.Name, Compose: "x"}, "test"); !errors.Is(err, ErrOwned) {
		t.Errorf("taken twice: %v", err)
	}
}

func TestProposeOne(t *testing.T) {
	s := demoService(t)
	p, err := s.ProposeOne(t.Context(), demoID("cloudflared"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(p.Compose, "demo-tunnel-token") || !strings.Contains(p.Compose, "${CLOUDFLARED_SECRET}") || !strings.Contains(p.Env, "CLOUDFLARED_SECRET=demo-tunnel-token-0001") {
		t.Errorf("%s\n%s", p.Compose, p.Env)
	}
	d := types.StackDraft{Name: p.Name, Compose: p.Compose, Env: p.Env, Replaces: demoID("cloudflared")}
	if _, err := s.Deploy(t.Context(), d, "test"); !errors.Is(err, ErrConfirm) {
		t.Fatalf("a protected one without its name: %v", err)
	}
	d.Confirm = p.Name
	if _, err := s.Deploy(t.Context(), d, "test"); err != nil {
		t.Fatal(err)
	}
	if j, lines := finish(t, s, p.Name); j.State != "done" || !strings.Contains(fmt.Sprint(lines), "Stopping cloudflared") {
		t.Errorf("%+v %v", j, lines)
	}
	n := 0
	for _, c := range s.Data(t.Context()).Containers {
		if c.Name == "cloudflared" && c.Stack == "cloudflared" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d in the stack", n)
	}
	d.Name, d.Replaces = "media", demoID("cloudflared")
	if c, err := s.Check(t.Context(), d); err == nil && !strings.Contains(fmt.Sprint(c.Notes), "runs already") {
		t.Errorf("a name in use: %+v", c)
	}
}

// TestRealAdopt brings a container made by hand, then a stack made by
// Compose in a folder, under Cortex on a real engine.
func TestRealAdopt(t *testing.T) {
	s, run := realDocker(t)
	s.d.Runner = &detach.Runner{Dir: filepath.Join(t.TempDir(), "run"), Poll: 100 * time.Millisecond}
	const one, stack = "cortex-test-one", "cortex-test-files"
	dir := t.TempDir()
	t.Cleanup(func() {
		for _, p := range []string{one, stack} {
			_ = exec.Command("docker", "compose", "-p", p, "down", "-v").Run()
		}
		_ = exec.Command("docker", "rm", "-f", one, one+"-before-cortex").Run()
		_ = exec.Command("docker", "volume", "rm", "cortex-test-vol").Run()
	})
	id := run("run", "-d", "--name", one, "--restart", "unless-stopped", "-e", "A=x $y", "-e", "DB_PASSWORD=it's $ecret", "-v", "cortex-test-vol:/data", "-v", dir+":/host:ro",
		"-p", "127.0.0.1:38471:80", "--memory", "64m", "--cpus", "0.5", "--cap-add", "NET_ADMIN", "--label", "mine=1", "--add-host", "db:10.1.1.1", "--health-cmd", "true", "--health-interval", "30s",
		"alpine:3", "sh", "-c", "echo $A > /data/a; exec sleep 600")
	p, err := s.ProposeOne(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s\n%s", p.Compose, p.Env)
	picked := `{{json .Config.Cmd}} {{.HostConfig.Memory}} {{.HostConfig.NanoCpus}} {{json .HostConfig.CapAdd}} {{json .HostConfig.PortBindings}} {{json .HostConfig.ExtraHosts}} {{.HostConfig.RestartPolicy.Name}} {{index .Config.Labels "mine"}} {{json .Config.Healthcheck}} {{range .Mounts}}{{.Type}} {{.Source}} {{.Destination}} {{.RW}},{{end}}`
	// Compose does not keep the order of the variables.
	inspect := func() string {
		env := strings.Split(run("inspect", "-f", "{{range .Config.Env}}{{println .}}{{end}}", one), "\n")
		slices.Sort(env)
		return strings.Join(env, "\n") + "\n" + run("inspect", "-f", picked, one)
	}
	before := inspect()

	// What does not stay up leaves the old one in place.
	bad := types.StackDraft{Name: one, Compose: strings.Replace(p.Compose, "exec sleep 600", "exit 3", 1), Env: p.Env, Replaces: id}
	if _, err := s.Deploy(t.Context(), bad, "test"); err != nil {
		t.Fatal(err)
	}
	if j, lines := finish(t, s, one); j.State != "failed" || !strings.Contains(j.Error, "is back") {
		t.Fatalf("%+v %v", j, lines)
	}
	if got := run("ps", "--filter", "name="+one, "--format", "{{.ID}} {{.Names}}"); got != id[:12]+" "+one {
		t.Fatalf("after a failed start: %s", got)
	}

	if _, err := s.Deploy(t.Context(), types.StackDraft{Name: one, Compose: p.Compose, Env: p.Env, Replaces: id}, "test"); err != nil {
		t.Fatal(err)
	}
	if j, lines := finish(t, s, one); j.State != "done" {
		t.Fatalf("%+v %v", j, lines)
	}
	if after := inspect(); after != before {
		t.Errorf("not the same container:\n%s\n%s", before, after)
	}
	if n := run("ps", "-aq", "--filter", "name="+one); strings.Contains(n, "\n") || n == id[:12] {
		t.Errorf("left: %s", n)
	}

	files := filepath.Join(dir, "compose.yaml")
	if err := os.WriteFile(files, []byte("services:\n  web:\n    image: alpine:3\n    command: sleep 600\n    volumes: ['./w:/w']\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("compose", "-p", stack, "-f", files, "up", "-d")
	web := run("ps", "-q", "--filter", "label=com.docker.compose.project="+stack)
	f, err := s.Propose(t.Context(), stack)
	if err != nil || f.From != "files" || !strings.Contains(f.Compose, "/w:/w") || strings.Contains(f.Compose, "./w") {
		t.Fatalf("%+v %v", f, err)
	}
	d := types.StackDraft{Name: stack, Compose: f.Compose, Env: f.Env}
	if err := s.Adopt(t.Context(), d, "test"); err != nil {
		t.Fatal(err)
	}
	if c, err := s.Check(t.Context(), d); err != nil || c.Services[0].Change != "same" {
		t.Errorf("%+v %v", c, err)
	}
	time.Sleep(1100 * time.Millisecond) // the deploy is in a later second than the container
	if _, err := s.Deploy(t.Context(), d, "test"); err != nil {
		t.Fatal(err)
	}
	if j, lines := finish(t, s, stack); j.State != "done" {
		t.Fatalf("%+v %v", j, lines)
	}
	if now := run("ps", "-q", "--filter", "label=com.docker.compose.project="+stack); now != web {
		t.Error("the same stack was made again")
	}
	for _, st := range s.Data(context.Background()).Stacks {
		if st.Name == stack && st.Outside {
			t.Error("still counted as another tool's")
		}
	}
}
