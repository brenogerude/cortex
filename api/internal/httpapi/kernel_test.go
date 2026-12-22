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
	"cortex/api/internal/kernel"
	"cortex/api/internal/persist"
	"cortex/api/internal/store"
)

func TestKernelRoutes(t *testing.T) {
	testCases := []struct {
		name, method, path, body string
		code                     int
		want                     string
	}{
		{"GIVEN the page: WHEN read -> THEN 200 with the version", "GET", "/api/kernel", "", 200, `"kernel":"6.12.122+deb13-amd64"`},
		{"GIVEN the machine: WHEN its catalog is read -> THEN 200 with the hardware", "GET", "/api/kernel/catalog", "", 200, `"devices":["Intel Corporation 82599ES 10-Gigabit SFI/SFP+ Network Connection"]`},
		{"GIVEN a driver: WHEN asked -> THEN 200 with its options", "GET", "/api/kernel/drivers/ixgbe", "", 200, `"name":"allow_unsupported_sfp","type":"bool"`},
		{"GIVEN no such driver: WHEN asked -> THEN 400", "GET", "/api/kernel/drivers/nope", "", 400, "no driver called nope"},
		{"GIVEN an option: WHEN set -> THEN 200 and it is being applied", "PUT", "/api/kernel/option", `{"driver":"ixgbe","name":"debug","value":"4"}`, 200, `"applying":true`},
		{"GIVEN a flag: WHEN set -> THEN 200", "PUT", "/api/kernel/flag", `{"flag":"pcie_aspm=off"}`, 200, `"applying":true`},
		{"GIVEN root=: WHEN set -> THEN 400 with the page", "PUT", "/api/kernel/flag", `{"flag":"root=/dev/sdb"}`, 400, `"kernel":{`},
		{"GIVEN no trial: WHEN kept -> THEN 400", "POST", "/api/kernel/trial", `{"keep":true}`, 400, "no flags are being tried"},
		{"GIVEN a broken body: WHEN sent -> THEN 400", "PUT", "/api/kernel/flag", `nope`, 400, "invalid body"},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ps, err := persist.New(filepath.Join(t.TempDir(), "data"), time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			f, err := kernel.NewFakeMachine(t.TempDir(), false)
			if err != nil {
				t.Fatal(err)
			}
			s := kernel.New(f.Deps(t.TempDir()))
			srv := httptest.NewServer(New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), ps, fstest.MapFS{}, WithKernel(s)))
			defer srv.Close()
			defer s.Wait()
			req, _ := http.NewRequest(tc.method, srv.URL+tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			b, _ := io.ReadAll(res.Body)
			if res.StatusCode != tc.code || !strings.Contains(string(b), tc.want) {
				t.Fatalf("%d %s", res.StatusCode, b)
			}
		})
	}
}
