// internal/auth/auth_test.go
package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"cortex/api/internal/auth/sysauth"
)

func title(given, when, then string) string {
	return "GIVEN " + given + ": WHEN " + when + " -> THEN " + then
}

// fakeVerifier accepts one user and password.
type fakeVerifier struct{ user, pass string }

func (f fakeVerifier) Verify(_ context.Context, user, pass string) error {
	if user == f.user && pass == f.pass {
		return nil
	}
	return sysauth.ErrDenied
}

// clock is a settable time source.
type clock struct{ t time.Time }

func (c *clock) Now() time.Time      { return c.t }
func (c *clock) Add(d time.Duration) { c.t = c.t.Add(d) }

func newClock() *clock { return &clock{t: time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)} }

func memWithClock(c *clock, o ...Option) *Manager {
	return NewMemory(fakeVerifier{"alice", "pw"}, append([]Option{WithClock(c.Now)}, o...)...)
}

// call runs one request through a router holding the gated route (which
// echoes the user) and the logout route.
func call(m *Manager, method, path, token string) *httptest.ResponseRecorder {
	return callReq(m, httptest.NewRequest(method, path, nil), cookieName, token)
}

func callReq(m *Manager, req *http.Request, name, token string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/api/x", m.Middleware(), func(c *gin.Context) { c.String(200, c.GetString("user")) })
	r.POST("/api/logout", func(c *gin.Context) { m.Logout(c); c.Status(200) })
	if token != "" {
		req.AddCookie(&http.Cookie{Name: name, Value: token})
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func sessionCookie(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func plainReq() *gin.Context {
	return &gin.Context{Request: httptest.NewRequest("GET", "/", nil)}
}

func TestLoginUsesVerifier(t *testing.T) {
	testCases := []struct {
		given, when, then string
		v                 sysauth.Verifier
		user, pass        string
		wantErr           bool
	}{
		{"a verifier", "the credentials match", "nil", fakeVerifier{"alice", "pw"}, "alice", "pw", false},
		{"a verifier", "the password is wrong", "ErrDenied", fakeVerifier{"alice", "pw"}, "alice", "nope", true},
		{"no verifier", "any credentials", "ErrDenied", nil, "alice", "pw", true},
	}
	for _, tc := range testCases {
		t.Run(title(tc.given, tc.when, tc.then), func(t *testing.T) {
			err := NewMemory(tc.v).Login(context.Background(), tc.user, tc.pass)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v", err)
			}
			if err != nil && err != sysauth.ErrDenied {
				t.Fatalf("error must be opaque, got %v", err)
			}
		})
	}
}

// resign returns token's verified claims, changed by edit, signed by
// method with key.
func resign(t *testing.T, m *Manager, token string, method jwt.SigningMethod, key any, edit func(*claims)) string {
	t.Helper()
	cl, err := m.parse(token)
	if err != nil {
		t.Fatal(err)
	}
	if edit != nil {
		edit(cl)
	}
	s, err := jwt.NewWithClaims(method, cl).SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMiddlewareTokens(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	testCases := []struct {
		given, when, then string
		token             func(t *testing.T, m *Manager, valid string, c *clock) string
		want              int
	}{
		{"a fresh login", "its token is presented", "200 and the user is set",
			func(_ *testing.T, _ *Manager, v string, _ *clock) string { return v }, 200},
		{"no cookie", "a gated route is hit", "401",
			func(*testing.T, *Manager, string, *clock) string { return "" }, 401},
		{"a token", "its payload says sub=root but keeps the signature", "401",
			func(_ *testing.T, _ *Manager, v string, _ *clock) string {
				parts := strings.Split(v, ".")
				b, _ := base64.RawURLEncoding.DecodeString(parts[1])
				var body map[string]any
				json.Unmarshal(b, &body)
				body["sub"] = "root"
				nb, _ := json.Marshal(body)
				parts[1] = base64.RawURLEncoding.EncodeToString(nb)
				return strings.Join(parts, ".")
			}, 401},
		{"a token", "one signature byte is flipped", "401",
			func(_ *testing.T, _ *Manager, v string, _ *clock) string {
				parts := strings.Split(v, ".")
				sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
				sig[0] ^= 0xff
				parts[2] = base64.RawURLEncoding.EncodeToString(sig)
				return strings.Join(parts, ".")
			}, 401},
		{"a live session", "its claims come back with alg none", "401",
			func(t *testing.T, m *Manager, v string, _ *clock) string {
				return resign(t, m, v, jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, nil)
			}, 401},
		{"a live session", "its claims are signed HS256 with another key", "401",
			func(t *testing.T, m *Manager, v string, _ *clock) string {
				return resign(t, m, v, jwt.SigningMethodHS256, randomBytes(32), nil)
			}, 401},
		{"a live session", "its claims are signed RS256", "401",
			func(t *testing.T, m *Manager, v string, _ *clock) string {
				return resign(t, m, v, jwt.SigningMethodRS256, rsaKey, nil)
			}, 401},
		{"a 12 h token", "13 h pass", "401 (expired)",
			func(_ *testing.T, _ *Manager, v string, c *clock) string { c.Add(13 * time.Hour); return v }, 401},
		{"a live session", "nbf is an hour ahead", "401",
			func(t *testing.T, m *Manager, v string, c *clock) string {
				return resign(t, m, v, jwt.SigningMethodHS256, m.key, func(cl *claims) {
					cl.NotBefore = jwt.NewNumericDate(c.Now().Add(time.Hour))
				})
			}, 401},
		{"a live session", "the issuer is not cortex", "401",
			func(t *testing.T, m *Manager, v string, _ *clock) string {
				return resign(t, m, v, jwt.SigningMethodHS256, m.key, func(cl *claims) { cl.Issuer = "evil" })
			}, 401},
		{"a live session", "the audience is not cortex-ui", "401",
			func(t *testing.T, m *Manager, v string, _ *clock) string {
				return resign(t, m, v, jwt.SigningMethodHS256, m.key, func(cl *claims) { cl.Audience = jwt.ClaimStrings{"other"} })
			}, 401},
		{"a validly signed token", "its jti has no session row", "401",
			func(t *testing.T, m *Manager, v string, _ *clock) string {
				return resign(t, m, v, jwt.SigningMethodHS256, m.key, func(cl *claims) { cl.ID = "unknown" })
			}, 401},
		{"a live session", "the token is re-signed for another user", "401",
			func(t *testing.T, m *Manager, v string, _ *clock) string {
				return resign(t, m, v, jwt.SigningMethodHS256, m.key, func(cl *claims) { cl.Subject = "root" })
			}, 401},
	}
	for _, tc := range testCases {
		t.Run(title(tc.given, tc.when, tc.then), func(t *testing.T) {
			c := newClock()
			m := memWithClock(c)
			valid, _ := m.Issue("alice", false, "test")
			w := call(m, http.MethodGet, "/api/x", tc.token(t, m, valid, c))
			if w.Code != tc.want {
				t.Fatalf("want %d, got %d", tc.want, w.Code)
			}
			if tc.want == 200 && w.Body.String() != "alice" {
				t.Fatalf("user = %q, want alice", w.Body.String())
			}
			if tc.want == 401 {
				if !strings.Contains(w.Body.String(), `"unauthorized"`) {
					t.Fatalf("body = %s", w.Body.String())
				}
				if ck := sessionCookie(w, cookieName); ck == nil || ck.MaxAge >= 0 {
					t.Fatalf("401 must clear the cookie, got %v", w.Header().Values("Set-Cookie"))
				}
			}
		})
	}
}

func TestRevocation(t *testing.T) {
	testCases := []struct {
		given, when, then string
		revoke            func(t *testing.T, m *Manager, tok string)
	}{
		{"a live session", "it logs out", "its token is refused",
			func(_ *testing.T, m *Manager, tok string) { call(m, http.MethodPost, "/api/logout", tok) }},
		{"a live session", "every session is revoked", "its token is refused",
			func(_ *testing.T, m *Manager, _ string) { m.RevokeAll() }},
		{"a live session", "it is revoked by its listed id", "its token is refused",
			func(t *testing.T, m *Manager, _ string) {
				ss := m.SessionsFor(plainReq())
				if len(ss) != 1 || !m.Revoke(ss[0].ID) {
					t.Fatalf("revoke by id failed: %+v", ss)
				}
			}},
	}
	for _, tc := range testCases {
		t.Run(title(tc.given, tc.when, tc.then), func(t *testing.T) {
			dir := t.TempDir()
			m, err := Open(dir, nil)
			if err != nil {
				t.Fatal(err)
			}
			tok, _ := m.Issue("alice", true, "")
			if w := call(m, http.MethodGet, "/api/x", tok); w.Code != 200 {
				t.Fatalf("before: %d", w.Code)
			}
			tc.revoke(t, m, tok)
			if w := call(m, http.MethodGet, "/api/x", tok); w.Code != 401 {
				t.Fatalf("same process: want 401, got %d", w.Code)
			}
			again, _ := Open(dir, nil)
			if w := call(again, http.MethodGet, "/api/x", tok); w.Code != 401 {
				t.Fatalf("after restart: want 401, got %d", w.Code)
			}
		})
	}
}

func TestLogoutClearsCookie(t *testing.T) {
	testCases := []struct {
		given, when, then string
		token             string
	}{
		{"no cookie", "logout is posted", "200 and the cookie expires", ""},
		{"a garbage cookie", "logout is posted", "200 and the cookie expires", "x.y.z"},
	}
	for _, tc := range testCases {
		t.Run(title(tc.given, tc.when, tc.then), func(t *testing.T) {
			w := call(NewMemory(nil), http.MethodPost, "/api/logout", tc.token)
			ck := sessionCookie(w, cookieName)
			if w.Code != 200 || ck == nil || ck.MaxAge >= 0 || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("got %d %v", w.Code, w.Header())
			}
		})
	}
}

func TestRenewal(t *testing.T) {
	testCases := []struct {
		given, when, then string
		remember          bool
		after             time.Duration
		renews            bool
	}{
		{"a 12 h session", "5 h pass", "no new cookie", false, 5 * time.Hour, false},
		{"a 12 h session", "7 h pass", "a new token; the old one dies after the grace", false, 7 * time.Hour, true},
		{"a 30 d session", "16 d pass", "a new remembered token", true, 16 * 24 * time.Hour, true},
	}
	for _, tc := range testCases {
		t.Run(title(tc.given, tc.when, tc.then), func(t *testing.T) {
			c := newClock()
			m := memWithClock(c)
			old, _ := m.Issue("alice", tc.remember, "")
			c.Add(tc.after)
			w := call(m, http.MethodGet, "/api/x", old)
			if w.Code != 200 {
				t.Fatalf("want 200, got %d", w.Code)
			}
			ck := sessionCookie(w, cookieName)
			if !tc.renews {
				if ck != nil {
					t.Fatalf("unexpected cookie %v", ck)
				}
				return
			}
			if ck == nil || ck.Value == old {
				t.Fatalf("want a fresh token, got %v", ck)
			}
			if tc.remember != (ck.MaxAge > 0) {
				t.Fatalf("remember=%v but MaxAge=%d", tc.remember, ck.MaxAge)
			}
			if w := call(m, http.MethodGet, "/api/x", old); w.Code != 200 || sessionCookie(w, cookieName) != nil {
				t.Fatalf("old token inside the grace: want 200 without a second renewal, got %d", w.Code)
			}
			c.Add(renewGrace + time.Second)
			if w := call(m, http.MethodGet, "/api/x", old); w.Code != 401 {
				t.Fatalf("old token after the grace: want 401, got %d", w.Code)
			}
			if w := call(m, http.MethodGet, "/api/x", ck.Value); w.Code != 200 || w.Body.String() != "alice" {
				t.Fatalf("new token: %d %q", w.Code, w.Body.String())
			}
			if n := len(m.SessionsFor(plainReq())); n != 1 {
				t.Fatalf("want 1 listed session after renewal, got %d", n)
			}
		})
	}
}

func TestCookieShape(t *testing.T) {
	testCases := []struct {
		given, when, then string
		remember, tls     bool
		name              string
		maxAge            int
	}{
		{"keep me signed in", "over plain HTTP", "30 d Max-Age, plain name, not Secure", true, false, cookieName, 30 * 24 * 3600},
		{"a browser session", "over plain HTTP", "no Max-Age", false, false, cookieName, 0},
		{"a browser session", "over TLS", "__Host- name and Secure", false, true, secureCookieName, 0},
	}
	for _, tc := range testCases {
		t.Run(title(tc.given, tc.when, tc.then), func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			m := NewMemory(nil)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "https://h/api/login", nil)
			if !tc.tls {
				c.Request.TLS = nil
			}
			tok, exp := m.Issue("alice", tc.remember, "")
			m.SetCookie(c, tok, exp, tc.remember)
			set := w.Header().Get("Set-Cookie")
			if !strings.HasPrefix(set, tc.name+"=") || !strings.Contains(set, "HttpOnly") ||
				!strings.Contains(set, "SameSite=Strict") || !strings.Contains(set, "Path=/") || strings.Contains(set, "Domain") {
				t.Fatalf("bad cookie %q", set)
			}
			if tc.tls != strings.Contains(set, "Secure") {
				t.Fatalf("Secure must follow TLS: %q", set)
			}
			if ck := sessionCookie(w, tc.name); ck.MaxAge != tc.maxAge {
				t.Fatalf("MaxAge = %d, want %d", ck.MaxAge, tc.maxAge)
			}
			// The middleware reads the same name it writes.
			req := httptest.NewRequest("GET", "https://h/api/x", nil)
			if !tc.tls {
				req.TLS = nil
			}
			if w := callReq(m, req, tc.name, tok); w.Code != 200 {
				t.Fatalf("cookie %s not accepted: %d", tc.name, w.Code)
			}
		})
	}
}

