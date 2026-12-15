package joinnode

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"cortex/api/internal/capability"
	"cortex/api/internal/cluster"
	"cortex/api/internal/types"
	"cortex/api/pkg/shared/node"
)

// fakeMaster is how the test master misbehaves.
type fakeMaster struct {
	tls    bool // https with a self-signed certificate (pinned)
	tamper bool // a program's bytes differ from its announced sha256
}

// master serves a real cluster's join routes the way httpapi does, with a
// program per unit and CPU staged on disk.
func master(t *testing.T, fm fakeMaster) (*cluster.Service, *httptest.Server) {
	t.Helper()
	spec, _ := node.Parse("master", "")
	bins := t.TempDir()
	s, err := cluster.New(cluster.Deps{Dir: t.TempDir(), Caps: capability.New(spec, "core"),
		NodeBinary: func(unit, arch string) (string, error) {
			p := filepath.Join(bins, unit+"-"+arch)
			return p, os.WriteFile(p, []byte("#!/bin/sh\n# "+unit+"\n"), 0o755)
		}})
	if err != nil {
		t.Fatal(err)
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/join/"), "/")
		switch {
		case r.Method == http.MethodGet && len(p) == 2 && p[1] == "sums":
			v, err := s.JoinSums(p[0])
			if err != nil {
				w.WriteHeader(http.StatusGone)
				return
			}
			_ = json.NewEncoder(w).Encode(v)
		case r.Method == http.MethodGet: // /api/join/<token>/bin/<unit>/<arch>
			path, err := s.JoinBinary(p[0], p[2], p[3])
			if err != nil {
				w.WriteHeader(http.StatusGone)
				return
			}
			b, _ := os.ReadFile(path)
			if fm.tamper {
				b = append(b, "# tampered\n"...)
			}
			_, _ = w.Write(b)
		default:
			var c types.JoinClaim
			_ = json.NewDecoder(r.Body).Decode(&c)
			b, err := s.ClaimJoin(r.Context(), p[0], "127.0.0.1", c)
			if err != nil {
				w.WriteHeader(http.StatusGone)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
				return
			}
			_ = json.NewEncoder(w).Encode(b)
		}
	})
	srv := httptest.NewUnstartedServer(h)
	if fm.tls {
		srv.StartTLS()
	} else {
		srv.Start()
	}
	t.Cleanup(srv.Close)
	return s, srv
}

// pinOf is the base64 sha256 of the test server's public key.
func pinOf(srv *httptest.Server) string {
	sum := sha256.Sum256(srv.Certificate().RawSubjectPublicKeyInfo)
	return base64.StdEncoding.EncodeToString(sum[:])
}

