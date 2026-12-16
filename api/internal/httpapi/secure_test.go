// internal/httpapi/secure_test.go
package httpapi

import (
	"bytes"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/auth"
	"cortex/api/internal/store"
)

func TestSecureHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		given, when, then string
		path              string
		https             bool
		wantHSTS          bool
		wantNoStore       bool
	}{
		{given: "the SPA over http", when: "the page loads", then: "headers set, no HSTS, cacheable",
			path: "/"},
		{given: "the SPA over https", when: "the page loads", then: "headers set with HSTS",
			path: "/", https: true, wantHSTS: true},
		{given: "the API over http", when: "config is read", then: "headers set, no-store",
			path: "/api/config", wantNoStore: true},
		{given: "the API over https", when: "a missing route is read", then: "headers set with HSTS and no-store",
			path: "/api/nope", https: true, wantHSTS: true, wantNoStore: true},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			srv := New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), nil,
				fstest.MapFS{"index.html": {Data: []byte("<!doctype html>app")}})
			req := httptest.NewRequest(http.MethodGet, c.path, nil)
			if c.https {
				req.TLS = &tls.ConnectionState{}
			}
			w := httptest.NewRecorder()
			srv.ServeHTTP(w, req)
			for k, v := range staticSecurityHeaders {
				if got := w.Header().Get(k); got != v {
					t.Fatalf("%s = %q, want %q", k, got, v)
				}
			}
			if got := w.Header().Get("Strict-Transport-Security") != ""; got != c.wantHSTS {
				t.Fatalf("HSTS present %v, want %v", got, c.wantHSTS)
			}
			if got := w.Header().Get("Cache-Control") == "no-store"; got != c.wantNoStore {
				t.Fatalf("no-store %v, want %v", got, c.wantNoStore)
			}
		})
	}
}

func TestSecureRequests(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		given, when, then string
		method, path      string
		header            map[string]string
		body              []byte
		want              int
	}{
		{given: "a page on another origin", when: "it POSTs to the API", then: "403",
			method: http.MethodPost, path: "/api/x",
			header: map[string]string{"Origin": "https://evil.example", "Content-Type": "application/json"}, body: []byte(`{}`), want: http.StatusForbidden},
		{given: "the dashboard itself", when: "it POSTs with its own Origin", then: "200",
			method: http.MethodPost, path: "/api/x",
			header: map[string]string{"Origin": "http://nas.local", "Content-Type": "application/json"}, body: []byte(`{}`), want: http.StatusOK},
		{given: "the dashboard itself", when: "it POSTs with Sec-Fetch-Site same-origin", then: "200",
			method: http.MethodPost, path: "/api/x",
			header: map[string]string{"Sec-Fetch-Site": "same-origin", "Content-Type": "application/json"}, body: []byte(`{}`), want: http.StatusOK},
		{given: "a cross-site browser request", when: "Sec-Fetch-Site says cross-site", then: "403",
			method: http.MethodPost, path: "/api/x",
			header: map[string]string{"Sec-Fetch-Site": "cross-site", "Content-Type": "application/json"}, body: []byte(`{}`), want: http.StatusForbidden},
		{given: "a cross-site browser request", when: "it is a GET", then: "200",
			method: http.MethodGet, path: "/api/x",
			header: map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}, want: http.StatusOK},
		{given: "a form without browser headers", when: "it posts text/plain", then: "403",
			method: http.MethodPost, path: "/api/x",
			header: map[string]string{"Content-Type": "text/plain"}, body: []byte(`{}`), want: http.StatusForbidden},
		{given: "a script without browser headers", when: "it posts JSON", then: "200",
			method: http.MethodPost, path: "/api/x",
			header: map[string]string{"Content-Type": "application/json; charset=utf-8"}, body: []byte(`{}`), want: http.StatusOK},
		{given: "a script without browser headers", when: "it posts an empty body", then: "200",
			method: http.MethodPost, path: "/api/x", want: http.StatusOK},
		{given: "a 9 MiB body", when: "it is posted to the API", then: "413",
			method: http.MethodPost, path: "/api/x",
			header: map[string]string{"Content-Type": "application/json"}, body: bytes.Repeat([]byte("a"), 9<<20), want: http.StatusRequestEntityTooLarge},
		{given: "another site with this browser's cookie", when: "it opens a WebSocket", then: "403",
			method: http.MethodGet, path: "/api/ping", header: map[string]string{"Upgrade": "websocket", "Origin": "https://evil.example"}, want: http.StatusForbidden},
		{given: "curl on a joining machine", when: "it claims without Origin", then: "200",
			method: http.MethodPost, path: "/api/join/tok/claim",
			header: map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, body: []byte(`a=b`), want: http.StatusOK},
		{given: "a join claim", when: "its body passes 64 KiB", then: "413",
			method: http.MethodPost, path: "/api/join/tok/claim",
			header: map[string]string{"Content-Type": "application/json"}, body: bytes.Repeat([]byte("a"), 65<<10), want: http.StatusRequestEntityTooLarge},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			r := gin.New()
			r.Use(secureMiddleware())
			ok := func(c *gin.Context) { c.Status(http.StatusOK) }
			r.GET("/api/x", ok)
			r.POST("/api/x", ok)
			r.POST("/api/join/:token/claim", ok)
			var body *bytes.Reader
			if c.body != nil {
				body = bytes.NewReader(c.body)
			}
			var req *http.Request
			if body != nil {
				req = httptest.NewRequest(c.method, "http://nas.local"+c.path, body)
			} else {
				req = httptest.NewRequest(c.method, "http://nas.local"+c.path, strings.NewReader(""))
				req.ContentLength = 0
			}
			for k, v := range c.header {
				req.Header.Set(k, v)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != c.want {
				t.Fatalf("status %d, want %d (%s)", w.Code, c.want, w.Body.String())
			}
		})
	}
}
