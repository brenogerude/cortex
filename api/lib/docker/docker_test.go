package docker

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVersionNegotiation(t *testing.T) {
	cases := []struct {
		given, when, then string
		engine, want      string
	}{
		{"a newer engine", "containers are listed", "this client's version is used", "1.57", maxAPI},
		{"an older engine", "containers are listed", "the engine's version is used", "1.41", "1.41"},
		{"an engine with a one-digit minor", "containers are listed", "versions compare as numbers", "1.9", "1.9"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			f := NewFake(c.engine)
			if _, err := New(f.Dial).Containers(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.Paths(), ","); got != "GET /version,GET /v"+c.want+"/containers/json" {
				t.Fatalf("requests = %s", got)
			}
		})
	}
}

func TestErrors(t *testing.T) {
	denied := func(context.Context) (net.Conn, error) { return nil, &net.OpError{Op: "dial", Err: fs.ErrPermission} }
	f := NewFake("1.47")
	cases := []struct {
		given, when, then string
		dial              Dial
		want              error
	}{
		{"no socket", "a container is inspected", "Docker is down", Unix(filepath.Join(t.TempDir(), "none.sock")), ErrDown},
		{"a socket of another group", "a container is inspected", "access is denied", denied, ErrDenied},
		{"a container that is gone", "it is inspected", "not found", f.Dial, ErrNotFound},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			if _, err := New(c.dial).Inspect(t.Context(), "x"); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
}

func TestWatch(t *testing.T) {
	f := NewFake("1.47")
	ctx, cancel := context.WithCancel(t.Context())
	changed, ended := make(chan struct{}, 8), make(chan error, 1)
	go func() { ended <- New(f.Dial).Watch(ctx, func() { changed <- struct{}{} }) }()
	for f.Watchers() == 0 {
		time.Sleep(time.Millisecond)
	}
	f.Emit("exec_start: /healthcheck") // a health probe: no change
	f.Emit("die")
	<-changed
	if len(changed) != 0 {
		t.Fatal("a health probe counted as a change")
	}
	cancel()
	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestGrant(t *testing.T) {
	cases := []struct {
		given, when, then string
		owner             int
		groups            []int
		member            bool
		runErr            error
		restart           bool
		ran, wantErr      string
	}{
		{"a user outside the group", "access is granted", "it is added, then a restart", 998, []int{1000}, false, nil, true, "usermod -aG docker cortex", ""},
		{"a user added since the start", "access is granted", "only a restart", 998, []int{1000}, true, nil, true, "", ""},
		{"a process that has the group", "access is granted", "no restart loop", 998, []int{1000, 998}, true, nil, false, "", "still refuses"},
		{"a socket of root's group", "access is granted", "refused: that group is root", 0, []int{1000}, false, nil, false, "", "root's group"},
		{"no sudo", "access is granted", "why is told", 998, []int{1000}, false, errors.New("exit status 1"), false, "usermod -aG docker cortex", "add cortex to group docker"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			ran := ""
			a := Access{
				Owner:  func() (int, error) { return c.owner, nil },
				Groups: func() ([]int, error) { return c.groups, nil },
				Member: func(int) (string, string, bool, error) { return "cortex", "docker", c.member, nil },
				Run: func(_ context.Context, argv []string) (string, error) {
					ran = strings.Join(argv, " ")
					return "", c.runErr
				},
			}
			restart, err := a.Grant(t.Context())
			if restart != c.restart || ran != c.ran {
				t.Fatalf("restart %v, ran %q", restart, ran)
			}
			if c.wantErr == "" && err != nil || c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)) {
				t.Fatalf("err = %v, want %q", err, c.wantErr)
			}
		})
	}
}

// TestRealEngine reads a real engine, never writing: set DOCKER_TEST_SOCKET.
func TestRealEngine(t *testing.T) {
	sock := os.Getenv("DOCKER_TEST_SOCKET")
	if sock == "" {
		t.Skip("DOCKER_TEST_SOCKET not set")
	}
	c := New(Unix(sock))
	list, err := c.Containers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range list {
		if _, err := c.Inspect(t.Context(), x.ID); err != nil {
			t.Error(err)
		}
	}
	t.Logf("%+v: %d containers", c.ver, len(list))
}
