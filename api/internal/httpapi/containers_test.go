package httpapi

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/containers"
)

func containersServer(t *testing.T) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	registerContainers(r.Group("/api"), &handlers{containers: containers.New(containers.DemoDeps(t.TempDir(), false))})
	return r
}

func TestContainersRoutes(t *testing.T) {
	r := containersServer(t)
	// grafana's id on the demo engine.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/containers", nil))
	body := w.Body.String()
	i := strings.Index(body, `"name":"grafana"`)
	if i < 0 {
		t.Fatal(body)
	}
	id := body[i-66 : i-2]
	gone := strings.Repeat("0", 64)
	cases := []struct {
		given, when, then string
		path              string
		code              int
		has, hasNot       string
	}{
		{"a container", "its record is read", "secrets are left out", "/api/containers/" + id, 200, "GF_SECURITY_ADMIN_PASSWORD", "demo-grafana-pass"},
		{"a secret", "its value is asked by name", "it is answered", "/api/containers/" + id + "/env/GF_SECURITY_ADMIN_PASSWORD", 200, "demo-grafana-pass", "demo-db-pass"},
		{"a container that is gone", "its record is read", "not found", "/api/containers/" + gone, 404, "no longer exists", ""},
		{"a name for an id", "its record is read", "refused", "/api/containers/grafana", 400, "invalid container id", ""},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, c.path, nil))
			got := w.Body.String()
			if w.Code != c.code || !strings.Contains(got, c.has) || c.hasNot != "" && strings.Contains(got, c.hasNot) {
				t.Fatalf("%d %s", w.Code, got)
			}
			if c.code != 400 && w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("the answer can be cached")
			}
		})
	}
}

func TestContainersStream(t *testing.T) {
	srv := httptest.NewServer(containersServer(t))
	defer srv.Close()
	res, err := http.Get(srv.URL + "/api/containers/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	line, err := bufio.NewReader(res.Body).ReadString('\n')
	if err != nil || line != "event: containers\n" {
		t.Fatalf("%q %v", line, err)
	}
}

func TestContainersActions(t *testing.T) {
	r := containersServer(t)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "10.42.0.7:5000"
		r.ServeHTTP(w, req)
		return w
	}
	idOf := func(name string) string {
		body := do(http.MethodGet, "/api/containers", "").Body.String()
		i := strings.Index(body, `"name":"`+name+`"`)
		return body[i-66 : i-2]
	}
	grafana, tunnel := "/api/containers/"+idOf("grafana"), "/api/containers/"+idOf("cloudflared")
	cases := []struct {
		given, when, then  string
		method, path, body string
		code               int
		has                string
	}{
		{"a running container", "it is removed", "Docker's refusal is told", http.MethodDelete, grafana, "", 409, "container is running"},
		{"a running container", "it is stopped with no body", "it stops", http.MethodPost, grafana + "/stop", "", 200, "true"},
		{"a stopped container", "it is removed", "it goes", http.MethodDelete, grafana, "{}", 200, "true"},
		{"the tunnel", "it is stopped", "its name is asked", http.MethodPost, tunnel + "/stop", "{}", 428, "type cloudflared"},
		{"the tunnel", "it is stopped with its name", "it stops", http.MethodPost, tunnel + "/stop", `{"confirm":"cloudflared"}`, 200, "true"},
		{"the tunnel", "its protection is turned off", "it is kept", http.MethodPut, tunnel + "/protected", `{"on":false}`, 200, "true"},
		{"a stack with a protected container", "it is stopped", "its name is asked", http.MethodPost, "/api/containers/stacks/media/stop", "", 428, "gluetun is protected"},
		{"no such stack", "it is started", "not found", http.MethodPost, "/api/containers/stacks/nope/start", "", 404, ""},
		{"an unknown verb", "it is sent", "there is no route", http.MethodPost, tunnel + "/explode", "", 404, ""},
		{"a broken body", "it is sent", "refused", http.MethodPost, tunnel + "/start", "{", 400, "invalid body"},
		{"names for ids", "logs are asked", "refused", http.MethodGet, "/api/containers/logs/stream?ids=grafana", "", 400, "invalid container ids"},
		{"what was done", "it is read", "address, action and refusal are told", http.MethodGet, "/api/containers/activity?name=grafana", "", 200, `"action":"remove","name":"grafana","stack":"monitoring","from":"10.42.0.7"`},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			if w := do(c.method, c.path, c.body); w.Code != c.code || !strings.Contains(w.Body.String(), c.has) {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
		})
	}
}
