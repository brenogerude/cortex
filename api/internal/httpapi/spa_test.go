// internal/httpapi/spa_test.go
package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// An unmatched /api path is a missing route, so it must answer 404 JSON. Before
// the carve-out it fell through to the SPA and returned 200 text/html, which
// reaches the client as a JSON parse error and hides the real cause: an endpoint
// that is renamed, or a deployed binary older than the UI calling it.
func TestUnknownAPIPathIs404JSON(t *testing.T) {
	r, _ := newTestServer()
	for _, path := range []string{"/api", "/api/nope", "/api/history/cpu/extra"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))

		if w.Code != http.StatusNotFound {
			t.Fatalf("%s: want 404, got %d (%s)", path, w.Code, w.Body.String())
		}
		if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
			t.Fatalf("%s: want JSON content-type, got %q", path, ct)
		}
		if strings.Contains(w.Body.String(), "<!doctype") {
			t.Fatalf("%s: served the SPA instead of a 404: %s", path, w.Body.String())
		}
	}
}

// The carve-out must not break deep links: a non-API path the SPA owns still
// gets index.html so react-router can route it client-side.
func TestUnknownNonAPIPathServesSPA(t *testing.T) {
	r, _ := newTestServer()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/storage/pool-1", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "<!doctype html>app") {
		t.Fatalf("want the SPA index, got %s", w.Body.String())
	}
}

// A path that merely starts with the letters "api" is NOT the API prefix and
// must still reach the SPA, or a client route like /apiary would 404.
func TestAPIPrefixIsExact(t *testing.T) {
	r, _ := newTestServer()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/apiary", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("want 200 for /apiary, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "<!doctype html>app") {
		t.Fatalf("want the SPA index for /apiary, got %s", w.Body.String())
	}
}

// A module's engine has no SPA: it answers its core's RPC only, so every
// unmatched path, page or API, is a 404 JSON and never a panic.
func TestNoSPAAnswers404(t *testing.T) {
	cases := []struct {
		given, when, then string
		path              string
	}{
		{given: "a module engine", when: "a page is asked", then: "404 JSON", path: "/storage/pool-1"},
		{given: "a module engine", when: "the root is asked", then: "404 JSON", path: "/"},
		{given: "a module engine", when: "an unknown API path is asked", then: "404 JSON", path: "/api/nope"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			r := gin.New()
			registerSPA(r, nil, nil)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, c.path, nil))
			if w.Code != http.StatusNotFound || !strings.Contains(w.Header().Get("Content-Type"), "application/json") {
				t.Fatalf("got %d %q %s", w.Code, w.Header().Get("Content-Type"), w.Body.String())
			}
		})
	}
}
