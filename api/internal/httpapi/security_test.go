// internal/httpapi/security_test.go
package httpapi

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/auth"
	"cortex/api/internal/store"
	"cortex/api/internal/webserver"
)

// testPair is a self-signed certificate and its key, valid now.
func testPair(t *testing.T, cn string) (certPEM, keyPEM string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: cn},
		DNSNames:     []string{cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}))
}

func jsonString(v string) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// securityFixture is an engine with a real web server in a temp dir, a
// cluster that forwards node "gw", and alice signed in twice.
type securityFixture struct {
	r      *gin.Engine
	am     *auth.Manager
	ws     *webserver.Server
	fc     *fakeCluster
	cookie *http.Cookie
}

func newSecurityFixture(t *testing.T) *securityFixture {
	t.Helper()
	t.Setenv("CORTEX_TLS", "")
	gin.SetMode(gin.TestMode)
	ws, err := webserver.New(t.TempDir(), http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	am := auth.NewMemory(fakeVerifier{})
	fc := &fakeCluster{}
	r := New(store.New(), am, nil, fstest.MapFS{"index.html": {Data: []byte("spa")}},
		WithCluster(fc), WithWebServer(func() *webserver.Server { return ws }))
	lw := post(r, "/api/login", `{"user":"alice","pass":"pw"}`)
	if lw.Code != http.StatusOK {
		t.Fatalf("login %d", lw.Code)
	}
	am.Issue("alice", false, "other browser")
	return &securityFixture{r: r, am: am, ws: ws, fc: fc, cookie: lw.Result().Cookies()[0]}
}

func (f *securityFixture) do(method, path, body, node string) *httptest.ResponseRecorder {
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	if node != "" {
		req.Header.Set(NodeHeader, node)
	}
	req.AddCookie(f.cookie)
	w := httptest.NewRecorder()
	f.r.ServeHTTP(w, req)
	return w
}

func decodeView(t *testing.T, w *httptest.ResponseRecorder) securityView {
	t.Helper()
	var v securityView
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %s: %v", w.Body, err)
	}
	return v
}

