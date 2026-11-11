// Package webserver serves a core's dashboard: one http.Server with timeouts
// on one port that answers TLS and plain HTTP alike (sniff.go). The browser
// gets https by default, from a self-made certificate (selfcert.go) or an
// uploaded one; plain HTTP is redirected there. Behind a reverse proxy that
// terminates TLS, proxy mode serves plain HTTP and trusts the forwarded
// headers, but only from the listed proxy addresses.
package webserver

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Mode is how the dashboard port speaks to browsers.
type Mode string

const (
	// ModeAuto serves https from a self-made certificate.
	ModeAuto Mode = "auto"
	// ModeCustom serves https from an uploaded certificate.
	ModeCustom Mode = "custom"
	// ModeProxy serves plain HTTP behind a TLS-terminating reverse proxy.
	ModeProxy Mode = "proxy"
	// modeOff is the CORTEX_TLS=off override: plain HTTP, no redirect.
	modeOff Mode = "off"
)

// Settings is the persisted choice, <storage>/security.json.
type Settings struct {
	Mode           Mode     `json:"mode"`
	TrustedProxies []string `json:"trustedProxies"` // IPs or CIDRs, proxy mode only
}

// CertInfo describes the certificate the port serves.
type CertInfo struct {
	Subject  string    `json:"subject"`
	DNSNames []string  `json:"dnsNames"`
	IPs      []string  `json:"ips"`
	NotAfter time.Time `json:"notAfter"`
	SHA256   string    `json:"sha256"`
	SelfMade bool      `json:"selfMade"`
}

// Server timeouts. There is no WriteTimeout: the event stream (SSE) stays
// open for as long as the page does.
const (
	readHeaderTimeout = 10 * time.Second
	readTimeout       = 60 * time.Second
	idleTimeout       = 120 * time.Second
	maxHeaderBytes    = 64 << 10
	// sniffTimeout bounds the wait for a new connection's first byte.
	sniffTimeout = 10 * time.Second
	// autoCheckEvery bounds how often the self-made certificate is checked
	// against the host's current names and addresses.
	autoCheckEvery = time.Hour
)

const (
	settingsFile = "security.json"
	tlsDir       = "tls"
	customCert   = "custom.crt"
	customKey    = "custom.key"
)

// Server is the dashboard's web server.
type Server struct {
	dir string // <storage>
	h   http.Handler
	env Mode // CORTEX_TLS override; "" = none
	srv *http.Server
	now func() time.Time

	mu        sync.RWMutex
	set       Settings
	trusted   []*net.IPNet
	auto      *tls.Certificate
	custom    *tls.Certificate
	autoCheck time.Time
}

// New builds the server for handler h. dir is the storage dir: settings in
// <dir>/security.json, certificates in <dir>/tls.
func New(dir string, h http.Handler) (*Server, error) {
	s := &Server{dir: dir, h: h, now: time.Now, set: Settings{Mode: ModeAuto}}
	switch v := strings.ToLower(strings.TrimSpace(os.Getenv("CORTEX_TLS"))); v {
	case "":
	case "off":
		s.env = modeOff
	case "auto":
		s.env = ModeAuto
	default:
		log.Printf("webserver: CORTEX_TLS=%q ignored (off or auto)", v)
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	if s.env != modeOff {
		if err := s.ensureAuto(); err != nil {
			return nil, err
		}
	}
	s.srv = &http.Server{
		Handler:           s,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
	}
	return s, nil
}

// load reads the persisted settings and the custom certificate, if any. A
// custom mode whose certificate no longer loads falls back to auto.
func (s *Server) load() error {
	b, err := os.ReadFile(filepath.Join(s.dir, settingsFile))
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return fmt.Errorf("webserver: read settings: %w", err)
	default:
		var set Settings
		if err := json.Unmarshal(b, &set); err != nil {
			return fmt.Errorf("webserver: parse settings: %w", err)
		}
		nets, err := normalize(&set)
		if err != nil {
			return fmt.Errorf("webserver: settings: %w", err)
		}
		s.set, s.trusted = set, nets
	}
	certPEM, err1 := os.ReadFile(filepath.Join(s.dir, tlsDir, customCert))
	keyPEM, err2 := os.ReadFile(filepath.Join(s.dir, tlsDir, customKey))
	if err1 == nil && err2 == nil {
		if c, err := checkPair(certPEM, keyPEM, s.now()); err == nil {
			s.custom = c
		} else {
			log.Printf("webserver: custom certificate: %v", err)
		}
	}
	if s.set.Mode == ModeCustom && s.custom == nil {
		log.Printf("webserver: custom mode without a usable certificate: serving the self-made one")
	}
	return nil
}

