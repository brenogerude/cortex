// internal/httpapi/system_test.go
package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"cortex/api/internal/auth"
	"cortex/api/internal/persist"
	"cortex/api/internal/scheduler"
	"cortex/api/internal/services"
	"cortex/api/internal/store"
)

// newSystemServer wires the real services and scheduler over their fakes, so
// the routes are tested end to end down to the argv.
func newSystemServer(t *testing.T) *httptest.Server {
	t.Helper()
	dir := t.TempDir()
	ps, err := persist.New(filepath.Join(dir, "data"), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	units := filepath.Join(dir, "units")
	fsc := services.NewFakeSystemctl(units)
	fct := scheduler.NewFakeCrontab()
	_ = os.MkdirAll(filepath.Join(dir, "spool"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "spool", "manager"), nil, 0o600)
	sv := services.New(services.Deps{Run: fsc.Run, UnitDir: units, VendorDirs: []string{}})
	sc := scheduler.New(scheduler.Deps{Run: fct.Run, RunInput: fct.RunInput, SpoolDir: filepath.Join(dir, "spool"),
		Crontab: filepath.Join(dir, "none"), CronD: filepath.Join(dir, "none.d"), Passwd: filepath.Join(dir, "none"),
		LookupUser: func(u string) error {
			if u == "manager" {
				return nil
			}
			return errors.New("unknown")
		}})
	srv := httptest.NewServer(New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), ps, fstest.MapFS{}, WithSystem(sv, sc)))
	t.Cleanup(srv.Close)
	return srv
}

func TestSystemRoutes(t *testing.T) {
	cases := []struct {
		name     string
		method   string
		path     string
		body     string
		wantCode int
		wantBody string
	}{
		{"GIVEN the services list: WHEN read -> THEN 200 with units", "GET", "/api/services", "", 200, `"name":"smbd"`},
		{"GIVEN a stopped unit: WHEN started -> THEN 200 and it reads active", "POST", "/api/services/nmbd/action", `{"action":"start"}`, 200, `"name":"nmbd","description":"Samba NMB Daemon","load":"loaded","active":"active"`},
		{"GIVEN ssh: WHEN stopped -> THEN 403 with the list", "POST", "/api/services/ssh/action", `{"action":"stop"}`, 403, `"services":{`},
		{"GIVEN an unknown verb: WHEN posted -> THEN 400", "POST", "/api/services/smbd/action", `{"action":"mask"}`, 400, "action must be"},
		{"GIVEN an unknown unit: WHEN read -> THEN 404", "GET", "/api/services/nope", "", 404, "not found"},
		{"GIVEN a unit: WHEN its detail is read -> THEN status and unit text", "GET", "/api/services/smbd", "", 200, `"unitText":"# /usr/lib/systemd/system/smbd.service`},
		{"GIVEN an existing name: WHEN registered -> THEN 409", "POST", "/api/services", `{"name":"smbd","execStart":"/bin/sh"}`, 409, "already installed"},
		{"GIVEN a package unit: WHEN deleted -> THEN 400", "DELETE", "/api/services/docker", "", 400, "installed package"},
		{"GIVEN the scheduler: WHEN read -> THEN 200 with jobs and timers", "GET", "/api/scheduler", "", 200, `"unit":"logrotate.timer"`},
		{"GIVEN a valid new job: WHEN posted -> THEN 200 and listed", "POST", "/api/scheduler/jobs", `{"user":"manager","schedule":"@hourly","command":"/bin/true","enabled":true}`, 200, `"command":"/bin/true"`},
		{"GIVEN a bad schedule: WHEN posted -> THEN 400 naming the field", "POST", "/api/scheduler/jobs", `{"user":"manager","schedule":"0 25 * * *","command":"/bin/x"}`, 400, "hour: 25 is outside"},
		{"GIVEN a stale rev: WHEN deleted -> THEN 409", "DELETE", "/api/scheduler/jobs/manager:1?rev=old", "", 409, "changed since"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newSystemServer(t)
			req, _ := http.NewRequest(tc.method, srv.URL+tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			b, _ := io.ReadAll(res.Body)
			if res.StatusCode != tc.wantCode || !strings.Contains(string(b), tc.wantBody) {
				t.Fatalf("%d %s\nwant %d containing %s", res.StatusCode, b, tc.wantCode, tc.wantBody)
			}
			if !json.Valid(b) {
				t.Fatalf("not JSON: %s", b)
			}
		})
	}
}

func TestSystemRoutesAbsentWithoutServices(t *testing.T) {
	t.Run("GIVEN no services wired: WHEN /api/services is read -> THEN it is not a JSON route", func(t *testing.T) {
		ps, _ := persist.New(t.TempDir(), time.Hour)
		srv := httptest.NewServer(New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), ps, fstest.MapFS{"index.html": {Data: []byte("spa")}}))
		defer srv.Close()
		res, err := http.Get(srv.URL + "/api/services")
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode == http.StatusOK && res.Header.Get("Content-Type") == "application/json; charset=utf-8" {
			t.Fatal("route answered without a service")
		}
	})
}
