package hostfile

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// folder is a root with a secret beside it, and ways out of the root.
func folder(t *testing.T) (root, secret string) {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, secret = filepath.Join(top, "conf"), filepath.Join(top, "secret.txt")
	for _, d := range []string{root, filepath.Join(root, "conf.d"), filepath.Join(root, "empty"), filepath.Join(top, "outside")} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for p, b := range map[string]string{
		secret:                          "secret",
		filepath.Join(root, "app.conf"): "a=1\n",
		filepath.Join(root, "conf.d", "one.conf"): "one",
		filepath.Join(root, "data.db"):            "a\x00b",
		filepath.Join(root, "site.key"):           "-----BEGIN RSA " + "PRIVATE KEY-----\n",
		filepath.Join(root, "big.txt"):            strings.Repeat("x", MaxText+1),
	} {
		if err := os.WriteFile(p, []byte(b), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	for name, to := range map[string]string{"out": secret, "outdir": filepath.Join(top, "outside"), "up": "../secret.txt", "in": "app.conf"} {
		if err := os.Symlink(to, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mkfifo(filepath.Join(root, "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, secret
}

func TestDo(t *testing.T) {
	base := Hash([]byte("a=1\n"))
	for name, tc := range map[string]struct {
		q    Request
		code Code   // "": done
		file string // read after it
		want string
	}{
		"read":                           {q: Request{Op: Read, Rel: "app.conf"}},
		"read through a link inside":     {q: Request{Op: Read, Rel: "in"}},
		"read a link out":                {q: Request{Op: Read, Rel: "out"}, code: Failed},
		"read a relative link out":       {q: Request{Op: Read, Rel: "up"}, code: Failed},
		"read up":                        {q: Request{Op: Read, Rel: "../secret.txt"}, code: Refused},
		"read a pipe":                    {q: Request{Op: Read, Rel: "pipe"}, code: Refused},
		"read a folder":                  {q: Request{Op: Read, Rel: "conf.d"}, code: Refused},
		"read a database":                {q: Request{Op: Read, Rel: "data.db"}, code: Refused},
		"read a key":                     {q: Request{Op: Read, Rel: "site.key"}, code: Refused},
		"read a large one":               {q: Request{Op: Read, Rel: "big.txt"}, code: Refused},
		"read what is not there":         {q: Request{Op: Read, Rel: "nope"}, code: Missing},
		"list a link out":                {q: Request{Op: List, Rel: "outdir"}, code: Failed},
		"write":                          {q: Request{Op: Write, Rel: "app.conf", Text: "a=2\n", Base: base}, file: "app.conf", want: "a=2\n"},
		"write a shorter text":           {q: Request{Op: Write, Rel: "app.conf", Text: "a"}, file: "app.conf", want: "a"},
		"write over another":             {q: Request{Op: Write, Rel: "app.conf", Text: "a=2\n", Base: "old"}, code: Changed, file: "app.conf", want: "a=1\n"},
		"write a link out":               {q: Request{Op: Write, Rel: "out", Text: "x"}, code: Failed, file: "../secret.txt", want: "secret"},
		"write over a database":          {q: Request{Op: Write, Rel: "data.db", Text: "x"}, code: Refused, file: "data.db", want: "a\x00b"},
		"write a file that is not there": {q: Request{Op: Write, Rel: "new", Text: "x"}, code: Missing},
		"make a file":                    {q: Request{Op: Make, Rel: "conf.d/two.conf"}, file: "conf.d/two.conf"},
		"make one that is there":         {q: Request{Op: Make, Rel: "app.conf"}, code: Refused, file: "app.conf", want: "a=1\n"},
		"make one through a link out":    {q: Request{Op: Make, Rel: "outdir/x"}, code: Failed},
		"make a folder":                  {q: Request{Op: Make, Rel: "sites", Folder: true}},
		"make one with a line break":     {q: Request{Op: Make, Rel: "a\nb"}, code: Refused},
		"rename":                         {q: Request{Op: Rename, Rel: "app.conf", To: "b.conf"}, file: "b.conf", want: "a=1\n"},
		"rename over another":            {q: Request{Op: Rename, Rel: "app.conf", To: "conf.d/one.conf"}, code: Refused, file: "conf.d/one.conf", want: "one"},
		"rename out":                     {q: Request{Op: Rename, Rel: "app.conf", To: "../x"}, code: Refused},
		"rename through a link out":      {q: Request{Op: Rename, Rel: "app.conf", To: "outdir/x"}, code: Failed, file: "app.conf", want: "a=1\n"},
		"remove a file":                  {q: Request{Op: Remove, Rel: "app.conf"}},
		"remove a link, not its target":  {q: Request{Op: Remove, Rel: "out"}, file: "../secret.txt", want: "secret"},
		"remove a database":              {q: Request{Op: Remove, Rel: "data.db"}, code: Refused},
		"remove a full folder":           {q: Request{Op: Remove, Rel: "conf.d"}, code: Refused},
		"remove an empty folder":         {q: Request{Op: Remove, Rel: "empty"}},
		"remove the folder itself":       {q: Request{Op: Remove}, code: Refused},
	} {
		t.Run(name, func(t *testing.T) {
			root, _ := folder(t)
			tc.q.Root = root
			a := Do(tc.q)
			if a.Code != tc.code || (a.Error == "") != (tc.code == "") {
				t.Fatalf("answer = %q %q, want %q", a.Code, a.Error, tc.code)
			}
			if tc.file != "" {
				if b, err := os.ReadFile(filepath.Join(root, tc.file)); err != nil || string(b) != tc.want {
					t.Errorf("%s = %q %v, want %q", tc.file, b, err, tc.want)
				}
			}
		})
	}
}

func TestList(t *testing.T) {
	root, _ := folder(t)
	a := Do(Request{Op: List, Root: root})
	got := map[string]string{}
	for _, e := range a.Entries {
		got[e.Name] = e.Kind
		if e.Link {
			got[e.Name] += " link"
		}
	}
	for name, want := range map[string]string{"conf.d": "dir", "app.conf": "file", "in": "file link", "out": "other link", "outdir": "other link", "pipe": "other"} {
		if got[name] != want {
			t.Errorf("%s = %q, want %q", name, got[name], want)
		}
	}
	if a.Error != "" || a.Entries[0].Kind != "dir" {
		t.Errorf("answer = %+v", a)
	}
}

// A container can be given one file: writing it keeps the file it holds on
// to, with its mode, and nothing beside it is reached.
func TestOneFile(t *testing.T) {
	root, _ := folder(t)
	file := filepath.Join(root, "app.conf")
	before, _ := os.Stat(file)
	if a := Do(Request{Op: Write, Root: file, Text: "new"}); a.Error != "" {
		t.Fatal(a.Error)
	}
	after, _ := os.Stat(file)
	if !os.SameFile(before, after) || after.Mode() != before.Mode() {
		t.Errorf("the file was replaced: %v, %v", before.Mode(), after.Mode())
	}
	for _, q := range []Request{{Op: Read, Rel: "x"}, {Op: Remove}, {Op: Rename, To: "x"}, {Op: List}} {
		q.Root = file
		if a := Do(q); a.Code != Refused {
			t.Errorf("%s %s = %q %q", q.Op, q.Rel, a.Code, a.Error)
		}
	}
}

func TestAllowed(t *testing.T) {
	own := []string{"/opt/panel/data"}
	for p, want := range map[string]bool{
		"/srv/docker_volumes/nginx": true, "/mnt/pool/apps": true, "/home/me/app": true, "/opt/app": true, "/etcetera": true, "/opt/panel/database": true,
		"/": false, "/etc": false, "/etc/nginx": false, "/srv": false, "/var/run/docker.sock": false, "/run": false, "/proc": false, "/srv/cortex": false,
		"/srv/cortex-core/data": false, "/srv/app/../cortex/data": false, "/opt/panel": false, "/opt/panel/data/x": false, "/var/lib/docker/volumes": false,
	} {
		if got := Allowed(p, own) == nil; got != want {
			t.Errorf("Allowed(%s) = %v, want %v", p, got, want)
		}
	}
	// A folder that is a link to a refused one is refused too.
	root, _ := folder(t)
	if a := Do(Request{Op: List, Root: filepath.Join(root, "outdir"), Own: []string{filepath.Join(filepath.Dir(root), "outside")}}); a.Code != Refused {
		t.Errorf("a link to Cortex's folder: %q %q", a.Code, a.Error)
	}
}

func TestProgram(t *testing.T) {
	root, _ := folder(t)
	b, _ := json.Marshal(Request{Op: Read, Root: root, Rel: "app.conf"})
	for in, want := range map[string]string{string(b): "a=1\n", "nonsense": ""} {
		var out bytes.Buffer
		var a Answer
		if code := Main(strings.NewReader(in), &out); code != 0 {
			t.Fatalf("exit %d", code)
		}
		if err := json.Unmarshal(out.Bytes(), &a); err != nil || a.Text != want || (a.Error == "") != (want != "") {
			t.Errorf("%q: %+v %v", in, a, err)
		}
	}
}
