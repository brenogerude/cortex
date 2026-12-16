package containers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/hostfile"
	"cortex/api/internal/types"
)

func quickWatch(t *testing.T) {
	was, every := upFor, upEvery
	upFor, upEvery = 30*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { upFor, upEvery = was, every })
}

func stateOf(t *testing.T, s *Service, name string) string {
	t.Helper()
	c, _, err := s.find(t.Context(), demoID(name))
	if err != nil {
		t.Fatal(err)
	}
	return c.State
}

func TestApplyFile(t *testing.T) {
	quickWatch(t)
	const site = "/etc/nginx/conf.d/default.conf"
	for name, tc := range map[string]struct {
		container, path string
		text            string
		stopped         bool   // before
		confirm         string // typed
		base            string
		state           types.FileState
		said            string
		kept            bool // the new text is in the file
		after           string
		err             error
	}{
		"a good one":                      {container: "nginx", path: site, text: "server { listen 81; }\n", state: types.FileApplied, kept: true, after: "running"},
		"one its test refuses":            {container: "nginx", path: site, text: "server {\n", state: types.FileRefused, said: "[emerg]", after: "running"},
		"one it does not stay up with":    {container: "nginx", path: site, text: "server { broken; }\n", state: types.FileUndone, after: "running"},
		"a stopped one that starts":       {container: "nginx", path: site, text: "server { }\n", stopped: true, state: types.FileApplied, kept: true, after: "running"},
		"a stopped one that does not":     {container: "nginx", path: site, text: "broken\n", stopped: true, state: types.FileDown, kept: true, after: "exited"},
		"a protected one":                 {container: "gluetun", path: "/gluetun/auth.toml", text: "x", err: ErrConfirm, after: "running"},
		"a protected one, its name typed": {container: "gluetun", path: "/gluetun/auth.toml", text: "x", confirm: "gluetun", state: types.FileApplied, kept: true, after: "running"},
		"one that was changed meanwhile":  {container: "nginx", path: site, text: "x", base: "other", err: ErrChanged, after: "running"},
	} {
		t.Run(name, func(t *testing.T) {
			s := New(DemoDeps(t.TempDir(), false))
			id, ctx := demoID(tc.container), t.Context()
			old, err := s.ReadFile(ctx, id, tc.path)
			if err != nil {
				t.Fatal(err)
			}
			if tc.stopped {
				if err := s.Act(ctx, id, "stop", "", "test"); err != nil {
					t.Fatal(err)
				}
			}
			base := old.Hash
			if tc.base != "" {
				base = tc.base
			}
			out, err := s.ApplyFile(ctx, id, types.ContainerTextEdit{Path: tc.path, Text: tc.text, Base: base, Confirm: tc.confirm}, "test")
			if !errors.Is(err, tc.err) || out.State != tc.state || !strings.Contains(out.Said, tc.said) {
				t.Fatalf("outcome = %+v, %v", out, err)
			}
			now, err := s.ReadFile(ctx, id, tc.path)
			if err != nil {
				t.Fatal(err)
			}
			want := old.Text
			if tc.kept {
				want = tc.text
			}
			if now.Text != want || err == nil && tc.err == nil && out.Hash != now.Hash {
				t.Errorf("the file is %q (%s), want %q (%s)", now.Text, now.Hash, want, out.Hash)
			}
			if got := stateOf(t, s, tc.container); got != tc.after {
				t.Errorf("it is %s, want %s", got, tc.after)
			}
			v, err := s.FileVersions(ctx, id, tc.path)
			if err != nil || (len(v.Versions) == 1) != (tc.err == nil) {
				t.Errorf("versions = %+v, %v", v, err)
			}
		})
	}
}

// What uses the network of a restarted container is restarted with it.
func TestApplyRenewsNetwork(t *testing.T) {
	quickWatch(t)
	s := New(DemoDeps(t.TempDir(), false))
	if _, err := s.ApplyFile(t.Context(), demoID("gluetun"), types.ContainerTextEdit{Path: "/gluetun/auth.toml", Text: "x", Confirm: "gluetun"}, "test"); err != nil {
		t.Fatal(err)
	}
	var did []string
	for _, e := range s.Activity("qbittorrent", "").Events {
		did = append(did, e.Action)
	}
	if strings.Join(did, ",") != "restart" {
		t.Errorf("qbittorrent: %v", did)
	}
}

