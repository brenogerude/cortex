package pki

import (
	"crypto/tls"
	"path/filepath"
	"testing"
)

// Two nodes from one CA complete a mutual TLS handshake; a node from another
// CA is refused, and a reload keeps the same CA.
func TestMutualTLS(t *testing.T) {
	dir := t.TempDir()
	ca, err := EnsureCA(filepath.Join(dir, "ca"))
	if err != nil {
		t.Fatal(err)
	}
	again, err := EnsureCA(filepath.Join(dir, "ca"))
	if err != nil || !again.Cert.Equal(ca.Cert) {
		t.Fatalf("reload changed the CA: %v", err)
	}
	other, _ := EnsureCA(filepath.Join(dir, "other-ca"))
	for _, n := range []struct {
		ca   *CA
		name string
	}{{ca, "master"}, {ca, "agent"}, {other, "intruder"}} {
		if err := n.ca.WriteBundle(filepath.Join(dir, n.name), n.name, []string{"127.0.0.1"}); err != nil {
			t.Fatal(err)
		}
	}
	load := func(name string) (tls.Certificate, *tls.Config) {
		pair, pool, err := Load(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return pair, ServerConfig(pair, pool)
	}
	agentPair, agentSrv := load("agent")
	_ = agentPair
	cases := []struct {
		given, when, then string
		client            string
		serverName        string
		ok                bool
	}{
		{"the master", "it dials the agent", "the handshake succeeds", "master", "agent", true},
		{"the master", "it expects another server name", "it refuses the agent", "master", "gateway", false},
		{"a node from another CA", "it dials the agent", "the agent refuses it", "intruder", "agent", false},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			ln, err := tls.Listen("tcp", "127.0.0.1:0", agentSrv)
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			srvErr := make(chan error, 1)
			go func() {
				conn, err := ln.Accept()
				if err != nil {
					srvErr <- err
					return
				}
				defer conn.Close()
				srvErr <- conn.(*tls.Conn).Handshake()
			}()
			pair, pool, err := Load(filepath.Join(dir, c.client))
			if err != nil {
				t.Fatal(err)
			}
			conn, err := tls.Dial("tcp", ln.Addr().String(), ClientConfig(pair, pool, c.serverName))
			if err == nil {
				err = conn.Handshake()
				if err == nil {
					// TLS 1.3 reports a refused client certificate on first read.
					_, err = conn.Read(make([]byte, 1))
					if err != nil && err.Error() == "EOF" {
						err = nil
					}
				}
				conn.Close()
			}
			sErr := <-srvErr
			if c.ok && (err != nil || sErr != nil) {
				t.Fatalf("client %v, server %v", err, sErr)
			}
			if !c.ok && err == nil && sErr == nil {
				t.Fatal("handshake succeeded, want refusal")
			}
		})
	}
}
