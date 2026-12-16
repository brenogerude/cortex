package webserver

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// echo answers with the browser-facing view of the request.
var echo = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	_, _ = io.WriteString(w, Scheme(r)+" "+Host(r)+" "+r.RemoteAddr)
})

func fakeHost(t *testing.T) {
	t.Helper()
	oldH, oldI := hostnameFn, interfaceIPs
	hostnameFn = func() (string, error) { return "nas", nil }
	interfaceIPs = func() ([]net.IP, error) { return []net.IP{net.ParseIP("192.168.1.10")}, nil }
	t.Cleanup(func() { hostnameFn, interfaceIPs = oldH, oldI })
}

func newServer(t *testing.T, dir string) *Server {
	t.Helper()
	fakeHost(t)
	s, err := New(dir, echo)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

// serve runs s on a loopback port and returns its address.
func serve(t *testing.T, s *Server) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.serve(ln) }()
	t.Cleanup(func() { _ = s.srv.Close() })
	return ln.Addr().String()
}

func client() *http.Client {
	return &http.Client{
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Timeout: 5 * time.Second,
	}
}

func get(t *testing.T, url string) (*http.Response, string) {
	t.Helper()
	res, err := client().Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func TestPortSplitsTLSAndPlain(t *testing.T) {
	cases := []struct {
		name     string
		env      string
		scheme   string
		status   int
		location string
		body     string
	}{
		{name: "plain is redirected to https", scheme: "http", status: http.StatusPermanentRedirect, location: "https://%s/a/b?c=1"},
		{name: "tls is served", scheme: "https", status: http.StatusOK, body: "https %s"},
		{name: "CORTEX_TLS=off serves plain", env: "off", scheme: "http", status: http.StatusOK, body: "http %s"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CORTEX_TLS", tc.env)
			s := newServer(t, t.TempDir())
			addr := serve(t, s)
			res, body := get(t, tc.scheme+"://"+addr+"/a/b?c=1")
			if res.StatusCode != tc.status {
				t.Fatalf("status = %d, want %d", res.StatusCode, tc.status)
			}
			if tc.location != "" {
				if got, want := res.Header.Get("Location"), strings.Replace(tc.location, "%s", addr, 1); got != want {
					t.Fatalf("Location = %q, want %q", got, want)
				}
			}
			if tc.body != "" {
				if want := strings.Replace(tc.body, "%s", addr, 1); !strings.HasPrefix(body, want) {
					t.Fatalf("body = %q, want prefix %q", body, want)
				}
			}
		})
	}
}

func TestProxyHeaders(t *testing.T) {
	cases := []struct {
		name       string
		remote     string
		secure     bool
		host       string
		remoteSeen string
	}{
		{name: "trusted proxy", remote: "10.0.0.5:4000", secure: true, host: "nas.example.com", remoteSeen: "203.0.113.7:0"},
		{name: "untrusted address", remote: "198.51.100.9:4000", secure: false, host: "core:8080", remoteSeen: "198.51.100.9:4000"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CORTEX_TLS", "")
			s := newServer(t, t.TempDir())
			if err := s.Apply(Settings{Mode: ModeProxy, TrustedProxies: []string{"10.0.0.0/24"}}); err != nil {
				t.Fatalf("Apply: %v", err)
			}
			var secure bool
			var host, remote string
			s.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				secure, host, remote = s.Secure(r), Host(r), r.RemoteAddr
			})
			r := httptest.NewRequest(http.MethodGet, "http://core:8080/x", nil)
			r.RemoteAddr = tc.remote
			r.Header.Set("X-Forwarded-Proto", "https")
			r.Header.Set("X-Forwarded-Host", "nas.example.com")
			r.Header.Set("X-Forwarded-For", "203.0.113.7, 10.0.0.6")
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d", w.Code)
			}
			if secure != tc.secure || host != tc.host || remote != tc.remoteSeen {
				t.Fatalf("got secure=%v host=%q remote=%q, want %v %q %q", secure, host, remote, tc.secure, tc.host, tc.remoteSeen)
			}
			if pin := s.CertPin(); pin != "" {
				t.Fatalf("CertPin in proxy mode = %q, want empty", pin)
			}
		})
	}
}

func makePair(t *testing.T, from, to time.Time) (certPEM, keyPEM []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: "custom"},
		NotBefore:    from,
		NotAfter:     to,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"nas.example.com"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})
}

func TestSetCustom(t *testing.T) {
	now := time.Now()
	goodCert, goodKey := makePair(t, now.Add(-time.Hour), now.Add(24*time.Hour))
	_, otherKey := makePair(t, now.Add(-time.Hour), now.Add(24*time.Hour))
	oldCert, oldKey := makePair(t, now.Add(-48*time.Hour), now.Add(-24*time.Hour))
	cases := []struct {
		name    string
		cert    []byte
		key     []byte
		wantErr string
	}{
		{name: "mismatched pair", cert: goodCert, key: otherKey, wantErr: "certificate and key"},
		{name: "expired", cert: oldCert, key: oldKey, wantErr: "expired"},
		{name: "valid pair", cert: goodCert, key: goodKey},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CORTEX_TLS", "")
			dir := t.TempDir()
			s := newServer(t, dir)
			err := s.SetCustom(tc.cert, tc.key)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				if s.Settings().Mode != ModeAuto {
					t.Fatalf("mode = %q after a rejected upload", s.Settings().Mode)
				}
				return
			}
			if err != nil {
				t.Fatalf("SetCustom: %v", err)
			}
			info, err := s.CertInfo()
			if err != nil || info.SelfMade || info.Subject != "CN=custom" {
				t.Fatalf("CertInfo = %+v, %v", info, err)
			}
			for _, f := range []string{customCert, customKey} {
				st, err := os.Stat(filepath.Join(dir, tlsDir, f))
				if err != nil || st.Mode().Perm() != 0o600 {
					t.Fatalf("%s: %v %v", f, st, err)
				}
			}
			again := newServer(t, dir)
			if again.Settings().Mode != ModeCustom || again.mode() != ModeCustom {
				t.Fatalf("custom mode not restored: %+v", again.Settings())
			}
		})
	}
}