// caOf is the CA fingerprint the join script hands to cortex-core join.
func caOf(t *testing.T, s *cluster.Service, token string) string {
	t.Helper()
	sh, err := s.JoinScript(token, "http://127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(sh, "CA_SHA256='")
	if !ok || len(rest) < 64 {
		t.Fatalf("no CA_SHA256 in the script:\n%s", sh)
	}
	return rest[:64]
}

func TestInstall(t *testing.T) {
	cases := []struct {
		given, when, then string
		fm                fakeMaster
		caps              []string // explicit -capabilities; nil: detect
		detected          []string
		badToken          bool
		badCA             bool   // -ca-sha256 is not the master's CA
		pin               string // "": the server's own key when fm.tls
		wantUnits         []string
		wantPrograms      []string // module programs downloaded into the dir
		wantErr           string
	}{
		{given: "a machine with two ports and a data disk", when: "it joins", then: "its core owns the baseline, both modules installed",
			detected: []string{"network", "storage"}, wantUnits: []string{"cortex-agent-nas2", "cortex-agent-nas2-network", "cortex-agent-nas2-storage"},
			wantPrograms: []string{"cortex-networkd", "cortex-storaged"}},
		{given: "a machine with nothing to route or store", when: "it joins", then: "its core alone",
			wantUnits: []string{"cortex-agent-nas2"}},
		{given: "an explicit -capabilities network", when: "it joins", then: "detection is skipped",
			caps: []string{"network"}, detected: []string{"storage"}, wantUnits: []string{"cortex-agent-nas2", "cortex-agent-nas2-network"},
			wantPrograms: []string{"cortex-networkd"}},
		{given: "an unknown module", when: "it joins", then: "refused before anything is fetched",
			caps: []string{"gpu"}, wantErr: "unknown module"},
		{given: "a used token", when: "it joins", then: "the master's reason, nothing installed",
			badToken: true, wantErr: "used or has expired"},
		{given: "a claim reply with another CA", when: "it joins", then: "refused, nothing installed",
			badCA: true, wantErr: "CA certificate whose sha256 is not"},
		{given: "a program altered on the way", when: "it joins", then: "refused, nothing installed",
			fm: fakeMaster{tamper: true}, caps: []string{"network"}, wantErr: "program cortex-networkd: checksum mismatch"},
		{given: "an https master with a self-made certificate", when: "it joins pinned to its key", then: "installed",
			fm: fakeMaster{tls: true}, caps: []string{"storage"}, wantUnits: []string{"cortex-agent-nas2", "cortex-agent-nas2-storage"},
			wantPrograms: []string{"cortex-storaged"}},
		{given: "an https master", when: "its key is not the pinned one", then: "refused, nothing installed",
			fm: fakeMaster{tls: true}, caps: []string{"storage"}, pin: "47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU=", wantErr: "the join command pinned"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			s, srv := master(t, c.fm)
			tk, err := s.CreateJoin(types.JoinRequest{Name: "nas2", Port: 9500}, "http://127.0.0.1:8080", "")
			if err != nil {
				t.Fatal(err)
			}
			token := strings.TrimSuffix(strings.TrimPrefix(strings.Fields(tk.Command)[2], "http://127.0.0.1:8080/api/join/"), "/install.sh")
			ca := caOf(t, s, token)
			if c.badToken {
				token = "spent"
			}
			if c.badCA {
				ca = strings.Repeat("0", 64)
			}
			pin := c.pin
			if pin == "" && c.fm.tls {
				pin = pinOf(srv)
			}
			dir, unitDir := t.TempDir(), t.TempDir()
			var runs []string
			err = Install(context.Background(), Options{Master: srv.URL, Token: token, Dir: dir, Capabilities: c.caps, UnitDir: unitDir, Arch: "arm64",
				Pin: pin, CASHA256: ca,
				Detect: func() []string { return c.detected },
				Run: func(_ context.Context, argv ...string) error {
					runs = append(runs, strings.Join(argv, " "))
					return nil
				},
				Log: func(string, ...any) {}})
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("err = %v, want %q", err, c.wantErr)
				}
				if es, _ := os.ReadDir(unitDir); len(es) != 0 || len(runs) != 0 {
					t.Fatalf("installed after a refusal: %v %v", es, runs)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := []string{"id -u cortex", "runuser -u cortex -- sudo -n true", "systemctl daemon-reload", "systemctl enable --now " + strings.Join(c.wantUnits, " ")}
			if strings.Join(runs, "|") != strings.Join(want, "|") {
				t.Fatalf("runs = %v, want %v", runs, want)
			}
			for _, p := range c.wantPrograms {
				if fi, err := os.Stat(filepath.Join(dir, p)); err != nil || fi.Mode().Perm()&0o100 == 0 {
					t.Fatalf("program %s: %v %v", p, fi, err)
				}
			}
			for _, u := range c.wantUnits {
				b, err := os.ReadFile(filepath.Join(unitDir, u+".service"))
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(b), "\nUser=cortex\nGroup=cortex\n") {
					t.Fatalf("%s does not run as cortex:\n%s", u, b)
				}
				core := u == "cortex-agent-nas2"
				if got := strings.Contains(string(b), "-baseline=true"); got != core {
					t.Fatalf("%s baseline = %v:\n%s", u, got, b)
				}
				if core && !strings.Contains(string(b), filepath.Join(dir, "cortex-core")+" ") {
					t.Fatalf("core unit does not run cortex-core:\n%s", b)
				}
				name := strings.TrimPrefix(u, cluster.UnitPrefix)
				fi, err := os.Stat(filepath.Join(dir, name, "pki", "node.key"))
				if err != nil || fi.Mode().Perm() != 0o600 {
					t.Fatalf("node.key: %v %v", fi, err)
				}
				setup, _ := os.ReadFile(filepath.Join(dir, name, "setup.toml"))
				if !strings.Contains(string(setup), "[node]\nmaster = false") {
					t.Fatalf("%s setup.toml is not a node:\n%s", name, setup)
				}
			}
			if got := len(s.List().Agents); got != len(c.wantUnits) {
				t.Fatalf("master lists %d agents, want %d", got, len(c.wantUnits))
			}
		})
	}
}

// fakeSys builds a /sys tree: Ethernet ports, a wireless port, a bridge
// (no device), and block devices with sizes.
func fakeSys(t *testing.T, eth int, wifi bool, disks map[string]string) string {
	t.Helper()
	root := t.TempDir()
	mk := func(p, body string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < eth; i++ {
		d := filepath.Join(root, "class", "net", "eth"+strconv.Itoa(i))
		mk(filepath.Join(d, "type"), "1\n")
		mk(filepath.Join(d, "device", "uevent"), "")
	}
	if wifi {
		d := filepath.Join(root, "class", "net", "wlan0")
		mk(filepath.Join(d, "type"), "1\n")
		mk(filepath.Join(d, "device", "uevent"), "")
		mk(filepath.Join(d, "wireless", "x"), "")
	}
	mk(filepath.Join(root, "class", "net", "br0", "type"), "1\n") // virtual: no device
	for name, size := range disks {
		mk(filepath.Join(root, "block", name, "size"), size+"\n")
	}
	return root
}

func TestDetectModules(t *testing.T) {
	cases := []struct {
		given  string
		eth    int
		wifi   bool
		docker bool
		disks  map[string]string
		want   string
	}{
		{given: "two Ethernet ports and a data disk beside the SD card", eth: 2,
			disks: map[string]string{"mmcblk0": "62333952", "sda": "9767541168", "loop0": "1000"}, want: "network,storage"},
		{given: "one Ethernet port, one wireless port and the system disk", eth: 1, wifi: true,
			disks: map[string]string{"nvme0n1": "1000215216", "zram0": "100"}, want: ""},
		{given: "a small machine with Docker", eth: 1, docker: true, disks: map[string]string{"sda": "100"}, want: "containers"},
		{given: "one port and two disks", eth: 1, disks: map[string]string{"sda": "100", "sdb": "100"}, want: "storage"},
		{given: "eMMC with boot partitions and an empty card reader", eth: 3,
			disks: map[string]string{"mmcblk0": "100", "mmcblk0boot0": "8", "mmcblk0boot1": "8", "sdc": "0"}, want: "network"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN detected -> THEN "+c.want, func(t *testing.T) {
			if got := strings.Join(DetectModules(fakeSys(t, c.eth, c.wifi, c.disks), c.docker), ","); got != c.want {
				t.Fatalf("modules = %q, want %q", got, c.want)
			}
		})
	}
}
