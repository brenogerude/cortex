package containers

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/docker"
)

// posts are the changes the engine was asked for, as "verb name".
func posts(f *docker.Fake, names map[string]string) []string {
	var out []string
	for _, p := range f.Paths() {
		method, path, _ := strings.Cut(p, " ")
		if method == "GET" {
			continue
		}
		parts := strings.Split(path, "/")
		out = append(out, parts[4]+" "+names[parts[3]])
	}
	return out
}

func TestActStack(t *testing.T) {
	// app needs db healthy and vpn's network; web needs app.
	type c struct{ name, state, status, needs, net string }
	build := func(list []c) (*docker.Fake, map[string]string) {
		f, names := docker.NewFake("1.47"), map[string]string{}
		for _, x := range list {
			v := docker.Container{ID: demoID(x.name), Names: []string{"/" + x.name}, Image: "img", State: x.state, Status: x.status,
				Labels: map[string]string{labelProject: "s", labelService: x.name, labelDepends: x.needs}}
			v.HostConfig.NetworkMode = "s_default"
			if x.net != "" {
				v.HostConfig.NetworkMode = "container:" + demoID(x.net)
			}
			names[v.ID] = x.name
			f.Put(v, map[string]any{"State": map[string]any{}})
		}
		return f, names
	}
	all := func(state, status string) []c {
		return []c{{"app", state, status, "", "vpn"}, {"db", state, status, "", ""}, {"vpn", state, status, "", ""}, {"web", state, status, "app:service_started:false", ""}}
	}
	cases := []struct {
		given, when, then string
		list              []c
		verb              string
		want              []string
		err               string
	}{
		{"a stopped stack", "it starts", "what others need starts first", all("exited", "Exited (0) 1 hour ago"), "start", []string{"start db,start vpn", "start app", "start web"}, ""},
		{"a running stack", "it stops", "what others need stops last", all("running", "Up 1 hour"), "stop", []string{"stop web", "stop app", "stop db,stop vpn"}, ""},
		{"one that is stopped in a running stack", "the stack restarts", "it stays stopped", []c{{"app", "running", "Up 1 hour", "", ""}, {"job", "exited", "Exited (0) 1 hour ago", "", ""}}, "restart", []string{"restart app"}, ""},
		{"a need that failed", "it starts", "what needs it does not", []c{{"app", "exited", "Exited (0) 1 hour ago", "db:service_healthy:false", ""}, {"db", "running", "Up 1 hour (unhealthy)", "", ""}}, "start", nil, "app was not started: db, which it needs, failed"},
		{"two that need each other", "they start", "both are asked at once", []c{{"a", "created", "Created", "b:service_started:false", ""}, {"b", "created", "Created", "a:service_started:false", ""}}, "start", []string{"start a,start b"}, ""},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			f, names := build(c.list)
			d := deps(f)
			d.Dir = t.TempDir()
			err := New(d).ActStack(t.Context(), "s", c.verb, "", "test")
			if c.err == "" && err != nil || c.err != "" && (err == nil || err.Error() != c.err) {
				t.Fatalf("%v, want %q", err, c.err)
			}
			got := posts(f, names)
			for _, step := range c.want {
				want := strings.Split(step, ",")
				if len(got) < len(want) {
					t.Fatalf("missing %v", want)
				}
				now := slices.Sorted(slices.Values(got[:len(want)]))
				if !slices.Equal(now, want) {
					t.Fatalf("%v, want %v", now, want)
				}
				got = got[len(want):]
			}
			if len(got) > 0 {
				t.Fatalf("not asked for: %v", got)
			}
		})
	}
}

func TestActSharedNetwork(t *testing.T) {
	s := New(DemoDeps(t.TempDir(), false))
	if err := s.Act(t.Context(), demoID("gluetun"), "restart", "gluetun", "test"); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range s.Activity("", "media").Events {
		got = append(got, e.Action+" "+e.Name)
	}
	if want := []string{"restart qbittorrent", "restart gluetun"}; !slices.Equal(got, want) {
		t.Fatalf("%v, want %v: who shares its network must restart after it", got, want)
	}
}