// normalize validates set in place and returns its trusted networks.
func normalize(set *Settings) ([]*net.IPNet, error) {
	switch set.Mode {
	case "":
		set.Mode = ModeAuto
	case ModeAuto, ModeCustom, ModeProxy:
	default:
		return nil, fmt.Errorf("unknown mode %q", set.Mode)
	}
	var nets []*net.IPNet
	out := []string{}
	for _, p := range set.TrustedProxies {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, err := parseNet(p)
		if err != nil {
			return nil, err
		}
		nets = append(nets, n)
		out = append(out, n.String())
	}
	set.TrustedProxies = out
	if set.Mode == ModeProxy && len(nets) == 0 {
		return nil, errors.New("proxy mode needs at least one trusted proxy")
	}
	return nets, nil
}

func parseNet(p string) (*net.IPNet, error) {
	if strings.Contains(p, "/") {
		_, n, err := net.ParseCIDR(p)
		if err != nil {
			return nil, fmt.Errorf("trusted proxy %q: not an IP or CIDR", p)
		}
		return n, nil
	}
	ip := net.ParseIP(p)
	if ip == nil {
		return nil, fmt.Errorf("trusted proxy %q: not an IP or CIDR", p)
	}
	if v4 := ip.To4(); v4 != nil {
		return &net.IPNet{IP: v4, Mask: net.CIDRMask(32, 32)}, nil
	}
	return &net.IPNet{IP: ip, Mask: net.CIDRMask(128, 128)}, nil
}

// Serve listens on addr and serves until the listener fails.
func (s *Server) Serve(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	log.Printf("webserver: %s on %s", s.describe(), ln.Addr())
	return s.serve(ln)
}

func (s *Server) serve(ln net.Listener) error {
	return s.srv.Serve(newSniffListener(ln, s.plainOnly, s.tlsConfig()))
}

func (s *Server) describe() string {
	switch m := s.mode(); m {
	case modeOff:
		return "plain HTTP (CORTEX_TLS=off)"
	case ModeProxy:
		return "plain HTTP behind a trusted proxy"
	default:
		return "https (" + string(m) + "), plain HTTP redirected"
	}
}

// Settings returns the persisted settings.
func (s *Server) Settings() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	set := s.set
	set.TrustedProxies = append([]string{}, s.set.TrustedProxies...)
	return set
}

// Apply validates set, persists it (0600) and applies it to the next
// connection and request.
func (s *Server) Apply(set Settings) error {
	set.TrustedProxies = append([]string{}, set.TrustedProxies...)
	nets, err := normalize(&set)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if set.Mode == ModeCustom && s.custom == nil {
		return errors.New("custom mode needs an uploaded certificate")
	}
	if err := s.saveLocked(set); err != nil {
		return err
	}
	s.set, s.trusted = set, nets
	return nil
}

func (s *Server) saveLocked(set Settings) error {
	b, err := json.MarshalIndent(set, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	return writeFile(filepath.Join(s.dir, settingsFile), b)
}

// SetCustom validates a certificate and key (a matching pair, valid now),
// stores them as custom.crt/custom.key (0600) and switches to custom mode.
func (s *Server) SetCustom(certPEM, keyPEM []byte) error {
	c, err := checkPair(certPEM, keyPEM, s.now())
	if err != nil {
		return err
	}
	dir := filepath.Join(s.dir, tlsDir)
	if err := ensureDir(dir); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := writeFile(filepath.Join(dir, customCert), certPEM); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(dir, customKey), keyPEM); err != nil {
		return err
	}
	set := s.set
	set.Mode = ModeCustom
	if err := s.saveLocked(set); err != nil {
		return err
	}
	s.custom, s.set = c, set
	return nil
}

// checkPair parses a certificate chain and its key and checks the leaf is
// valid at now.
func checkPair(certPEM, keyPEM []byte, now time.Time) (*tls.Certificate, error) {
	c, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("certificate and key: %w", err)
	}
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		return nil, fmt.Errorf("certificate: %w", err)
	}
	if now.Before(leaf.NotBefore) {
		return nil, fmt.Errorf("certificate not valid before %s", leaf.NotBefore.UTC().Format(time.RFC3339))
	}
	if now.After(leaf.NotAfter) {
		return nil, fmt.Errorf("certificate expired %s", leaf.NotAfter.UTC().Format(time.RFC3339))
	}
	c.Leaf = leaf
	return &c, nil
}

// CertInfo describes the certificate served now.
func (s *Server) CertInfo() (CertInfo, error) {
	c := s.current()
	if c == nil || c.Leaf == nil {
		return CertInfo{}, errors.New("no certificate is served")
	}
	l := c.Leaf
	sum := sha256.Sum256(l.Raw)
	info := CertInfo{
		Subject:  l.Subject.String(),
		DNSNames: append([]string{}, l.DNSNames...),
		IPs:      []string{},
		NotAfter: l.NotAfter,
		SHA256:   hex.EncodeToString(sum[:]),
		SelfMade: c != s.customCert(),
	}
	for _, ip := range l.IPAddresses {
		info.IPs = append(info.IPs, ip.String())
	}
	return info, nil
}

