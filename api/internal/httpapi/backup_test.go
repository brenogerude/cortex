// internal/httpapi/backup_test.go
package httpapi

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"cortex/api/internal/auth"
	"cortex/api/internal/backup"
	"cortex/api/internal/persist"
	"cortex/api/internal/store"
)

// newBackupServer wires the real backup service over a fake rsync and two
// temp "pools", so the routes are tested down to validation and status codes.
func newBackupServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	dir := t.TempDir()
	ps, err := persist.New(filepath.Join(dir, "data"), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	data, bak := filepath.Join(dir, "DATA"), filepath.Join(dir, "BACKUP")
	_ = os.MkdirAll(filepath.Join(data, "Photos"), 0o755)
	_ = os.MkdirAll(bak, 0o755)
	bk := backup.New(backup.Deps{
		Stream:    func(context.Context, string, []string, func(string), func(int)) error { return nil },
		Signal:    func(int, syscall.Signal) error { return nil },
		Roots:     func(context.Context) []string { return []string{data, bak} },
		StateFile: filepath.Join(dir, "backups.json"),
	})
	srv := httptest.NewServer(New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), ps, fstest.MapFS{}, WithBackup(bk)))
	t.Cleanup(srv.Close)
	return srv, dir
}

func TestBackupRoutes(t *testing.T) {
	srv, dir := newBackupServer(t)
	job := `{"name":"Photos","sources":["` + filepath.Join(dir, "DATA", "Photos") + `"],"target":"` + filepath.Join(dir, "BACKUP", "t") +
		`","mode":"mirror","pacing":{"bwLimitKBps":20000,"idleIO":true,"runMinutes":20,"restMinutes":5},"schedule":{"frequency":"monthly","day":1,"hour":3},"enabled":true}`
	cases := []struct {
		name     string
		method   string
		path     string
		body     string
		wantCode int
		wantBody string
	}{
		{"empty page with protective defaults", "GET", "/api/backups", "", 200, `"defaults":{"bwLimitKBps":25600,"idleIO":true,"runMinutes":20,"restMinutes":5,"fsync":false}`},
		{"save a job", "POST", "/api/backups/jobs", job, 200, `"name":"Photos"`},
		{"refuse a source off the pools", "POST", "/api/backups/jobs", strings.Replace(job, filepath.Join(dir, "DATA", "Photos"), "/etc", 1), 400, "not on a mounted pool"},
		{"bad body", "POST", "/api/backups/jobs", "{", 400, "invalid body"},
		{"run an unknown job", "POST", "/api/backups/jobs/nope/run", "", 404, "job nope"},
		{"cancel with nothing running", "POST", "/api/backups/cancel", "", 404, "nothing is running"},
		{"pause with nothing running", "POST", "/api/backups/pause", "", 404, "nothing is running"},
		{"resume with nothing running", "POST", "/api/backups/resume", "", 404, "nothing is running"},
		{"idle status", "GET", "/api/backups", "", 200, `"status":"idle"`},
		{"restore an unknown job", "POST", "/api/backups/restore", `{"jobId":"nope","paths":["/x"]}`, 404, "job nope"},
		{"browse a pool", "GET", "/api/backups/browse?path=" + filepath.Join(dir, "DATA"), "", 200, `"name":"Photos"`},
		{"browse off the pools", "GET", "/api/backups/browse?path=/etc", "", 400, "not on a mounted pool"},
		{"delete an unknown job", "DELETE", "/api/backups/jobs/nope", "", 404, "job nope"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req, _ := http.NewRequest(c.method, srv.URL+c.path, strings.NewReader(c.body))
			req.Header.Set("Content-Type", "application/json")
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			b, _ := io.ReadAll(res.Body)
			if res.StatusCode != c.wantCode || !strings.Contains(string(b), c.wantBody) {
				t.Fatalf("%s %s = %d %s, want %d containing %q", c.method, c.path, res.StatusCode, b, c.wantCode, c.wantBody)
			}
		})
	}
}

// TestBackupStream tails a run over SSE: the opening run and lines frames,
// a file name as rsync prints it, pause and resume as state frames, and the
// done frame.
func TestBackupStream(t *testing.T) {
	dir := t.TempDir()
	ps, _ := persist.New(filepath.Join(dir, "data"), time.Hour)
	data, bak := filepath.Join(dir, "DATA"), filepath.Join(dir, "BACKUP")
	_ = os.MkdirAll(filepath.Join(data, "Photos"), 0o755)
	_ = os.MkdirAll(bak, 0o755)
	hold := make(chan struct{})
	bk := backup.New(backup.Deps{
		Stream: func(ctx context.Context, _ string, _ []string, line func(string), started func(int)) error {
			started(4242)
			line("Photos/2024/a.jpg")
			select {
			case <-hold:
			case <-ctx.Done():
			}
			return nil
		},
		Signal:    func(int, syscall.Signal) error { return nil },
		Roots:     func(context.Context) []string { return []string{data, bak} },
		StateFile: filepath.Join(dir, "backups.json"),
	})
	srv := httptest.NewServer(New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), ps, fstest.MapFS{}, WithBackup(bk)))
	defer srv.Close()
	post := func(path, body string) string {
		res, err := http.Post(srv.URL+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	job := post("/api/backups/jobs", `{"name":"P","sources":["`+filepath.Join(data, "Photos")+`"],"target":"`+filepath.Join(bak, "t")+
		`","mode":"incremental","pacing":{},"schedule":{"frequency":"manual"},"enabled":true}`)
	id := job[strings.Index(job, `"id":"`)+6:]
	id = id[:strings.Index(id, `"`)]

	res, err := http.Get(srv.URL + "/api/backups/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	frames := make(chan string, 100)
	go func() {
		sc := bufio.NewScanner(res.Body)
		var cur string
		for sc.Scan() {
			if l := sc.Text(); l == "" {
				frames <- cur
				cur = ""
			} else {
				cur += l + "\n"
			}
		}
		close(frames)
	}()
	waitFor := func(want string) {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case f := <-frames:
				if strings.Contains(f, want) {
					return
				}
			case <-deadline:
				t.Fatalf("no frame with %q", want)
			}
		}
	}
	waitFor("event: lines")
	if body := post("/api/backups/jobs/"+id+"/run", ""); !strings.Contains(body, `"status":"running"`) {
		t.Fatalf("run: %s", body)
	}
	waitFor(`"text":"Photos/2024/a.jpg"`)
	if body := post("/api/backups/pause", ""); !strings.Contains(body, `"status":"paused"`) {
		t.Fatalf("pause: %s", body)
	}
	waitFor(`"paused":true`)
	if body := post("/api/backups/resume", ""); !strings.Contains(body, `"status":"running"`) {
		t.Fatalf("resume: %s", body)
	}
	waitFor(`"paused":false`)
	close(hold)
	waitFor("event: done")
}
