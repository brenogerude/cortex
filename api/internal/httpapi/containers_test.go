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

func containersServer() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	registerContainers(r.Group("/api"), &handlers{containers: containers.New(containers.DemoDeps())})
	return r
}

func TestContainersRoutes(t *testing.T) {
	r := containersServer()
	for _, rt := range r.Routes() {
		if rt.Method != http.MethodGet {
			t.Errorf("%s %s: this page only reads", rt.Method, rt.Path)
		}
	}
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
	srv := httptest.NewServer(containersServer())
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
