package containers

import (
	"context"
	"errors"
	"net"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/docker"
)

func TestDemoPage(t *testing.T) {
	d := New(DemoDeps(t.TempDir(), false)).Data(t.Context())
	if d.Engine.State != types.EngineRunning || d.Engine.Version == "" {
		t.Fatalf("engine = %+v", d.Engine)
	}
	if want := []types.ContainerStack{{Name: "media"}, {Name: "monitoring", Portainer: true}}; !reflect.DeepEqual(d.Stacks, want) {
		t.Fatalf("stacks = %+v", d.Stacks)
	}
	by := map[string]types.Container{}
	for _, c := range d.Containers {
		by[c.Name] = c
	}
	cases := []struct {
		given, then string
		got, want   any
	}{
		{"ports on IPv4 and IPv6", "each is listed once", by["gluetun"].Ports, []types.ContainerPort{{Host: 6881, Container: 6881, Proto: "udp"}, {Host: 8085, Container: 8085, Proto: "tcp"}}},
		{"a port on loopback", "its address is told", by["monitoring-db"].Ports, []types.ContainerPort{{Address: "127.0.0.1", Host: 5432, Container: 5432, Proto: "tcp"}}},
		{"a container on another's network", "that one is named", by["qbittorrent"].NetworkOf, "gluetun"},
		{"the server's own network", "no network is listed", []any{by["jellyfin"].HostNetwork, len(by["jellyfin"].Networks)}, []any{true, 0}},
		{"a health check that fails", "it needs a look", by["qbittorrent"].Attention, "Runs, but its health check fails"},
		{"a health check that starts", "health says so", by["monitoring-db"].Health, "starting"},
		{"a kill for memory", "it needs a look", by["prometheus"].Attention, "Killed: it ran out of memory"},
		{"a job that ended well", "it is fine", by["media-migrate"].Attention, ""},
		{"no Compose labels", "it is standalone", by["cloudflared"].Stack, ""},
		{"a volume", "its name is the source", by["grafana"].Mounts, []types.ContainerMount{{Kind: "volume", Source: "monitoring_grafana", Target: "/var/lib/grafana"}}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN the page is read -> THEN "+c.then, func(t *testing.T) {
			if !reflect.DeepEqual(c.got, c.want) {
				t.Fatalf("got %+v, want %+v", c.got, c.want)
			}
		})
	}
}

func TestAttention(t *testing.T) {
	cases := []struct {
		given, then   string
		state, status string
		oom           bool
		err           string
		want          string
	}{
		{"one nobody started", "it is fine", "created", "Created", false, "", ""},
		{"a port that cannot be bound", "the reason is told, without Docker's ids", "created", "Created", false,
			"failed to set up container networking: driver failed programming external connectivity on endpoint dns (" + strings.Repeat("a1", 32) + "): failed to bind host port 192.168.1.100:53/tcp: cannot assign requested address",
			"Could not start: failed to bind host port 192.168.1.100:53/tcp: cannot assign requested address"},
		{"a start that failed for another reason", "it is told whole", "created", "Created", false, "no such file", "Could not start: no such file"},
		{"exit 1", "its code is told", "exited", "Exited (1) 2 hours ago", false, "", "Stopped with exit code 1"},
		{"docker stop on SIGTERM", "it is fine", "exited", "Exited (143) 2 hours ago", false, "", ""},
		{"docker stop after the grace period", "it is fine", "exited", "Exited (137) 2 hours ago", false, "", ""},
		{"a kill for memory", "it is told", "exited", "Exited (137) 2 hours ago", true, "", "Killed: it ran out of memory"},
		{"a crash loop", "its last code is told", "restarting", "Restarting (2) 5 seconds ago", false, "", "Keeps restarting, last exit code 2"},
		{"a paused container", "it is fine", "paused", "Up 2 hours (Paused)", false, "", ""},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN the page is read -> THEN "+c.then, func(t *testing.T) {
			f := docker.NewFake("1.47")
			f.Put(docker.Container{ID: "a", Names: []string{"/other/alias", "/a"}, State: c.state, Status: c.status}, map[string]any{"State": map[string]any{"OOMKilled": c.oom, "Error": c.err}})
			got := New(deps(f)).Data(t.Context()).Containers[0]
			if got.Name != "a" || got.Attention != c.want {
				t.Fatalf("%s: %q, want %q", got.Name, got.Attention, c.want)
			}
		})
	}
}

