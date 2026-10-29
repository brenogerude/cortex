package httpapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"cortex/api/internal/auth"
	"cortex/api/internal/persist"
	"cortex/api/internal/store"
	"cortex/api/internal/sysdeps"
)

func TestDepsRoutes(t *testing.T) {
	cases := []struct {
		given, when, then  string
		method, path, body string
		wantCode           int
		wantBody           string
	}{
		{"the NAS's packages", "GET /deps", "dnsmasq is missing", "GET", "/api/deps", "", 200, `"id":"dnsmasq","name":"dnsmasq"`},
		{"the NAS's packages", "a missing package is installed", "200 with a running job", "POST", "/api/deps/install", `{"ids":["bridge-utils"]}`, 200, `"state":"running"`},
		{"the NAS's packages", "an unknown id is sent", "400", "POST", "/api/deps/install", `{"ids":["vim"]}`, 400, "unknown dependency"},
		{"the NAS's packages", "the body is not JSON", "400", "POST", "/api/deps/install", `nope`, 400, "invalid body"},
		{"an optional package installed", "it is uninstalled", "200 with a running uninstall", "POST", "/api/deps/uninstall", `{"ids":["nftables"]}`, 200, `"action":"uninstall"`},
		{"a package the network module requires", "it is uninstalled", "400", "POST", "/api/deps/uninstall", `{"ids":["iptables"]}`, 400, "requires it (network)"},
		{"the NAS's packages", "the uninstall body is not JSON", "400", "POST", "/api/deps/uninstall", `nope`, 400, "invalid body"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			dir := t.TempDir()
			ps, err := persist.New(filepath.Join(dir, "data"), time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			f := sysdeps.NewFakeApt()
			f.Delay = 5 * time.Millisecond
			s := sysdeps.New(sysdeps.Deps{Run: f.Run, Stream: f.Stream, LookPath: f.LookPath,
				Modules: func() []string { return []string{"network", "storage"} }})
			srv := httptest.NewServer(New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), ps, fstest.MapFS{}, WithDeps(s)))
			t.Cleanup(func() { s.Wait(); srv.Close() })
			req, _ := http.NewRequest(c.method, srv.URL+c.path, strings.NewReader(c.body))
			req.Header.Set("Content-Type", "application/json")
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if res.StatusCode != c.wantCode || !strings.Contains(string(b), c.wantBody) {
				t.Fatalf("got %d %s", res.StatusCode, b)
			}
		})
	}
}
