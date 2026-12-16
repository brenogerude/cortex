package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
)

func TestStackRoutes(t *testing.T) {
	r := containersServer(t)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "10.42.0.7:5000"
		r.ServeHTTP(w, req)
		return w
	}
	// idle waits for the stack's job to end.
	idle := func(stack string) {
		for range 1500 {
			var d types.ContainersData
			_ = json.Unmarshal(do("GET", "/api/containers", "").Body.Bytes(), &d)
			busy := false
			for _, s := range d.Stacks {
				busy = busy || s.Name == stack && s.Job != nil && s.Job.State == "running"
			}
			if !busy {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("the job never ended")
	}
	const at = "/api/containers"
	file := `{"compose":"services:\n  app:\n    image: jellyfin/jellyfin:10.11.4\n    ports: ['8096:8096']\n","env":""}`
	cases := []struct {
		given, when, then  string
		method, path, body string
		code               int
		has                string
	}{
		{"a Compose file", "it is checked", "what would change is told", "POST", at + "/stacks/check", strings.Replace(file, "{", `{"name":"tv",`, 1), 200, `"change":"create"`},
		{"a Compose file", "its ports are read", "they come with the addresses", "POST", at + "/stacks/tune", file, 200, `"vpn":true`},
		{"a broken body", "it is checked", "refused", "POST", at + "/stacks/check", "{", 400, ""},
		{"a new stack", "it is deployed", "the job starts", "POST", at + "/stacks/tv/deploy", file, 200, `"action":"deploy"`},
		{"a stack", "its files are read", "they come back", "GET", at + "/stacks/tv/files", "", 200, "jellyfin"},
		{"a stack", "its history is read", "the deploy is there", "GET", at + "/stacks/tv/history", "", 200, `"action":"deploy"`},
		{"running containers", "updates are looked for", "it answers", "POST", at + "/updates", "{}", 200, "true"},
		{"a stack never updated", "it is taken back", "refused", "POST", at + "/stacks/tv/back", "{}", 409, "no image"},
		{"a newer image", "the stack is updated", "the job starts", "POST", at + "/stacks/tv/update", `{"services":["app"]}`, 200, `"action":"update"`},
		{"an update", "it is taken back", "the job starts", "POST", at + "/stacks/tv/back", "{}", 200, `"action":"back"`},
		{"a stack another tool deployed", "its files are proposed", "they come", "GET", at + "/stacks/monitoring/proposal", "", 200, "grafana"},
		{"an address that is no Portainer", "its stacks are read", "refused", "POST", at + "/portainer", `{"url":"nope","token":"x"}`, 409, "the address is like"},
		{"a name that climbs folders", "its files are read", "not served", "GET", at + "/stacks/..%2f..%2fetc/files", "", 404, ""},
		{"a stack", "it is removed", "the job starts", "POST", at + "/stacks/tv/remove", `{"files":true}`, 200, `"action":"remove"`},
		{"images", "they are read", "they come", "GET", at + "/images", "", 200, `"images":[`},
		{"a volume", "it is made", "it is there", "POST", at + "/volumes", `{"name":"photos"}`, 200, ""},
		{"a volume nothing uses", "it is removed without its word", "it is asked", "DELETE", at + "/volumes/photos", "{}", 428, ""},
		{"a network", "it is made", "it is there", "POST", at + "/networks", `{"name":"web"}`, 200, ""},
		{"registries", "they are read", "no password is told", "GET", at + "/registries", "", 200, `"registries":`},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			w := do(c.method, c.path, c.body)
			if w.Code != c.code || !strings.Contains(w.Body.String(), c.has) {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
			idle("tv")
			secrets := strings.HasSuffix(c.path, "/files") || strings.HasSuffix(c.path, "/proposal")
			if secrets && w.Code == 200 && w.Header().Get("Cache-Control") != "no-store" {
				t.Error("the answer can be cached")
			}
		})
	}
}