func TestSkipAuth(t *testing.T) {
	testCases := []struct {
		given, when, then string
		skip              bool
		want              int
	}{
		{"skip-auth", "a cookieless request arrives", "200 as dev", true, 200},
		{"no skip-auth", "a cookieless request arrives", "401", false, 401},
	}
	for _, tc := range testCases {
		t.Run(title(tc.given, tc.when, tc.then), func(t *testing.T) {
			m := NewMemory(nil, WithSkipAuth(tc.skip))
			w := call(m, http.MethodGet, "/api/x", "")
			if w.Code != tc.want || m.SkipAuth() != tc.skip {
				t.Fatalf("got %d", w.Code)
			}
			if tc.skip && w.Body.String() != "dev" {
				t.Fatalf("user = %q", w.Body.String())
			}
		})
	}
}

func TestPersistence(t *testing.T) {
	testCases := []struct {
		given, when, then string
		run               func(t *testing.T, dir string)
	}{
		{"a session", "a new process opens the same dir", "the token still works",
			func(t *testing.T, dir string) {
				a, _ := Open(dir, nil)
				tok, _ := a.Issue("alice", true, "")
				b, _ := Open(dir, nil)
				if w := call(b, http.MethodGet, "/api/x", tok); w.Code != 200 {
					t.Fatalf("got %d", w.Code)
				}
			}},
		{"two processes on one dir", "each issues a session", "each accepts the other's and keeps its own",
			func(t *testing.T, dir string) {
				a, _ := Open(dir, nil)
				b, _ := Open(dir, nil)
				ta, _ := a.Issue("alice", false, "")
				tb, _ := b.Issue("bob", false, "")
				for _, x := range []struct {
					m   *Manager
					tok string
				}{{b, ta}, {a, tb}, {a, ta}} {
					if w := call(x.m, http.MethodGet, "/api/x", x.tok); w.Code != 200 {
						t.Fatalf("got %d", w.Code)
					}
				}
			}},
		{"two processes on one dir", "one logs a session out", "the other refuses it at once",
			func(t *testing.T, dir string) {
				a, _ := Open(dir, nil)
				b, _ := Open(dir, nil)
				tok, _ := a.Issue("alice", false, "")
				if w := call(b, http.MethodGet, "/api/x", tok); w.Code != 200 {
					t.Fatalf("before: %d", w.Code)
				}
				call(a, http.MethodPost, "/api/logout", tok)
				if w := call(b, http.MethodGet, "/api/x", tok); w.Code != 401 {
					t.Fatalf("after: %d", w.Code)
				}
			}},
		{"a session", "the files are written", "they are 0600, the dir 0700, and the table holds no token",
			func(t *testing.T, dir string) {
				sub := filepath.Join(dir, "auth")
				m, _ := Open(sub, nil)
				tok, _ := m.Issue("alice", true, "")
				for _, f := range []string{keyFile, sessionsFile} {
					st, err := os.Stat(filepath.Join(sub, f))
					if err != nil || st.Mode().Perm() != 0o600 {
						t.Fatalf("%s: %v %v", f, st, err)
					}
				}
				if st, _ := os.Stat(sub); st.Mode().Perm() != 0o700 {
					t.Fatalf("dir mode %v", st.Mode().Perm())
				}
				b, _ := os.ReadFile(filepath.Join(sub, sessionsFile))
				cl, _ := m.parse(tok)
				if strings.Contains(string(b), cl.ID) || strings.Contains(string(b), tok) {
					t.Fatal("session file must store hashes only")
				}
			}},
		{"an old auth-key and pre-JWT rows", "Open runs", "the key file is deleted and the rows dropped",
			func(t *testing.T, dir string) {
				os.WriteFile(filepath.Join(dir, legacyKeyFile), []byte(strings.Repeat("ab", 32)), 0o600)
				os.WriteFile(filepath.Join(dir, sessionsFile), []byte(`{"aa":{"expires":"2999-01-01T00:00:00Z","remember":true}}`), 0o600)
				m, err := Open(dir, nil)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(filepath.Join(dir, legacyKeyFile)); !os.IsNotExist(err) {
					t.Fatalf("auth-key still there: %v", err)
				}
				if _, err := os.Stat(filepath.Join(dir, keyFile)); err != nil {
					t.Fatal(err)
				}
				if len(m.sess) != 0 {
					t.Fatalf("legacy rows kept: %v", m.sess)
				}
			}},
		{"a corrupt session table", "Open runs", "it starts empty without error",
			func(t *testing.T, dir string) {
				os.WriteFile(filepath.Join(dir, sessionsFile), []byte("{"), 0o600)
				m, err := Open(dir, nil)
				if err != nil || len(m.sess) != 0 {
					t.Fatalf("%v %v", err, m.sess)
				}
			}},
	}
	for _, tc := range testCases {
		t.Run(title(tc.given, tc.when, tc.then), func(t *testing.T) { tc.run(t, t.TempDir()) })
	}
}