func deps(f *docker.Fake) Deps {
	return Deps{Client: docker.New(f.Dial), Installed: func() bool { return true }, Stopped: func(context.Context) bool { return false }}
}

func TestEngineState(t *testing.T) {
	refuse := func(err error) docker.Dial {
		return func(context.Context) (net.Conn, error) { return nil, err }
	}
	cases := []struct {
		given, then        string
		installed, stopped bool
		dial               error
		grant              error
		want               types.ContainerEngine
		wantDial           bool
	}{
		{"no Docker", "missing, socket untouched", false, false, nil, nil, types.ContainerEngine{State: types.EngineMissing}, false},
		{"a stopped Docker", "stopped, socket untouched: opening it would start Docker", true, true, nil, nil, types.ContainerEngine{State: types.EngineStopped}, false},
		{"a refused socket", "denied, with why", true, false, os.ErrPermission, errors.New("the socket belongs to root's group"), types.ContainerEngine{State: types.EngineDenied, Error: "the socket belongs to root's group"}, true},
		{"no socket", "stopped", true, false, os.ErrNotExist, nil, types.ContainerEngine{State: types.EngineStopped, Error: docker.ErrDown.Error()}, true},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN the page and a container are read -> THEN "+c.then, func(t *testing.T) {
			dialed := false
			dial := func(ctx context.Context) (net.Conn, error) { dialed = true; return refuse(c.dial)(ctx) }
			s := New(Deps{Client: docker.New(dial), Installed: func() bool { return c.installed }, Stopped: func(context.Context) bool { return c.stopped },
				Grant: func(context.Context) error { return c.grant }})
			d := s.Data(t.Context())
			if d.Engine != c.want || d.Containers == nil || d.Stacks == nil {
				t.Fatalf("data = %+v", d)
			}
			if _, err := s.Detail(t.Context(), "a"); err == nil {
				t.Fatal("a container was read")
			}
			if dialed != c.wantDial {
				t.Fatalf("dialed = %v", dialed)
			}
		})
	}
}

func TestUnitStopped(t *testing.T) {
	cases := []struct {
		given, then, show string
		want              bool
	}{
		{"a stopped unit", "stopped", "LoadState=loaded\nActiveState=inactive", true},
		{"a failed unit", "stopped", "LoadState=loaded\nActiveState=failed", true},
		{"a running unit", "not stopped", "LoadState=loaded\nActiveState=active", false},
		{"a unit systemd does not know", "its socket is asked", "LoadState=not-found\nActiveState=inactive", false},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN read -> THEN "+c.then, func(t *testing.T) {
			if got := UnitStopped(c.show); got != c.want {
				t.Fatalf("got %v", got)
			}
		})
	}
}

