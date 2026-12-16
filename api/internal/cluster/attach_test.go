package cluster_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"

	"cortex/api/internal/agentsrv"
	"cortex/api/internal/auth"
	"cortex/api/internal/cluster"
	"cortex/api/internal/containers"
	"cortex/api/internal/httpapi"
	"cortex/api/internal/types"
	"cortex/api/lib/docker"
	"cortex/api/pkg/shared/node"
	"cortex/api/pkg/shared/rpc"
)

// terminalRig is a page's way to a shell: WebSocket, core, the module's
// socket and routes, a fake engine. (A node in between: rpc's relay test.)
func terminalRig(t *testing.T) (*docker.Fake, *httptest.Server) {
	gin.SetMode(gin.TestMode)
	f := docker.NewFake("1.47")
	f.NoShell = "tiny"
	for i, image := range []string{"nginx", "tiny"} {
		f.Put(docker.Container{ID: strings.Repeat(string(rune('a'+i)), 64), Names: []string{"/" + image}, Image: image, State: "running"},
			map[string]any{"State": map[string]any{"Running": true}})
	}
	dir := t.TempDir()
	sv := containers.New(containers.Deps{Client: docker.New(f.Dial), Dir: filepath.Join(dir, "data"),
		Installed: func() bool { return true }, Stopped: func(context.Context) bool { return false }})
	// A unix socket path is short: t.TempDir's can be too long.
	run, err := os.MkdirTemp("/tmp", "term")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(run) })
	ln, err := rpc.ListenLocal(filepath.Join(run, "s"))
	if err != nil {
		t.Fatal(err)
	}
	srv := rpc.NewLocalServer(&agentsrv.Server{Name: "containersd", Started: time.Now(),
		Self:    node.Spec{Role: node.Agent, Capabilities: []node.Capability{node.Containers}},
		Handler: httpapi.New(nil, auth.NewMemory(nil, auth.WithSkipAuth(true)), nil, nil, httpapi.WithContainers(sv))})
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(srv.Stop)
	cl, err := rpc.DialLocal(filepath.Join(run, "s"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cl.Close() })

	r := gin.New()
	r.GET("/api/*path", func(c *gin.Context) { cluster.Relay(c, cl, "opi5") })
	page := httptest.NewServer(r)
	t.Cleanup(page.Close)
	return f, page
}

func TestTerminal(t *testing.T) {
	const nginx, tiny = "a", "b"
	for _, tc := range []struct {
		given, when, then string
		id                string
		query             string
		do                func(t *testing.T, ws *websocket.Conn)
		want              string // in what was printed
		end               string // why it ended
	}{
		{given: "a running container", when: "exit is typed", then: "the shell ends", id: nginx, query: "?node=opi5-containers&user=app",
			do:   func(t *testing.T, ws *websocket.Conn) { typed(t, ws, "whoami\rexit\r") },
			want: "app@nginx:/# whoami\r\napp\r\n", end: "The shell ended."},
		{given: "a page of 132 by 50", when: "the shell asks its size", then: "it is that", id: nginx,
			do: func(t *testing.T, ws *websocket.Conn) {
				b, _ := json.Marshal(types.TerminalMessage{Cols: 132, Rows: 50})
				if err := ws.Write(t.Context(), websocket.MessageText, b); err != nil {
					t.Fatal(err)
				}
				time.Sleep(50 * time.Millisecond)
				typed(t, ws, "stty size\rexit\r")
			}, want: "50 132", end: "The shell ended."},
		{given: "an image without a shell", when: "opened", then: "it says so", id: tiny, do: func(*testing.T, *websocket.Conn) {}, end: "This container has no shell"},
		{given: "a bad user name", when: "opened", then: "it is refused", id: nginx, query: "?user=a%20b", do: func(*testing.T, *websocket.Conn) {}, end: "not valid"},
		{given: "a container that is gone", when: "opened", then: "it says so", id: "c", do: func(*testing.T, *websocket.Conn) {}, end: "no longer exists"},
	} {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			f, page := terminalRig(t)
			ws, _, err := websocket.Dial(t.Context(), page.URL+"/api/containers/"+strings.Repeat(tc.id, 64)+"/terminal"+tc.query, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer ws.CloseNow()
			tc.do(t, ws)
			out, end := "", ""
			for {
				kind, b, err := ws.Read(t.Context())
				if err != nil {
					break
				}
				if kind == websocket.MessageText {
					var m types.TerminalMessage
					_ = json.Unmarshal(b, &m)
					end = m.End
				} else {
					out += string(b)
				}
			}
			if !strings.Contains(out, tc.want) || !strings.Contains(end, tc.end) || strings.Contains(out, "\x01") {
				t.Errorf("printed %q, ended %q", out, end)
			}
			if n := f.Terminals(); n != 0 {
				t.Errorf("%d shells left", n)
			}
		})
	}
}

func TestTerminalLeftBehind(t *testing.T) {
	f, page := terminalRig(t)
	ws, _, err := websocket.Dial(t.Context(), page.URL+"/api/containers/"+strings.Repeat("a", 64)+"/terminal", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ws.Read(t.Context()); err != nil || f.Terminals() != 1 {
		t.Fatalf("no shell: %v", err)
	}
	ws.CloseNow() // the tab is gone, no goodbye
	for range 100 {
		if f.Terminals() == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("the shell still runs")
}

func typed(t *testing.T, ws *websocket.Conn, s string) {
	t.Helper()
	if err := ws.Write(t.Context(), websocket.MessageBinary, []byte(s)); err != nil {
		t.Fatal(err)
	}
}