func TestSessionsFor(t *testing.T) {
	m := NewMemory(nil)
	tok, _ := m.Issue("alice", false, strings.Repeat("u", 200))
	m.Issue("bob", true, "curl")
	c := plainReq()
	c.Request.AddCookie(&http.Cookie{Name: cookieName, Value: tok})
	testCases := []struct {
		given, when, then string
		check             func(t *testing.T, ss []SessionInfo)
	}{
		{"two sessions", "listed from alice's request", "two rows, alice's marked current",
			func(t *testing.T, ss []SessionInfo) {
				cur := 0
				for _, s := range ss {
					if s.Current {
						cur++
						if s.User != "alice" {
							t.Fatalf("current = %s", s.User)
						}
					}
				}
				if len(ss) != 2 || cur != 1 {
					t.Fatalf("%+v", ss)
				}
			}},
		{"a 200-char user agent", "listed", "it is clipped to 120 and ids are 12 hex",
			func(t *testing.T, ss []SessionInfo) {
				for _, s := range ss {
					if len(s.UA) > uaMax || len(s.ID) != 12 {
						t.Fatalf("%+v", s)
					}
				}
			}},
		{"any table", "an id of the wrong length is revoked", "nothing is revoked",
			func(t *testing.T, _ []SessionInfo) {
				if m.Revoke("abc") {
					t.Fatal("short id revoked something")
				}
			}},
	}
	for _, tc := range testCases {
		t.Run(title(tc.given, tc.when, tc.then), func(t *testing.T) { tc.check(t, m.SessionsFor(c)) })
	}
}

func TestRevokeUser(t *testing.T) {
	testCases := []struct {
		given, when, then string
		spare             bool
		want              [3]int // alice here, alice elsewhere, bob
	}{
		{"alice in two browsers and bob", "alice is revoked", "both of hers end, bob stays", false, [3]int{401, 401, 200}},
		{"alice in two browsers and bob", "alice changes her own password", "only the other one ends", true, [3]int{200, 401, 200}},
	}
	for _, tc := range testCases {
		t.Run(title(tc.given, tc.when, tc.then), func(t *testing.T) {
			m, err := Open(t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			here, _ := m.Issue("alice", true, "")
			there, _ := m.Issue("alice", true, "")
			bob, _ := m.Issue("bob", true, "")
			var c *gin.Context
			if tc.spare {
				c = plainReq()
				c.Request.AddCookie(&http.Cookie{Name: cookieName, Value: here})
			}
			m.RevokeUser("alice", c)
			for i, tok := range []string{here, there, bob} {
				if w := call(m, http.MethodGet, "/api/x", tok); w.Code != tc.want[i] {
					t.Fatalf("session %d: %d, want %d", i, w.Code, tc.want[i])
				}
			}
		})
	}
}
