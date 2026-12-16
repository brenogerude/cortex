package containers

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// linuxRoot is a service that runs its commands for real. It runs only in
// the throwaway container infra/move-linux-test.sh starts.
func linuxRoot(t *testing.T) (*Service, func(string) string) {
	if os.Getenv("CORTEX_LINUX_ROOT") == "" {
		t.Skip("CORTEX_LINUX_ROOT not set")
	}
	sh := func(line string) string {
		t.Helper()
		out, err := exec.Command("sh", "-ec", line).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", line, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	d := DemoDeps(t.TempDir(), false)
	d.Copier = nil
	d.Exec = func(ctx context.Context, argv []string) (string, string, error) {
		var out, said strings.Builder
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Stdout, cmd.Stderr = &out, &said
		err := cmd.Run()
		return out.String(), said.String(), err
	}
	return New(d), sh
}

// pair is a wire in memory.
type pair struct {
	in, out chan frame
	ctx     context.Context
}
type frame struct {
	data []byte
	note *CopyNote
}

func (p pair) Send(b []byte, n *CopyNote) error {
	if n != nil && n.At != nil {
		return nil // the master keeps these
	}
	select {
	case p.out <- frame{b, n}:
		return nil
	case <-p.ctx.Done():
		return p.ctx.Err()
	}
}
func (p pair) Recv() ([]byte, *CopyNote, error) {
	select {
	case f := <-p.in:
		return f.data, f.note, nil
	case <-p.ctx.Done():
		return nil, nil, io.ErrUnexpectedEOF
	}
}

// TestLinuxCopy: owners, modes, times, links, ACLs, attributes and holes
// arrive as they are, as root, and folders are read right.
func TestLinuxCopy(t *testing.T) {
	s, sh := linuxRoot(t)
	root := t.TempDir()
	from, to := filepath.Join(root, "from"), filepath.Join(root, "to", "new")
	sh(`mkdir -p ` + from + `/sub; cd ` + from + `
echo a >a; chown 1234:5678 a; chmod 4750 a; touch -d '2001-02-03 04:05:06' a; ln a b; ln -s a c; mkfifo p
truncate -s 64M hole; setfattr -n user.k -v v a; setfacl -m u:4321:r a; chown 70:70 sub; chmod 700 sub; echo x >sub/x`)
	got, err := s.look(t.Context(), []string{from, to, from + "/a"})
	if err != nil || got[from].kind != "dir" || got[from].entries != 6 || got[to].kind != "none" || got[from+"/a"].kind != "file" || got[to].free == 0 || got[to].real != to {
		t.Errorf("look: %v %+v", err, got)
	}
	if v, err := s.Sizes(t.Context(), []string{from}); err != nil || v.Sizes[from] == 0 || v.Sizes[from] > 1<<20 {
		t.Errorf("sizes: %v %+v", err, v)
	}
	if v, err := s.Folders(t.Context(), from); err != nil || strings.Join(v.Folders, ",") != "sub" {
		t.Errorf("folders: %v %+v", err, v)
	}
	run := func() {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		x, y := make(chan frame), make(chan frame)
		there := make(chan error, 1)
		go func() { there <- rsync{}.Receive(ctx, to, false, &oneWire{Wire: pair{x, y, ctx}}) }()
		here := rsync{}.Send(ctx, from, false, &oneWire{Wire: pair{y, x, ctx}})
		if err := errors.Join(here, <-there); err != nil {
			t.Fatal(err)
		}
	}
	run()
	list := func(dir string) string {
		return sh(`cd ` + dir + `; find . | sort | xargs stat -c '%n %u %g %a %h %s %Y %F'; getfacl -n a; getfattr -d a; readlink c`)
	}
	if a, b := list(from), list(to); a != b {
		t.Errorf("sent\n%s\narrived\n%s", a, b)
	}
	if n := sh("du -k " + to + "/hole | cut -f1"); len(n) > 2 {
		t.Errorf("the hole takes %s KB", n)
	}
	sh("rm " + from + "/c; echo more >" + from + "/sub/y; touch " + to + "/stray")
	run()
	if out := sh("cd " + to + "; find . | sort | tr '\\n' ' '"); out != ". ./a ./b ./hole ./p ./sub ./sub/x ./sub/y" {
		t.Errorf("after the second pass: %s", out)
	}
}
