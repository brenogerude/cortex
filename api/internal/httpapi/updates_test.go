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
	"cortex/api/internal/updates"
)

func TestUpdatesRoutes(t *testing.T) {
	auto := `{"on":true,"scope":"security","at":"04:00","kernel":true,"services":true,"restart":false,"restartAt":"04:30"}`
	testCases := []struct {
		name, method, path, body string
		code                     int
		want                     string
	}{
		{"GIVEN the page: WHEN read -> THEN 200 with the packages", "GET", "/api/updates", "", 200, `"name":"curl"`},
		{"GIVEN the page: WHEN checked -> THEN 200 with a running job", "POST", "/api/updates/check", "", 200, `"action":"check"`},
		{"GIVEN a package: WHEN previewed -> THEN 200 with what comes along", "POST", "/api/updates/preview", `{"names":["linux-image-amd64"]}`, 200, `"added":["linux-image-6.12.122+deb13-amd64"]`},
		{"GIVEN an unknown package: WHEN previewed -> THEN 400", "POST", "/api/updates/preview", `{"names":["vim"]}`, 400, "no update waiting"},
		{"GIVEN a package: WHEN updated -> THEN 200 with a running job", "POST", "/api/updates/run", `{"names":["curl"]}`, 200, `"action":"update"`},
		{"GIVEN an option as a name: WHEN updated -> THEN 400 with the page", "POST", "/api/updates/run", `{"names":["--reinstall"]}`, 400, `"updates":{`},
		{"GIVEN a broken body: WHEN updated -> THEN 400", "POST", "/api/updates/run", `nope`, 400, "invalid body"},
		{"GIVEN a stale service: WHEN restarted -> THEN 200", "POST", "/api/updates/services", `{"names":["cron.service"]}`, 200, `"action":"restart"`},
		{"GIVEN a package: WHEN held -> THEN 200", "PUT", "/api/updates/hold", `{"name":"curl","held":true}`, 200, `{"name":"curl","reason":"held"}`},
		{"GIVEN automatic updates: WHEN turned on -> THEN 200", "PUT", "/api/updates/auto", auto, 200, `"managed":true`},
		{"GIVEN no job: WHEN dismissed -> THEN 200", "DELETE", "/api/updates/job/x", "", 200, `"packages"`},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ps, err := persist.New(filepath.Join(t.TempDir(), "data"), time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			s := updates.New(updates.NewFakeApt().Deps(t.TempDir()))
			srv := httptest.NewServer(New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), ps, fstest.MapFS{}, WithUpdates(s)))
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
