package joinnode

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"cortex/api/internal/types"
)

func sumOf(b string) string {
	h := sha256.Sum256([]byte(b))
	return hex.EncodeToString(h[:])
}

func TestSelfUpdate(t *testing.T) {
	core, storaged := "core build 2", "storaged build 2"
	good := types.NodeUpdateRequest{Token: "tok", Arch: runtime.GOARCH,
		Programs: []types.NodeProgram{{Unit: "cortex-core", SHA256: sumOf(core)}, {Unit: "cortex-storaged", SHA256: sumOf(storaged)}},
		Units:    []string{"cortex-agent-opi5", "cortex-agent-opi5-storage"}}
	cases := []struct {
		given, when, then string
		edit              func(r *types.NodeUpdateRequest)
		tls               string // "": plain http master; "right", "wrong", "none": https with a self-made cert, pinned right, wrong, or not at all
		wantErr           string
		wantInstalled     map[string]string // program -> content after the update
	}{
		{given: "a core and a storage daemon", when: "the master sends both programs, core unit first", then: "both installed, the storage unit restarts before the core",
			wantInstalled: map[string]string{"cortex-core": core, "cortex-storaged": storaged}},
		{given: "a download that does not match its sha256", when: "the update runs", then: "refused, the old program stays",
			edit:    func(r *types.NodeUpdateRequest) { r.Programs[1].SHA256 = sumOf("other") },
			wantErr: "the master announced", wantInstalled: map[string]string{"cortex-core": core, "cortex-storaged": "old"}},
		{given: "a unit of another node", when: "the update runs", then: "refused before any download",
			edit:    func(r *types.NodeUpdateRequest) { r.Units = append(r.Units, "cortex-agent-nas") },
			wantErr: "not a unit of node opi5", wantInstalled: map[string]string{"cortex-core": "old", "cortex-storaged": "old"}},
		{given: "a unit name that tries a second command", when: "the update runs", then: "refused",
			edit:    func(r *types.NodeUpdateRequest) { r.Units = []string{"cortex-agent-opi5-x;reboot"} },
			wantErr: "not a unit of node opi5", wantInstalled: map[string]string{"cortex-core": "old", "cortex-storaged": "old"}},
		{given: "a program Cortex does not ship", when: "the update runs", then: "refused",
			edit:    func(r *types.NodeUpdateRequest) { r.Programs[0].Unit = "sh" },
			wantErr: "not a Cortex program", wantInstalled: map[string]string{"cortex-core": "old", "cortex-storaged": "old"}},
		{given: "programs for another CPU", when: "the update runs", then: "refused",
			edit:    func(r *types.NodeUpdateRequest) { r.Arch = "mips" },
			wantErr: "this machine runs", wantInstalled: map[string]string{"cortex-core": "old", "cortex-storaged": "old"}},
		{given: "an https master with a self-made certificate", when: "the request pins its public key", then: "both installed",
			tls: "right", wantInstalled: map[string]string{"cortex-core": core, "cortex-storaged": storaged}},
		{given: "an https master with a self-made certificate", when: "the request pins another key", then: "refused, nothing installed",
			tls: "wrong", wantErr: "pinned", wantInstalled: map[string]string{"cortex-core": "old", "cortex-storaged": "old"}},
		{given: "an https master with a self-made certificate", when: "the request carries no pin", then: "refused by the system certificate check",
			tls: "none", wantErr: "certificate", wantInstalled: map[string]string{"cortex-core": "old", "cortex-storaged": "old"}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// /api/join/<token>/bin/<unit>/<arch>
				p := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/join/"), "/")
				if len(p) != 4 || p[0] != "tok" {
					w.WriteHeader(http.StatusGone)
					return
				}
				_, _ = w.Write([]byte(map[string]string{"cortex-core": core, "cortex-storaged": storaged}[p[2]]))
			})
			srv := httptest.NewServer(h)
			if c.tls != "" {
				srv.Close()
				srv = httptest.NewTLSServer(h)
			}
			t.Cleanup(srv.Close)
			dir := t.TempDir()
			for _, p := range []string{"cortex-core", "cortex-storaged"} {
				if err := os.WriteFile(filepath.Join(dir, p), []byte("old"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			req := good
			req.Programs = append([]types.NodeProgram{}, good.Programs...)
			req.Units = append([]string{}, good.Units...)
			req.Master = srv.URL
			switch c.tls {
			case "right":
				sum := sha256.Sum256(srv.Certificate().RawSubjectPublicKeyInfo)
				req.Pin = base64.StdEncoding.EncodeToString(sum[:])
			case "wrong":
				req.Pin = base64.StdEncoding.EncodeToString(make([]byte, 32))
			}
			if c.edit != nil {
				c.edit(&req)
			}
			var restarted []string
			o := UpdateOptions{Node: "opi5", Dir: dir, Log: func(string, ...any) {},
				Restart: func(u []string) error { restarted = u; return nil }}
			restart, err := SelfUpdate(context.Background(), o, req)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("err = %v, want %q", err, c.wantErr)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				restart()
				if want := []string{"cortex-agent-opi5-storage", "cortex-agent-opi5"}; !reflect.DeepEqual(restarted, want) {
					t.Fatalf("restarted %v, want %v", restarted, want)
				}
			}
			for p, want := range c.wantInstalled {
				b, _ := os.ReadFile(filepath.Join(dir, p))
				if string(b) != want {
					t.Fatalf("%s = %q, want %q", p, b, want)
				}
			}
			left, _ := filepath.Glob(filepath.Join(dir, ".*.new"))
			if len(left) > 0 {
				t.Fatalf("temporary files left: %v", left)
			}
		})
	}
}
