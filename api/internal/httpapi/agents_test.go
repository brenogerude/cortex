package httpapi

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/auth"
	"cortex/api/internal/capability"
	"cortex/api/internal/cluster"
	"cortex/api/internal/store"
	"cortex/api/internal/types"
	"cortex/api/internal/webserver"
)

// fakeCluster records where a request went; it serves "gw" as its only agent.
type fakeCluster struct{ went string }

func (f *fakeCluster) List() types.AgentsData { return types.AgentsData{} }
func (f *fakeCluster) Link(context.Context, types.AgentLinkRequest) (types.AgentsData, error) {
	return types.AgentsData{}, nil
}
func (f *fakeCluster) Unlink(context.Context, string) (types.AgentsData, error) {
	return types.AgentsData{}, nil
}
func (f *fakeCluster) RemoveService(context.Context, string, string) (types.AgentsData, error) {
	return types.AgentsData{}, nil
}

func (f *fakeCluster) AddService(_ context.Context, node, module, _, pin string) (types.AgentsData, error) {
	f.went = node + " " + module + " " + pin
	return types.AgentsData{}, nil
}

func (f *fakeCluster) RenameNode(context.Context, string, string) (types.AgentsData, error) {
	return types.AgentsData{}, nil
}

func (f *fakeCluster) RefreshSpecs(context.Context, string) (types.AgentsData, error) {
	return types.AgentsData{}, nil
}
func (f *fakeCluster) PowerNode(_ context.Context, node, action string) error {
	if action != "reboot" && action != "poweroff" {
		return fmt.Errorf("%w: unknown action", cluster.ErrInvalid)
	}
	f.went = node + " " + action
	return nil
}

func (f *fakeCluster) UpdateNode(_ context.Context, node, _, _ string) (types.NodeUpdate, error) {
	return types.NodeUpdate{Node: node}, nil
}

func (f *fakeCluster) UnlinkNode(context.Context, string) (types.AgentsData, error) {
	return types.AgentsData{}, nil
}
func (f *fakeCluster) Owns(path string) bool { return capability.Owner(path) != "" }
func (f *fakeCluster) Forward(c *gin.Context) {
	f.went = "default"
	c.String(http.StatusOK, "default agent")
}
func (f *fakeCluster) SyncStatus() types.SyncStatus {
	return types.SyncStatus{Nodes: []types.NodeSync{}}
}
func (f *fakeCluster) Restore(context.Context, string, string) (types.NodeSync, error) {
	return types.NodeSync{}, nil
}
func (f *fakeCluster) Nodes() types.NodesData { return types.NodesData{} }
func (f *fakeCluster) Targets(name, path string) bool {
	return name == "gw" && capability.KindOf(path) != capability.MasterOnly
}
func (f *fakeCluster) ForwardTo(name string, c *gin.Context) {
	f.went = name
	c.String(http.StatusOK, "agent "+name)
}

// A master without a route of its own: the node a request names decides where
// it goes, and an explicit "local" never falls through to an agent.
func TestRemoteRouting(t *testing.T) {
	cases := []struct {
		given, when, then string
		header, path      string
		code              int
		went              string
	}{
		{"a remote network capability", "no node is named", "the default agent", "", "/api/gateway/lan", 200, "default"},
		{"a remote network capability", "gw is named", "gw", "gw", "/api/gateway/lan", 200, "gw"},
		{"a remote network capability", "the master's own node is named", "404, no agent", LocalNode, "/api/gateway/lan", 404, ""},
		{"a master-only path", "gw is named", "never forwarded: no route here", "gw", "/api/nope", 404, ""},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			fc := &fakeCluster{}
			srv := New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), nil, fstest.MapFS{"index.html": {Data: []byte("spa")}}, WithCluster(fc))
			req := httptest.NewRequest("PUT", c.path, strings.NewReader("{}"))
			if c.header != "" {
				req.Header.Set(NodeHeader, c.header)
			}
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			if rec.Code != c.code || fc.went != c.went {
				t.Fatalf("code %d went %q body %s", rec.Code, fc.went, rec.Body)
			}
		})
	}
}

// fakeModules is a node core's relay to the modules beside it: it owns the
// storage paths and records what it forwarded.
type fakeModules struct{ went string }

func (f *fakeModules) Owns(path string) bool { return capability.Owner(path) == "storage" }
func (f *fakeModules) Forward(c *gin.Context) {
	f.went = c.Request.URL.Path
	c.JSON(http.StatusOK, gin.H{})
}

func TestLocalModuleRouting(t *testing.T) {
	cases := []struct {
		given, when, then string
		path              string
		code              int
		went              string
	}{
		{"a node core with its storage module", "a pool page asks", "the request goes to the module", "/api/pools", 200, "/api/pools"},
		{"a node core with its storage module", "a network path asks", "no module owns it: 404", "/api/gateway/lan", 404, ""},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			fm := &fakeModules{}
			srv := New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), nil, fstest.MapFS{"index.html": {Data: []byte("spa")}}, WithLocalModules(fm))
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, httptest.NewRequest("GET", c.path, nil))
			if rec.Code != c.code || fm.went != c.went {
				t.Fatalf("code %d went %q body %s", rec.Code, fm.went, rec.Body)
			}
		})
	}
}

// masterURL names the master as the browser reached it: the request itself
// when nothing sits in front, the forwarded scheme and host only from a
// trusted proxy.
func TestMasterURL(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name   string
		env    string
		proxy  bool
		remote string
		want   string
	}{
		{name: "plain request", env: "off", remote: "192.0.2.50:5000", want: "http://core:8080"},
		{name: "trusted proxy", proxy: true, remote: "192.0.2.1:5000", want: "https://nas.example.com"},
		{name: "untrusted address", proxy: true, remote: "198.51.100.9:5000", want: "http://core:8080"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CORTEX_TLS", tc.env)
			r := gin.New()
			r.GET("/u", func(c *gin.Context) { c.String(http.StatusOK, masterURL(c)) })
			ws, err := webserver.New(t.TempDir(), r)
			if err != nil {
				t.Fatalf("webserver.New: %v", err)
			}
			if tc.proxy {
				if err := ws.Apply(webserver.Settings{Mode: webserver.ModeProxy, TrustedProxies: []string{"192.0.2.1"}}); err != nil {
					t.Fatalf("Apply: %v", err)
				}
			}
			req := httptest.NewRequest(http.MethodGet, "http://core:8080/u", nil)
			req.RemoteAddr = tc.remote
			req.Header.Set("X-Forwarded-Proto", "https")
			req.Header.Set("X-Forwarded-Host", "nas.example.com")
			w := httptest.NewRecorder()
			ws.ServeHTTP(w, req)
			body, _ := io.ReadAll(w.Body)
			if w.Code != http.StatusOK || string(body) != tc.want {
				t.Fatalf("got %d %q, want %q", w.Code, body, tc.want)
			}
		})
	}
}
