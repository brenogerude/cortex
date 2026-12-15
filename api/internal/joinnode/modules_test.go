package joinnode

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"cortex/api/internal/types"
)

func TestModules(t *testing.T) {
	prog := "networkd build"
	cases := []struct {
		given, when, then string
		name              string // daemon asked for
		skipCSR           bool
		sum               string // "" = the program's real sum
		tls               string // "": plain http; else a self-made certificate and this pin: right, wrong, none
		wantErr           string
		wantRun           []string
	}{
		{given: "a storage node", when: "network is added", then: "key made here, program checked, unit started",
			name: "opi5-network", wantRun: []string{"systemctl daemon-reload", "systemctl enable --now cortex-agent-opi5-network"}},
		{given: "a storage node", when: "a daemon of another node is asked for", then: "refused",
			name: "nas-network", wantErr: "not a module daemon of node opi5"},
		{given: "a storage node", when: "the core is asked for as a module", then: "refused",
			name: "opi5", wantErr: "not a module daemon of node opi5"},
		{given: "a storage node", when: "the install comes without a key made first", then: "refused, nothing started",
			name: "opi5-network", skipCSR: true, wantErr: "no key waits"},
		{given: "a storage node", when: "the program does not match its sha256", then: "refused, nothing started",
			name: "opi5-network", sum: sumOf("other"), wantErr: "the master announced"},
		{given: "a master with a self-made certificate", when: "its key is the pinned one", then: "downloaded and started",
			name: "opi5-network", tls: "right", wantRun: []string{"systemctl daemon-reload", "systemctl enable --now cortex-agent-opi5-network"}},
		{given: "a master with a self-made certificate", when: "its key is not the pinned one", then: "refused, nothing started",
			name: "opi5-network", tls: "wrong", wantErr: "public key"},
		{given: "a master with a self-made certificate", when: "no pin comes", then: "refused, nothing started",
			name: "opi5-network", tls: "none", wantErr: "certificate"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(prog)) })
			start := httptest.NewServer
			if c.tls != "" {
				start = httptest.NewTLSServer
			}
			srv := start(h)
			t.Cleanup(srv.Close)
			pin := ""
			switch c.tls {
			case "right":
				key := sha256.Sum256(srv.Certificate().RawSubjectPublicKeyInfo)
				pin = base64.StdEncoding.EncodeToString(key[:])
			case "wrong":
				pin = base64.StdEncoding.EncodeToString(make([]byte, 32))
			}
			dir, unitDir := t.TempDir(), t.TempDir()
			var ran []string
			m := &Modules{Node: "opi5", Dir: dir, UnitDir: unitDir, Run: func(_ context.Context, argv ...string) error {
				ran = append(ran, strings.Join(argv, " "))
				return nil
			}}
			csr := ""
			if !c.skipCSR {
				var err error
				csr, err = m.CSR(c.name)
				if err != nil {
					if c.wantErr == "" || !strings.Contains(err.Error(), c.wantErr) {
						t.Fatalf("CSR err = %v, want %q", err, c.wantErr)
					}
					return
				}
			}
			_ = csr // the master signs it; installDaemon only writes the certificate
			cert := "cert"
			sum := c.sum
			if sum == "" {
				sum = sumOf(prog)
			}
			err := m.Install(context.Background(), types.NodeModuleRequest{Master: srv.URL, Pin: pin, Token: "tok", Arch: runtime.GOARCH, SHA256: sum, CA: "ca",
				Daemon: types.JoinDaemon{Name: c.name, Capability: "network", Unit: "cortex-networkd", Port: 9451, Cert: cert}})
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("err = %v, want %q", err, c.wantErr)
				}
				if len(ran) > 0 {
					t.Fatalf("ran %v after a refusal", ran)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if strings.Join(ran, "|") != strings.Join(c.wantRun, "|") {
				t.Fatalf("ran %v, want %v", ran, c.wantRun)
			}
			for _, f := range []string{filepath.Join(dir, "cortex-networkd"), filepath.Join(dir, c.name, "pki", "node.key"),
				filepath.Join(unitDir, "cortex-agent-"+c.name+".service")} {
				if _, err := os.Stat(f); err != nil {
					t.Fatalf("missing %s", f)
				}
			}
			// And removed again: unit and dir go, the program stays.
			ran = nil
			if err := m.Remove(context.Background(), c.name); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(dir, c.name)); !os.IsNotExist(err) {
				t.Fatal("daemon dir left after remove")
			}
			if _, err := os.Stat(filepath.Join(unitDir, "cortex-agent-"+c.name+".service")); !os.IsNotExist(err) {
				t.Fatal("unit file left after remove")
			}
			if _, err := os.Stat(filepath.Join(dir, "cortex-networkd")); err != nil {
				t.Fatal("program removed with the daemon")
			}
			if ran[0] != "systemctl disable --now cortex-agent-"+c.name {
				t.Fatalf("remove ran %v", ran)
			}
		})
	}
}
