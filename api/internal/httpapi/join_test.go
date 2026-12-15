package httpapi

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/auth"
	"cortex/api/internal/cluster"
	"cortex/api/internal/store"
	"cortex/api/internal/types"
)

// fakeJoin is a cluster that accepts the token "good" and records what the
// join routes passed on.
type fakeJoin struct {
	fakeCluster
	base, pin, ip string
}

func (f *fakeJoin) CreateJoin(_ types.JoinRequest, base, pin string) (types.JoinTicket, error) {
	f.base, f.pin = base, pin
	return types.JoinTicket{Command: "curl " + base}, nil
}
func (f *fakeJoin) JoinSums(token string) (map[string]string, error) {
	if token != "good" {
		return nil, cluster.ErrJoinGone
	}
	return map[string]string{"cortex-core/arm64": strings.Repeat("ab", 32)}, nil
}
func (f *fakeJoin) JoinScript(token, base string) (string, error) {
	if token != "good" {
		return "", cluster.ErrJoinGone
	}
	return "#!/bin/sh\necho joining " + base + "\n", nil
}
func (f *fakeJoin) JoinBinary(string, string, string) (string, error) { return "", cluster.ErrJoinGone }
func (f *fakeJoin) ClaimJoin(_ context.Context, token, ip string, _ types.JoinClaim) (types.JoinBundle, error) {
	if token != "good" {
		return types.JoinBundle{}, cluster.ErrJoinGone
	}
	f.ip = ip
	return types.JoinBundle{Node: "nas2"}, nil
}

// The join routes are called by a machine that has no session: the token is
// its credential. Creating a join command still needs one.
func TestJoinRoutes(t *testing.T) {
	cases := []struct {
		given, when, then string
		method, path      string
		code              int
		body              string // substring
	}{
		{"no session", "the install script is fetched with a live token", "served", "GET", "/api/join/good/install.sh", 200, "echo joining http://192.168.1.157:8080"},
		{"no session", "the install script is fetched with a spent token", "a script that says why and fails", "GET", "/api/join/spent/install.sh", 200, "exit 1"},
		{"no session", "a live token is claimed", "the TCP peer is the node's address", "POST", "/api/join/good/claim", 200, `"node":"nas2"`},
		{"no session", "a spent token is claimed", "410", "POST", "/api/join/spent/claim", 410, "used or has expired"},
		{"no session", "a program is fetched with a spent token", "410", "GET", "/api/join/spent/bin/cortex-networkd/arm64", 410, "used or has expired"},
		{"no session", "the program sums are fetched with a live token", "each program's sha256", "GET", "/api/join/good/sums", 200, `"cortex-core/arm64":"abab`},
		{"no session", "the program sums are fetched with a spent token", "410", "GET", "/api/join/spent/sums", 410, "used or has expired"},
		{"no session", "a join command is created", "401: needs a login", "POST", "/api/agents/join", 401, ""},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			fj := &fakeJoin{}
			srv := New(store.New(), auth.NewMemory(nil), nil, fstest.MapFS{"index.html": {Data: []byte("spa")}}, WithCluster(fj))
			req := httptest.NewRequest(c.method, c.path, strings.NewReader(`{"csrs":{}}`))
			req.Host = "192.168.1.157:8080"
			req.RemoteAddr = "192.168.1.100:51234"
			req.Header.Set("X-Forwarded-For", "10.6.6.6")
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.body) {
				t.Fatalf("code %d body %s", rec.Code, rec.Body)
			}
			if strings.HasSuffix(c.path, "good/claim") && fj.ip != "192.168.1.100" {
				t.Fatalf("claim ip = %q, want the TCP peer, never X-Forwarded-For", fj.ip)
			}
		})
	}
}

// A join command created over https carries the pin of the served key; over
// http, or without a pin source, it carries none.
func TestJoinRoutesPin(t *testing.T) {
	const pin = "47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU="
	cases := []struct {
		given, when, then string
		url               string
		withPin           bool
		wantPin           string
	}{
		{"a master with a pin source", "the command is created over https", "the served key's pin",
			"https://192.168.1.157:8443/api/agents/join", true, pin},
		{"a master with a pin source", "the command is created over http", "no pin",
			"http://192.168.1.157:8080/api/agents/join", true, ""},
		{"a master with no pin source", "the command is created over https", "no pin",
			"https://192.168.1.157:8443/api/agents/join", false, ""},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			h := &handlers{cluster: &fakeJoin{}}
			if c.withPin {
				WithCertPin(func() string { return pin })(h)
			}
			if got := h.joinPin(httptest.NewRequest("POST", c.url, nil)); got != c.wantPin {
				t.Fatalf("pin = %q, want %q", got, c.wantPin)
			}
		})
	}
}

// Adding a module sends the node the served key's pin, or the node refuses
// the master's self-made certificate.
func TestAddServicePin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		given, when, then string
		url               string
		want              string
	}{
		{"a master on https", "a module is added to a node", "the pin goes along", "https://10.42.0.1:8080/api/nodes/opi5/services", "opi5 containers PIN"},
		{"a master on http", "a module is added to a node", "no pin", "http://10.42.0.1:8080/api/nodes/opi5/services", "opi5 containers "},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			fc := &fakeCluster{}
			h := &handlers{cluster: fc}
			WithCertPin(func() string { return "PIN" })(h)
			r := gin.New()
			registerAgents(r.Group("/api"), h)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest("POST", c.url, strings.NewReader(`{"module":"containers"}`)))
			if w.Code != 200 || fc.went != c.want {
				t.Fatalf("code %d, went %q, want %q", w.Code, fc.went, c.want)
			}
		})
	}
}