// A program that writes its configuration when it ends (AdGuard Home) does
// not undo the change, and what it wrote is kept.
func TestApplyOverOwnWrite(t *testing.T) {
	quickWatch(t)
	d := DemoDeps(t.TempDir(), false)
	s, inner, reads := New(d), d.Edit, 0
	const p = "/config/config/system.xml"
	s.d.Edit = func(ctx context.Context, q hostfile.Request) (hostfile.Answer, error) {
		if q.Op == hostfile.Read {
			if reads++; reads == 2 { // after it stopped
				w := q
				w.Op, w.Text = hostfile.Write, "written as it ended"
				if a, err := inner(ctx, w); err != nil || a.Error != "" {
					t.Fatal(err, a.Error)
				}
			}
		}
		return inner(ctx, q)
	}
	id := demoID("jellyfin")
	out, err := s.ApplyFile(t.Context(), id, types.ContainerTextEdit{Path: p, Text: "mine"}, "test")
	if err != nil || out.State != types.FileApplied {
		t.Fatalf("%+v %v", out, err)
	}
	if now, _ := s.ReadFile(t.Context(), id, p); now.Text != "mine" {
		t.Errorf("the file is %q", now.Text)
	}
	v, _ := s.FileVersions(t.Context(), id, p)
	if len(v.Versions) != 2 {
		t.Fatalf("versions = %+v", v)
	}
	if last, err := s.FileVersion(t.Context(), id, p, v.Versions[0].ID); err != nil || last.Text != "written as it ended" {
		t.Errorf("the newest is %q %v", last.Text, err)
	}
}

func TestEditFiles(t *testing.T) {
	s := New(DemoDeps(t.TempDir(), false))
	id, ctx := demoID("nginx"), t.Context()
	places, err := s.Places(ctx, id)
	if err != nil || len(places.Places) != 2 {
		t.Fatalf("places = %+v %v", places, err)
	}
	if a, b := places.Places[0], places.Places[1]; a.Path != "/etc/localtime" || a.Why == "" || b.Path != "/etc/nginx" || b.Kind != "dir" || b.Why != "" {
		t.Errorf("places = %+v", places.Places)
	}
	const made = "/etc/nginx/conf.d/blog.conf"
	if err := s.MakeFile(ctx, id, types.ContainerFileChange{Path: made}, "test"); err != nil {
		t.Fatal(err)
	}
	for i := range editsKept + 3 {
		if _, err := s.SaveFile(ctx, id, types.ContainerTextEdit{Path: made, Text: strings.Repeat("a", i+1)}, "test"); err != nil {
			t.Fatal(err)
		}
	}
	v, err := s.FileVersions(ctx, id, made)
	if err != nil || len(v.Versions) != editsKept || v.Versions[0].Size != editsKept+2 {
		t.Errorf("versions = %+v %v", v, err)
	}
	if err := s.RenameFile(ctx, id, types.ContainerFileChange{Path: made, To: "/etc/nginx/conf.d/news.conf"}, "test"); err != nil {
		t.Fatal(err)
	}
	f, err := s.Folder(ctx, id, "/etc/nginx/conf.d")
	if err != nil || len(f.Entries) != 2 || f.Entries[1].Name != "news.conf" || f.Host != demoNginx+"/conf.d" {
		t.Errorf("folder = %+v %v", f, err)
	}
	if err := s.RemoveFile(ctx, id, types.ContainerFileChange{Path: "/etc/nginx/conf.d/news.conf"}, "test"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/etc/passwd", "/etc/localtime", "/etc/nginx/../passwd", "etc/nginx", "/etc/nginx/ssl/home.example.key", "/etc/nginx/cache/index.db"} {
		if v, err := s.ReadFile(ctx, id, p); err == nil {
			t.Errorf("read %s: %+v", p, v)
		}
	}
	for _, v := range []string{"../../settings.json", "20260101-000000.000000", ""} {
		if _, err := s.FileVersion(ctx, id, made, v); !errors.Is(err, ErrNotFound) {
			t.Errorf("version %q: %v", v, err)
		}
	}
}