func TestProtected(t *testing.T) {
	dir := t.TempDir()
	s := New(DemoDeps(dir, false))
	cases := []struct {
		given, then string
		image       string
		marked      map[string]bool
		want        bool
	}{
		{"the tunnel", "it is protected", "cloudflare/cloudflared:latest", nil, true},
		{"the tunnel by digest", "it is protected", "cloudflare/cloudflared@sha256:ab", nil, true},
		{"a tunnel the user released", "it is not", "cloudflare/cloudflared", map[string]bool{"x": false}, false},
		{"a container the user marked", "it is", "nginx", map[string]bool{"x": true}, true},
		{"an image with a similar name", "it is not", "me/gluetun-ui:1", nil, false},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN it is listed -> THEN "+c.then, func(t *testing.T) {
			if got := protected(c.marked, types.Container{Name: "x", Image: c.image}); got != c.want {
				t.Fatal(got)
			}
		})
	}
	if err := s.Protect(t.Context(), demoID("grafana"), true, "test"); err != nil {
		t.Fatal(err)
	}
	err := New(DemoDeps(dir, false)).Act(t.Context(), demoID("grafana"), "stop", "", "test")
	if !errors.Is(err, ErrConfirm) {
		t.Fatalf("after a restart of Cortex: %v", err)
	}
	for _, f := range []string{settingsFile, auditFile} {
		if st, err := os.Stat(filepath.Join(dir, f)); err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v", f, st, err)
		}
	}
}

func TestUse(t *testing.T) {
	at := time.Unix(100, 0)
	a := docker.Sample{At: at, CPU: 1e9, System: 40e9, CPUs: 4, Rx: 1000, Write: 500}
	cases := []struct {
		given, then string
		b           docker.Sample
		want        types.ContainerUse
	}{
		{"half of four cores", "200 percent", docker.Sample{At: at.Add(2 * time.Second), CPU: 5e9, System: 48e9, CPUs: 4, Memory: 7, MemoryLimit: 9, Rx: 5000, Write: 700, PIDs: 2},
			types.ContainerUse{CPU: 200, Memory: 7, MemoryLimit: 9, Rx: 2000, Write: 100, PIDs: 2}},
		{"counters that went back", "nothing used", docker.Sample{At: at.Add(time.Second), CPU: 1, System: 48e9, CPUs: 4}, types.ContainerUse{}},
		{"the same instant", "no rate", docker.Sample{At: at, CPU: 1e9, System: 40e9, CPUs: 4, Rx: 9000}, types.ContainerUse{}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN two samples are compared -> THEN "+c.then, func(t *testing.T) {
			got := use(a, c.b)
			if math.Abs(got.CPU-c.want.CPU) > 0.001 {
				t.Fatalf("cpu %v, want %v", got.CPU, c.want.CPU)
			}
			if got.CPU = c.want.CPU; got != c.want {
				t.Fatalf("%+v, want %+v", got, c.want)
			}
		})
	}
}

func TestUsageOnlyWhileWatched(t *testing.T) {
	f := docker.NewFake("1.47")
	f.Put(docker.Container{ID: demoID("a"), Names: []string{"/a"}, State: "running", Status: "Up 1 hour"}, map[string]any{})
	s := New(deps(f))
	_, stopPage := s.Subscribe()
	ch, stop := s.SubscribeUse()
	select {
	case u := <-ch:
		if len(u.Use) != 1 {
			t.Fatalf("%+v", u)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no usage came")
	}
	stop()
	stopPage()
	time.Sleep(100 * time.Millisecond)
	n := len(f.Paths())
	time.Sleep(useEvery + 500*time.Millisecond)
	if got := f.Paths()[n:]; len(got) > 0 {
		t.Fatalf("read with nobody watching: %v", got)
	}
}

func TestLogs(t *testing.T) {
	f := docker.NewFake("1.47")
	for _, n := range []string{"a", "b"} {
		f.Put(docker.Container{ID: demoID(n), Names: []string{"/" + n}, State: "running", Status: "Up 1 hour"}, map[string]any{"State": map[string]any{"Running": true}})
	}
	at := func(s int) string { return fmt.Sprintf("2026-12-15T10:00:%02d.000000000Z", s) }
	f.Write(demoID("a"), at(0), "too old")
	f.Write(demoID("a"), at(1), "a one")
	f.Write(demoID("a"), at(3), "a two")
	f.Write(demoID("b"), at(2), "b one")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	got := make(chan string, 100)
	done := make(chan error, 1)
	go func() {
		done <- New(deps(f)).Logs(ctx, []string{demoID("a"), demoID("b")}, 2, func(l types.ContainerLogs) {
			for _, x := range l.Lines {
				got <- x.Text
			}
		})
	}()
	next := func() string {
		select {
		case s := <-got:
			return s
		case <-time.After(10 * time.Second):
			return "nothing"
		}
	}
	for _, want := range []string{"a one", "b one", "a two"} {
		if l := next(); l != want {
			t.Fatalf("%q, want %q", l, want)
		}
	}
	f.Write(demoID("b"), at(4), "live")
	if l := next(); l != "live" {
		t.Fatalf("%q", l)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