// CertPin is the base64 SHA-256 of the served certificate's
// SubjectPublicKeyInfo; "" when the port serves no TLS (proxy mode, or
// CORTEX_TLS=off).
func (s *Server) CertPin() string {
	if m := s.mode(); m == ModeProxy || m == modeOff {
		return ""
	}
	c := s.current()
	if c == nil || c.Leaf == nil {
		return ""
	}
	sum := sha256.Sum256(c.Leaf.RawSubjectPublicKeyInfo)
	return base64.StdEncoding.EncodeToString(sum[:])
}

// Secure reports whether the browser-facing scheme of r is https.
func (s *Server) Secure(r *http.Request) bool { return Scheme(r) == "https" }

// mode is the effective mode: the env override, else the settings (custom
// without a certificate serves as auto).
func (s *Server) mode() Mode {
	if s.env != "" {
		return s.env
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.set.Mode == ModeCustom && s.custom == nil {
		return ModeAuto
	}
	return s.set.Mode
}

// plainOnly reports whether every connection is plain HTTP (no TLS sniffing).
func (s *Server) plainOnly() bool { return s.env == modeOff }

func (s *Server) customCert() *tls.Certificate {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.custom
}

// current is the certificate a TLS handshake gets now.
func (s *Server) current() *tls.Certificate {
	if s.mode() == ModeCustom {
		if c := s.customCert(); c != nil {
			return c
		}
	}
	s.mu.RLock()
	stale := s.now().Sub(s.autoCheck) > autoCheckEvery
	s.mu.RUnlock()
	if stale {
		if err := s.ensureAuto(); err != nil {
			log.Printf("webserver: self-made certificate: %v", err)
		}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.auto
}

func (s *Server) tlsConfig() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		NextProtos: []string{"http/1.1"},
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			if c := s.current(); c != nil {
				return c, nil
			}
			return nil, errors.New("no certificate")
		},
	}
}

// reqInfo is the browser-facing view of a request, set by ServeHTTP.
type reqInfo struct{ scheme, host string }

type ctxKey struct{}

// ServeHTTP resolves the browser-facing scheme, host and client address,
// redirects plain HTTP to https unless the mode serves it, and hands the
// request on.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	mode := s.mode()
	info := reqInfo{scheme: "http", host: r.Host}
	if r.TLS != nil {
		info.scheme = "https"
	}
	remote := r.RemoteAddr
	if mode == ModeProxy {
		if s.trustedAddr(r.RemoteAddr) {
			if p := strings.ToLower(firstValue(r.Header.Get("X-Forwarded-Proto"))); p == "http" || p == "https" {
				info.scheme = p
			}
			if h := firstValue(r.Header.Get("X-Forwarded-Host")); validHost(h) {
				info.host = h
			}
			if ip := s.forwardedClient(r.Header.Values("X-Forwarded-For")); ip != "" {
				remote = net.JoinHostPort(ip, "0")
			}
		}
	}
	if r.TLS == nil && (mode == ModeAuto || mode == ModeCustom) {
		if r.Host == "" {
			http.Error(w, "missing Host", http.StatusBadRequest)
			return
		}
		http.Redirect(w, r, "https://"+r.Host+r.URL.RequestURI(), http.StatusPermanentRedirect)
		return
	}
	r2 := r.WithContext(context.WithValue(r.Context(), ctxKey{}, info))
	r2.RemoteAddr = remote
	s.h.ServeHTTP(w, r2)
}

func (s *Server) trustedAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	return s.trustedIP(net.ParseIP(host))
}

func (s *Server) trustedIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, n := range s.trusted {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// forwardedClient walks X-Forwarded-For from the right, past the trusted
// proxies; the first other address is the client. A chain of trusted
// proxies only yields its leftmost entry.
func (s *Server) forwardedClient(values []string) string {
	var hops []string
	for _, v := range values {
		for _, p := range strings.Split(v, ",") {
			if p = strings.TrimSpace(p); p != "" {
				hops = append(hops, p)
			}
		}
	}
	last := ""
	for i := len(hops) - 1; i >= 0; i-- {
		ip := net.ParseIP(hops[i])
		if ip == nil {
			return last
		}
		last = ip.String()
		if !s.trustedIP(ip) {
			return last
		}
	}
	return last
}

func firstValue(v string) string {
	if i := strings.IndexByte(v, ','); i >= 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}

// validHost accepts a host[:port] with no path, credential or space in it.
func validHost(h string) bool {
	return h != "" && len(h) <= 255 && !strings.ContainsAny(h, " \t/\\@?#")
}

// Scheme is the browser-facing scheme of r ("http" or "https"), forwarded
// headers included when a trusted proxy sent them.
func Scheme(r *http.Request) string {
	if info, ok := r.Context().Value(ctxKey{}).(reqInfo); ok {
		return info.scheme
	}
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

// Host is the browser-facing host[:port] of r.
func Host(r *http.Request) string {
	if info, ok := r.Context().Value(ctxKey{}).(reqInfo); ok {
		return info.host
	}
	return r.Host
}

// writeFile replaces path with b, mode 0600, through a temp file and rename.
func writeFile(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func ensureDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}
