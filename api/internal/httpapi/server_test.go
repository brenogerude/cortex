// internal/httpapi/server_test.go
package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/auth"
	"cortex/api/internal/auth/sysauth"
	"cortex/api/internal/provider"
	"cortex/api/internal/store"
	"cortex/api/internal/types"
)

func newTestServer() (*gin.Engine, *auth.Manager) {
	gin.SetMode(gin.TestMode)
	st := store.New()
	// Seed every card slot without running collectors: they shell out to
	// smartctl/btrfs, which a unit test must never do.
	for _, id := range provider.CardIDs {
		st.SetCard(id, types.CardSlot{Data: map[string]any{}, LastRun: "t", LastOK: "t"})
	}
	am := auth.NewMemory(fakeVerifier{})
	spa := fstest.MapFS{"index.html": {Data: []byte("<!doctype html>app")}}
	return New(st, am, nil, spa), am
}

func TestStateRequiresAuth(t *testing.T) {
	r, _ := newTestServer()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", w.Code)
	}
}

// fakeVerifier accepts alice with password "pw".
type fakeVerifier struct{}

func (fakeVerifier) Verify(_ context.Context, user, pass string) error {
	if user == "alice" && pass == "pw" {
		return nil
	}
	return sysauth.ErrDenied
}

func post(r *gin.Engine, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func get(r *gin.Engine, path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestLoginThenState(t *testing.T) {
	r, _ := newTestServer()
	lw := post(r, "/api/login", `{"user":"alice","pass":"pw"}`)
	if lw.Code != http.StatusOK {
		t.Fatalf("login want 200, got %d", lw.Code)
	}
	cookie := lw.Result().Cookies()[0]

	sw := get(r, "/api/state", cookie)
	if sw.Code != http.StatusOK {
		t.Fatalf("state want 200, got %d", sw.Code)
	}
	var st types.State
	if err := json.Unmarshal(sw.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.Cards["drives"]; !ok {
		t.Fatalf("expected drives card in %s", sw.Body.String())
	}
}

func TestLoginFlow(t *testing.T) {
	good := `{"user":"alice","pass":"pw","remember":true}`
	bad := `{"user":"alice","pass":"nope"}`
	testCases := []struct {
		given, when, then string
		run               func(t *testing.T, r *gin.Engine)
	}{
		{"the right password", "login is posted", "200 {user} and a cookie that opens /api/me",
			func(t *testing.T, r *gin.Engine) {
				w := post(r, "/api/login", good)
				if w.Code != 200 || !strings.Contains(w.Body.String(), `"user":"alice"`) {
					t.Fatalf("login: %d %s", w.Code, w.Body.String())
				}
				ck := w.Result().Cookies()
				if len(ck) != 1 || !ck[0].HttpOnly || ck[0].MaxAge <= 0 {
					t.Fatalf("cookie: %+v", ck)
				}
				me := get(r, "/api/me", ck[0])
				if me.Code != 200 || me.Body.String() != `{"user":"alice"}` {
					t.Fatalf("me: %d %s", me.Code, me.Body.String())
				}
			}},
		{"no session", "/api/me is read", "401",
			func(t *testing.T, r *gin.Engine) {
				if w := get(r, "/api/me"); w.Code != 401 {
					t.Fatalf("got %d", w.Code)
				}
			}},
		{"a wrong password", "login is posted", "401 with the opaque message and no cookie",
			func(t *testing.T, r *gin.Engine) {
				w := post(r, "/api/login", bad)
				if w.Code != 401 || !strings.Contains(w.Body.String(), "invalid username or password") || len(w.Result().Cookies()) != 0 {
					t.Fatalf("got %d %s", w.Code, w.Body.String())
				}
			}},
		{"5 wrong passwords", "a 6th try comes, even with the right password", "429 with Retry-After",
			func(t *testing.T, r *gin.Engine) {
				for i := range 5 {
					if w := post(r, "/api/login", bad); w.Code != 401 {
						t.Fatalf("try %d: %d", i+1, w.Code)
					}
				}
				w := post(r, "/api/login", good)
				if w.Code != 429 || w.Header().Get("Retry-After") != "60" || !strings.Contains(w.Body.String(), `"retryAfter":60`) {
					t.Fatalf("got %d %q %s", w.Code, w.Header().Get("Retry-After"), w.Body.String())
				}
			}},
		{"a body over 4 KiB", "login is posted", "413 and no cookie",
			func(t *testing.T, r *gin.Engine) {
				w := post(r, "/api/login", `{"user":"alice","pass":"`+strings.Repeat("a", 5000)+`"}`)
				if w.Code != http.StatusRequestEntityTooLarge || len(w.Result().Cookies()) != 0 {
					t.Fatalf("got %d", w.Code)
				}
			}},
		{"malformed JSON", "login is posted", "400",
			func(t *testing.T, r *gin.Engine) {
				if w := post(r, "/api/login", `{`); w.Code != 400 {
					t.Fatalf("got %d", w.Code)
				}
			}},
		{"no session", "logout?all=1 is posted", "401",
			func(t *testing.T, r *gin.Engine) {
				if w := post(r, "/api/logout?all=1", ""); w.Code != 401 {
					t.Fatalf("got %d", w.Code)
				}
			}},
		{"two sessions", "one posts logout?all=1", "both are signed out",
			func(t *testing.T, r *gin.Engine) {
				a := post(r, "/api/login", good).Result().Cookies()[0]
				b := post(r, "/api/login", good).Result().Cookies()[0]
				if w := post(r, "/api/logout?all=1", "", a); w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("logout all: %d", w.Code)
				}
				for _, c := range []*http.Cookie{a, b} {
					if w := get(r, "/api/me", c); w.Code != 401 {
						t.Fatalf("still signed in: %d", w.Code)
					}
				}
			}},
		{"a session", "plain logout is posted", "that session is signed out",
			func(t *testing.T, r *gin.Engine) {
				a := post(r, "/api/login", good).Result().Cookies()[0]
				if w := post(r, "/api/logout", "", a); w.Code != 200 {
					t.Fatalf("logout: %d", w.Code)
				}
				if w := get(r, "/api/me", a); w.Code != 401 {
					t.Fatalf("still signed in: %d", w.Code)
				}
			}},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			r, _ := newTestServer()
			tc.run(t, r)
		})
	}
}

func TestSPAFallbackServesIndex(t *testing.T) {
	r, _ := newTestServer()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/control-panel/system-health", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "app") {
		t.Fatalf("SPA fallback failed: %d %s", w.Code, w.Body.String())
	}
}
