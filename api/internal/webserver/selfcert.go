package webserver

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Self-made certificate: within the 398-day ceiling browsers accept, and
// renewed a month before it runs out.
const (
	autoValidity = 397 * 24 * time.Hour
	autoRenew    = 30 * 24 * time.Hour
	autoCert     = "auto.crt"
	autoKey      = "auto.key"
)

// Host lookups, replaced in tests.
var (
	hostnameFn   = os.Hostname
	interfaceIPs = func() ([]net.IP, error) {
		list, err := net.Interfaces()
		if err != nil {
			return nil, err
		}
		var ips []net.IP
		for _, i := range list {
			if dockerLink.MatchString(i.Name) {
				continue
			}
			addrs, err := i.Addrs()
			if err != nil {
				continue // it went away meanwhile
			}
			for _, a := range addrs {
				if n, ok := a.(*net.IPNet); ok {
					ips = append(ips, n.IP)
				}
			}
		}
		return ips, nil
	}
)

// dockerLink matches the bridges Docker makes and the containers' ends on
// them. Only containers reach this server there, and every new Docker network
// adds one: named in the certificate, each would replace it, and browsers
// would warn again.
var dockerLink = regexp.MustCompile(`^(docker0|br-[0-9a-f]{12}|veth.*)$`)

// wantSANs are the names and addresses the self-made certificate covers:
// localhost, the hostname and its .local name, both loopbacks and every
// other interface address (Docker's own excluded, see dockerLink, and
// link-local ones: a browser cannot use them without a zone).
func wantSANs() (dns []string, ips []net.IP) {
	dns = []string{"localhost"}
	if h, err := hostnameFn(); err == nil && h != "" {
		h = strings.ToLower(strings.TrimSuffix(h, "."))
		short := strings.TrimSuffix(h, ".local")
		dns = appendUnique(dns, short, short+".local")
		dns = appendUnique(dns, h)
	}
	ips = []net.IP{net.IPv4(127, 0, 0, 1).To4(), net.IPv6loopback}
	if list, err := interfaceIPs(); err == nil {
		for _, ip := range list {
			if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
				continue
			}
			if v4 := ip.To4(); v4 != nil {
				ip = v4
			}
			if !containsIP(ips, ip) {
				ips = append(ips, ip)
			}
		}
	}
	return dns, ips
}

// ensureAuto loads the self-made certificate from <dir>/tls and makes a new
// one when there is none, it does not cover a wanted name or address, or it
// runs out within autoRenew.
func (s *Server) ensureAuto() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.autoCheck = now
	dir := filepath.Join(s.dir, tlsDir)
	dns, ips := wantSANs()
	c := s.auto
	if c == nil {
		certPEM, err1 := os.ReadFile(filepath.Join(dir, autoCert))
		keyPEM, err2 := os.ReadFile(filepath.Join(dir, autoKey))
		if err1 == nil && err2 == nil {
			if got, err := checkPair(certPEM, keyPEM, now); err == nil {
				c = got
			}
		}
	}
	if c != nil && covers(c.Leaf, dns, ips) && c.Leaf.NotAfter.Sub(now) >= autoRenew {
		s.auto = c
		return nil
	}
	certPEM, keyPEM, err := makeSelfCert(dns, ips, now)
	if err != nil {
		return err
	}
	fresh, err := checkPair(certPEM, keyPEM, now)
	if err != nil {
		return err
	}
	if err := ensureDir(dir); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(dir, autoKey), keyPEM); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(dir, autoCert), certPEM); err != nil {
		return err
	}
	s.auto = fresh
	return nil
}

// covers reports whether leaf names every wanted SAN. A SAN that went away
// (an interface removed) does not force a new certificate, so the pin
// browsers and nodes hold changes only when it has to.
func covers(leaf *x509.Certificate, dns []string, ips []net.IP) bool {
	if leaf == nil {
		return false
	}
	for _, d := range dns {
		found := false
		for _, have := range leaf.DNSNames {
			if strings.EqualFold(have, d) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	for _, ip := range ips {
		if !containsIP(leaf.IPAddresses, ip) {
			return false
		}
	}
	return true
}

func makeSelfCert(dns []string, ips []net.IP, now time.Time) (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, nil, err
	}
	cn := "cortex"
	if len(dns) > 1 {
		cn = "cortex " + dns[1]
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn, Organization: []string{"Cortex self-made"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(autoValidity),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              dns,
		IPAddresses:           ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, fmt.Errorf("self-made certificate: %w", err)
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})
	if certPEM == nil || keyPEM == nil {
		return nil, nil, errors.New("self-made certificate: encode")
	}
	return certPEM, keyPEM, nil
}

func appendUnique(list []string, vs ...string) []string {
	for _, v := range vs {
		if v == "" {
			continue
		}
		dup := false
		for _, have := range list {
			if have == v {
				dup = true
				break
			}
		}
		if !dup {
			list = append(list, v)
		}
	}
	return list
}

func containsIP(list []net.IP, ip net.IP) bool {
	for _, have := range list {
		if have.Equal(ip) {
			return true
		}
	}
	return false
}