func TestSecrets(t *testing.T) {
	f := docker.NewFake("1.47")
	env := []string{"DB_PASSWORD=p4ss=word", "PIN_TOKEN=1234", "DATABASE_URL=postgres://app:url-pass@db/app", "TZ=UTC", "EMPTY_SECRET="}
	args := []string{"--token", "tok-123456", "--password=arg-secret", "--name", "web"}
	f.Put(docker.Container{ID: "a", Names: []string{"/a"}}, map[string]any{
		"Id": "a", "Path": "/app", "Args": args,
		"State": map[string]any{"StartedAt": "2026-12-01T10:00:00.5Z", "FinishedAt": "0001-01-01T00:00:00Z"},
		"Config": map[string]any{"Env": env, "Cmd": args, "Labels": map[string]string{"traefik.auth-token": "label-secret", "app.note": "uses p4ss=word"},
			"Healthcheck": map[string]any{"Test": []string{"CMD-SHELL", "curl -u app:p4ss=word localhost"}}},
		"HostConfig": map[string]any{"RestartPolicy": map[string]any{"Name": "on-failure", "MaximumRetryCount": 3}, "Memory": 9007199254740993},
	})
	s := New(deps(f))
	d, err := s.Detail(t.Context(), "a")
	if err != nil {
		t.Fatal(err)
	}
	whole := d.Command + d.Inspect
	for _, e := range d.Env {
		whole += " " + e.Name + "=" + e.Value
	}
	for _, secret := range []string{"p4ss=word", "1234\"", "url-pass", "tok-123456", "arg-secret", "label-secret"} {
		if strings.Contains(whole, secret) {
			t.Errorf("%s is in the answer: %s", secret, whole)
		}
	}
	for _, kept := range []string{"TZ=UTC", "--name web", "9007199254740993"} {
		if !strings.Contains(whole, kept) {
			t.Errorf("%s is not in the answer", kept)
		}
	}
	if d.Restart != "on-failure:3" || d.StartedAt != "2026-12-01T10:00:00Z" || d.FinishedAt != "" {
		t.Errorf("detail = %+v", d)
	}
	if v, err := s.Secret(t.Context(), "a", "DB_PASSWORD"); err != nil || v.Value != "p4ss=word" {
		t.Errorf("secret = %+v %v", v, err)
	}
	for _, miss := range [][2]string{{"a", "NOPE"}, {"b", "DB_PASSWORD"}} {
		if _, err := s.Secret(t.Context(), miss[0], miss[1]); !errors.Is(err, ErrNotFound) {
			t.Errorf("%v: err = %v", miss, err)
		}
	}
}

func TestSubscribe(t *testing.T) {
	f := docker.NewFake("1.47")
	s := New(deps(f))
	next := func(ch <-chan types.ContainersData, want int) {
		t.Helper()
		for deadline := time.After(5 * time.Second); ; {
			select {
			case d := <-ch:
				if len(d.Containers) == want {
					return
				}
			case <-deadline:
				t.Fatalf("never saw %d containers", want)
			}
		}
	}
	a, stopA := s.Subscribe()
	next(a, 0)
	b, stopB := s.Subscribe()
	next(b, 0) // a second page gets what is known at once
	waitWatchers(t, f, 1)
	f.Put(docker.Container{ID: "a", Names: []string{"/a"}, State: "running", Status: "Up 1 second"}, map[string]any{})
	next(a, 1)
	next(b, 1)
	stopA()
	stopA()
	waitWatchers(t, f, 1) // b still reads
	stopB()
	waitWatchers(t, f, 0)
	c, stopC := s.Subscribe()
	next(c, 1)
	stopC()
	waitWatchers(t, f, 0)
}

func waitWatchers(t *testing.T, f *docker.Fake, n int) {
	t.Helper()
	for i := 0; f.Watchers() != n; i++ {
		if i > 2000 {
			t.Fatalf("%d event streams, want %d", f.Watchers(), n)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// TestRealPage reads a real engine, never writing: set DOCKER_TEST_SOCKET.
func TestRealPage(t *testing.T) {
	sock := os.Getenv("DOCKER_TEST_SOCKET")
	if sock == "" {
		t.Skip("DOCKER_TEST_SOCKET not set")
	}
	s := New(Deps{Client: docker.New(docker.Unix(sock)), Installed: func() bool { return true }, Stopped: func(context.Context) bool { return false }})
	for _, c := range s.Data(t.Context()).Containers {
		d, err := s.Detail(t.Context(), c.ID)
		if err != nil {
			t.Error(err)
		}
		secrets := 0
		for _, e := range d.Env {
			if e.Secret {
				secrets++
			}
		}
		t.Logf("%s|%s|%s|%d|%v|%d env, %d secret|%s", c.Name, c.State, c.Stack, c.ExitCode, c.Ports, len(d.Env), secrets, c.Attention)
	}
}