func TestSecurityRoutes(t *testing.T) {
	certA, keyA := testPair(t, "a.example")
	_, keyB := testPair(t, "b.example")
	cases := []struct {
		given, when, then string
		method, path      string
		body              func(f *securityFixture) string
		node              string
		code              int
		check             func(t *testing.T, f *securityFixture, w *httptest.ResponseRecorder)
	}{
		{
			given: "a signed-in admin", when: "the page is read", then: "settings, cert and sessions with the own one flagged",
			method: http.MethodGet, path: "/api/security", code: http.StatusOK,
			check: func(t *testing.T, f *securityFixture, w *httptest.ResponseRecorder) {
				v := decodeView(t, w)
				if v.Settings.Mode != webserver.ModeAuto || v.Cert == nil || !v.Cert.SelfMade || v.Cert.SHA256 == "" {
					t.Fatalf("view %+v", v)
				}
				current := 0
				for _, s := range v.Sessions {
					if len(s.ID) != 12 {
						t.Fatalf("session id %q is not an opaque prefix", s.ID)
					}
					if s.Current {
						current++
					}
				}
				if len(v.Sessions) != 2 || current != 1 {
					t.Fatalf("sessions %+v", v.Sessions)
				}
			},
		},
		{
			given: "a request naming another node", when: "the page is read", then: "this core answers and nothing is forwarded",
			method: http.MethodGet, path: "/api/security", node: "gw", code: http.StatusOK,
			check: func(t *testing.T, f *securityFixture, w *httptest.ResponseRecorder) {
				if f.fc.went != "" {
					t.Fatalf("forwarded to %q", f.fc.went)
				}
				decodeView(t, w)
			},
		},
		{
			given: "no trusted proxy", when: "proxy mode is applied", then: "400 and the mode stays",
			method: http.MethodPut, path: "/api/security", code: http.StatusBadRequest,
			body: func(*securityFixture) string { return `{"mode":"proxy","trustedProxies":[]}` },
			check: func(t *testing.T, f *securityFixture, w *httptest.ResponseRecorder) {
				if f.ws.Settings().Mode != webserver.ModeAuto || !strings.Contains(w.Body.String(), "trusted proxy") {
					t.Fatalf("mode %s body %s", f.ws.Settings().Mode, w.Body)
				}
			},
		},
		{
			given: "a malformed trusted proxy", when: "proxy mode is applied", then: "400",
			method: http.MethodPut, path: "/api/security", code: http.StatusBadRequest,
			body: func(*securityFixture) string { return `{"mode":"proxy","trustedProxies":["nope"]}` },
		},
		{
			given: "no uploaded certificate", when: "custom mode is applied", then: "400",
			method: http.MethodPut, path: "/api/security", code: http.StatusBadRequest,
			body: func(*securityFixture) string { return `{"mode":"custom"}` },
		},
		{
			given: "an unknown mode", when: "it is applied", then: "400",
			method: http.MethodPut, path: "/api/security", code: http.StatusBadRequest,
			body: func(*securityFixture) string { return `{"mode":"ftp"}` },
		},
		{
			given: "a trusted proxy", when: "proxy mode is applied", then: "200 with the recovery notice",
			method: http.MethodPut, path: "/api/security", code: http.StatusOK,
			body: func(*securityFixture) string { return `{"mode":"proxy","trustedProxies":["10.0.0.1"]}` },
			check: func(t *testing.T, f *securityFixture, w *httptest.ResponseRecorder) {
				v := decodeView(t, w)
				if v.Settings.Mode != webserver.ModeProxy || v.Notice != proxyNotice || v.Settings.TrustedProxies[0] != "10.0.0.1/32" {
					t.Fatalf("view %+v", v)
				}
			},
		},
		{
			given: "a certificate with another key", when: "it is uploaded", then: "400 and auto stays",
			method: http.MethodPut, path: "/api/security/certificate", code: http.StatusBadRequest,
			body: func(*securityFixture) string {
				return `{"certPem":` + jsonString(certA) + `,"keyPem":` + jsonString(keyB) + `}`
			},
			check: func(t *testing.T, f *securityFixture, w *httptest.ResponseRecorder) {
				if f.ws.Settings().Mode != webserver.ModeAuto {
					t.Fatalf("mode %s", f.ws.Settings().Mode)
				}
			},
		},
		{
			given: "a body over 64 KiB", when: "it is uploaded", then: "413",
			method: http.MethodPut, path: "/api/security/certificate", code: http.StatusRequestEntityTooLarge,
			body: func(*securityFixture) string {
				return `{"certPem":"` + strings.Repeat("a", certBodyMax) + `","keyPem":""}`
			},
		},
		{
			given: "a matching certificate and key", when: "they are uploaded", then: "custom mode serves it",
			method: http.MethodPut, path: "/api/security/certificate", code: http.StatusOK,
			body: func(*securityFixture) string {
				return `{"certPem":` + jsonString(certA) + `,"keyPem":` + jsonString(keyA) + `}`
			},
			check: func(t *testing.T, f *securityFixture, w *httptest.ResponseRecorder) {
				v := decodeView(t, w)
				if v.Settings.Mode != webserver.ModeCustom || v.Cert == nil || v.Cert.SelfMade || v.Cert.Subject != "CN=a.example" {
					t.Fatalf("view %+v", v)
				}
			},
		},
		{
			given: "custom mode", when: "the certificate is removed", then: "auto mode with the self-made one",
			method: http.MethodDelete, path: "/api/security/certificate", code: http.StatusOK,
			body: nil,
			check: func(t *testing.T, f *securityFixture, w *httptest.ResponseRecorder) {
				v := decodeView(t, w)
				if v.Settings.Mode != webserver.ModeAuto || v.Cert == nil || !v.Cert.SelfMade {
					t.Fatalf("view %+v", v)
				}
			},
		},
		{
			given: "an unknown session id", when: "it is revoked", then: "404",
			method: http.MethodDelete, path: "/api/security/sessions/abcdefabcdef", code: http.StatusNotFound,
		},
		{
			given: "the other session", when: "it is revoked", then: "204 and one session is left",
			method: http.MethodDelete, code: http.StatusNoContent,
			check: func(t *testing.T, f *securityFixture, w *httptest.ResponseRecorder) {
				if n := len(decodeView(t, f.do(http.MethodGet, "/api/security", "", "")).Sessions); n != 1 {
					t.Fatalf("%d sessions left", n)
				}
			},
		},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			f := newSecurityFixture(t)
			if c.path == "/api/security/certificate" && c.method == http.MethodDelete {
				if w := f.do(http.MethodPut, c.path, `{"certPem":`+jsonString(certA)+`,"keyPem":`+jsonString(keyA)+`}`, ""); w.Code != http.StatusOK {
					t.Fatalf("seed upload %d %s", w.Code, w.Body)
				}
			}
			path := c.path
			if path == "" { // revoke the session that is not the caller's
				for _, s := range decodeView(t, f.do(http.MethodGet, "/api/security", "", "")).Sessions {
					if !s.Current {
						path = "/api/security/sessions/" + s.ID
					}
				}
			}
			body := ""
			if c.body != nil {
				body = c.body(f)
			}
			w := f.do(c.method, path, body, c.node)
			if w.Code != c.code {
				t.Fatalf("code %d want %d body %s", w.Code, c.code, w.Body)
			}
			if c.check != nil {
				c.check(t, f, w)
			}
		})
	}
}

// Without WithWebServer the routes do not exist.
func TestSecurityAbsentWithoutWebServer(t *testing.T) {
	r, _ := newTestServer()
	lw := post(r, "/api/login", `{"user":"alice","pass":"pw"}`)
	if w := get(r, "/api/security", lw.Result().Cookies()[0]); w.Code != http.StatusNotFound {
		t.Fatalf("want 404, got %d", w.Code)
	}
}