// The editor knows only \n: a file with \r\n keeps its own.
func TestLineEnds(t *testing.T) {
	d := DemoDeps(t.TempDir(), false)
	s := New(d)
	id, ctx := demoID("jellyfin"), t.Context()
	const p = "/media/Films/readme.txt"
	if _, err := s.SaveFile(ctx, id, types.ContainerTextEdit{Path: p, Text: "a\r\nb\r\n"}, "test"); err != nil {
		t.Fatal(err)
	}
	// The file had \n, so it keeps \n.
	if v, _ := s.ReadFile(ctx, id, p); v.Hash != hostfile.Hash([]byte("a\nb\n")) {
		t.Error("\\n became \\r\\n")
	}
	file := filepath.Join(s.d.Dir, "demo-files/mnt/pool/media/Films/readme.txt")
	if err := os.WriteFile(file, []byte("a\r\nb\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	v, err := s.ReadFile(ctx, id, p)
	if err != nil || v.Text != "a\nb\n" {
		t.Fatalf("%q %v", v.Text, err)
	}
	if _, err := s.SaveFile(ctx, id, types.ContainerTextEdit{Path: p, Text: "a\nc\n", Base: v.Hash}, "test"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(file); string(b) != "a\r\nc\r\n" {
		t.Errorf("the file is %q", b)
	}
}

// TestRealApply does it to a real nginx, made for the test.
func TestRealApply(t *testing.T) {
	s, run := realDocker(t)
	s.d.Edit = hostfile.AsRoot([]string{os.Args[0], "-test.run=^TestHelperProgram$", "files"})
	t.Setenv("CORTEX_TEST_FILES", "1")
	const name = "cortex-test-edit"
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(home, ".cortex-test-edit-") // a folder the engine's machine shares
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	const good = "server { listen 80; location / { return 200 'one'; } }\n"
	if err := os.WriteFile(filepath.Join(dir, "default.conf"), []byte(good), 0o644); err != nil {
		t.Fatal(err)
	}
	id := run("run", "-d", "--name", name, "-v", dir+":/etc/nginx/conf.d", "nginx:stable-alpine")
	t.Cleanup(func() { run("rm", "-f", name) })
	const p = "/etc/nginx/conf.d/default.conf"
	body := func() string { return run("exec", name, "wget", "-qO-", "http://127.0.0.1/") }
	for _, tc := range []struct {
		text  string
		state types.FileState
		said  string
		body  string
	}{
		{strings.Replace(good, "one", "two", 1), types.FileApplied, "", "two"},
		{"server { listen 80 }\n", types.FileRefused, "test failed", "two"},
		// The syntax is right, a folder it names is not there.
		{good + "server { listen 127.0.0.2:81; error_log /nope/x; }\n", types.FileRefused, "nope", "two"},
	} {
		v, err := s.ReadFile(t.Context(), id, p)
		if err != nil {
			t.Fatal(err)
		}
		out, err := s.ApplyFile(t.Context(), id, types.ContainerTextEdit{Path: p, Text: tc.text, Base: v.Hash}, "test")
		if err != nil || out.State != tc.state || !strings.Contains(out.Said, tc.said) {
			t.Fatalf("outcome = %+v %v", out, err)
		}
		if got := body(); got != tc.body {
			t.Errorf("%s: it serves %q, want %q", tc.state, got, tc.body)
		}
	}
}

// TestRealUndo: a program without a test of its own that ends with the new
// file runs again with the old one.
func TestRealUndo(t *testing.T) {
	s, run := realDocker(t)
	s.d.Edit = func(_ context.Context, q hostfile.Request) (hostfile.Answer, error) { return hostfile.Do(q), nil }
	const name = "cortex-test-undo"
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(home, ".cortex-test-edit-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.WriteFile(filepath.Join(dir, "app.conf"), []byte("good\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// One file is mounted, and it crashes over and over when it is bad.
	id := run("run", "-d", "--name", name, "--restart", "unless-stopped", "-v", dir+"/app.conf:/app.conf", "alpine:3", "sh", "-c",
		`trap 'exit 0' TERM; grep -q good /app.conf || { echo "bad configuration" >&2; exit 1; }; while :; do sleep 0.2; done`)
	t.Cleanup(func() { run("rm", "-f", name) })
	out, err := s.ApplyFile(t.Context(), id, types.ContainerTextEdit{Path: "/app.conf", Text: "wrong\n"}, "test")
	if err != nil || out.State != types.FileUndone || !strings.Contains(out.Said, "bad configuration") {
		t.Fatalf("outcome = %+v %v", out, err)
	}
	if got := run("exec", name, "cat", "/app.conf"); got != "good" {
		t.Errorf("the file is %q", got)
	}
	if out, err = s.ApplyFile(t.Context(), id, types.ContainerTextEdit{Path: "/app.conf", Text: "good 2\n"}, "test"); err != nil || out.State != types.FileApplied {
		t.Fatalf("outcome = %+v %v", out, err)
	}
	if got := run("exec", name, "cat", "/app.conf"); got != "good 2" {
		t.Errorf("the file is %q", got)
	}
}

// TestHelperProgram is the program TestRealApply runs for its files, as
// Cortex runs itself through sudo.
func TestHelperProgram(t *testing.T) {
	if os.Getenv("CORTEX_TEST_FILES") == "" || os.Args[len(os.Args)-1] != "files" {
		t.Skip("run by TestRealApply")
	}
	os.Exit(hostfile.Main(os.Stdin, os.Stdout))
}