func TestSelfCert(t *testing.T) {
	t.Setenv("CORTEX_TLS", "")
	dir := t.TempDir()
	s := newServer(t, dir)
	info, err := s.CertInfo()
	if err != nil {
		t.Fatal(err)
	}
	if !info.SelfMade || !strings.Contains(strings.Join(info.DNSNames, ","), "nas") || !strings.Contains(strings.Join(info.IPs, ","), "127.0.0.1") {
		t.Fatalf("CertInfo = %+v", info)
	}
	for _, want := range []string{"localhost", "nas", "nas.local"} {
		if !strings.Contains(","+strings.Join(info.DNSNames, ",")+",", ","+want+",") {
			t.Fatalf("DNSNames %v lacks %q", info.DNSNames, want)
		}
	}
	if !strings.Contains(strings.Join(info.IPs, ","), "192.168.1.10") {
		t.Fatalf("IPs %v lack the interface address", info.IPs)
	}
	if d := time.Until(info.NotAfter); d < 396*24*time.Hour || d > 398*24*time.Hour {
		t.Fatalf("validity = %v", d)
	}
	st, err := os.Stat(filepath.Join(dir, tlsDir))
	if err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("tls dir: %v %v", st, err)
	}
	pin := s.CertPin()
	if pin == "" {
		t.Fatal("CertPin empty in auto mode")
	}
	again := newServer(t, dir)
	if again.CertPin() != pin {
		t.Fatal("self-made certificate was not reused on second start")
	}
	// A new interface address is not covered: the next start renews.
	interfaceIPs = func() ([]net.IP, error) { return []net.IP{net.ParseIP("192.168.1.10"), net.ParseIP("10.9.9.9")}, nil }
	third, err := New(dir, echo)
	if err != nil {
		t.Fatal(err)
	}
	if third.CertPin() == pin {
		t.Fatal("self-made certificate not renewed for a new address")
	}
	// An address that went away (Docker's, once left out) keeps it.
	if fourth := newServer(t, dir); fourth.CertPin() != third.CertPin() {
		t.Fatal("self-made certificate renewed though it covers every address")
	}
}

func TestDockerLink(t *testing.T) {
	for name, want := range map[string]bool{"docker0": true, "br-0a1b2c3d4e5f": true, "veth12ab34c": true,
		"eno1": false, "enx020000000006": false, "br-lan": false, "br0": false, "tailscale0": false} {
		if dockerLink.MatchString(name) != want {
			t.Errorf("GIVEN the interface %s: WHEN the certificate is made -> THEN left out = %v", name, want)
		}
	}
}

func TestApplyPersists(t *testing.T) {
	cases := []struct {
		name    string
		set     Settings
		wantErr bool
	}{
		{name: "proxy with a CIDR and an IP", set: Settings{Mode: ModeProxy, TrustedProxies: []string{"10.0.0.0/8", "192.0.2.1"}}},
		{name: "auto", set: Settings{Mode: ModeAuto}},
		{name: "unknown mode", set: Settings{Mode: "tls13"}, wantErr: true},
		{name: "proxy without proxies", set: Settings{Mode: ModeProxy}, wantErr: true},
		{name: "bad proxy", set: Settings{Mode: ModeProxy, TrustedProxies: []string{"nope"}}, wantErr: true},
		{name: "custom without a certificate", set: Settings{Mode: ModeCustom}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CORTEX_TLS", "")
			dir := t.TempDir()
			s := newServer(t, dir)
			err := s.Apply(tc.set)
			if tc.wantErr {
				if err == nil {
					t.Fatal("Apply accepted invalid settings")
				}
				if _, err := os.Stat(filepath.Join(dir, settingsFile)); !os.IsNotExist(err) {
					t.Fatalf("settings written after a rejected Apply: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Apply: %v", err)
			}
			st, err := os.Stat(filepath.Join(dir, settingsFile))
			if err != nil || st.Mode().Perm() != 0o600 {
				t.Fatalf("settings file: %v %v", st, err)
			}
			again := newServer(t, dir)
			got := again.Settings()
			if got.Mode != tc.set.Mode || len(got.TrustedProxies) != len(tc.set.TrustedProxies) {
				t.Fatalf("after New: %+v, want %+v", got, tc.set)
			}
		})
	}
}

func TestServerTimeouts(t *testing.T) {
	t.Setenv("CORTEX_TLS", "")
	s := newServer(t, t.TempDir())
	cases := []struct {
		name string
		got  time.Duration
		want time.Duration
	}{
		{"ReadHeaderTimeout", s.srv.ReadHeaderTimeout, 10 * time.Second},
		{"ReadTimeout", s.srv.ReadTimeout, 60 * time.Second},
		{"IdleTimeout", s.srv.IdleTimeout, 120 * time.Second},
		{"WriteTimeout", s.srv.WriteTimeout, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Fatalf("%s = %v, want %v", tc.name, tc.got, tc.want)
			}
		})
	}
	if s.srv.MaxHeaderBytes != 64<<10 {
		t.Fatalf("MaxHeaderBytes = %d", s.srv.MaxHeaderBytes)
	}
}

func TestSchemeWithoutServer(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "https://core/x", nil)
	if Scheme(r) != "https" || Host(r) != "core" {
		t.Fatalf("Scheme/Host = %q %q", Scheme(r), Host(r))
	}
}
