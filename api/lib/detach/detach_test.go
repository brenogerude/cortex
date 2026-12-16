package detach

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestCancelAPausedCopy checks a cancel reaches a process group paused by a
// rest: SIGTERM alone would wait for a SIGCONT that never comes.
func TestCancelAPausedCopy(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		d := &Runner{Dir: t.TempDir(), Poll: 10 * time.Millisecond}
		done <- d.Stream(ctx, "r-0", []string{"sh", "-c", "sleep 30"}, func(string) {}, func(pgid int) {
			_ = syscall.Kill(-pgid, syscall.SIGSTOP)
			cancel()
		})
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a cancelled command reported success")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cancelling a paused command hung")
	}
}

// TestAttachesInsteadOfRestarting: a second Stream on a key that is
// already running (Cortex after a restart) follows the same command from the
// start of its log to its exit status, without starting it again.
func TestAttachesInsteadOfRestarting(t *testing.T) {
	dir := t.TempDir()
	count := filepath.Join(dir, "count")
	argv := []string{"sh", "-c", "echo run >> " + count + "; echo a; sleep 0.5; printf 'b\r'; echo c; exit 3"}
	first := &Runner{Dir: filepath.Join(dir, "runs"), Poll: 10 * time.Millisecond}
	go func() { _ = first.Stream(context.Background(), "r1-0", argv, func(string) {}, nil) }()
	for i := 0; i < 200 && !fileExists(filepath.Join(dir, "runs", "r1-0.log")); i++ {
		time.Sleep(5 * time.Millisecond)
	}
	second := &Runner{Dir: filepath.Join(dir, "runs"), Poll: 10 * time.Millisecond}
	var lines []string
	pg := 0
	var code exitStatus
	err := second.Stream(context.Background(), "r1-0", argv, func(l string) { lines = append(lines, l) }, func(p int) { pg = p })
	if !errors.As(err, &code) || code != 3 || strings.Join(lines, ",") != "a,b,c" || pg <= 0 {
		t.Fatalf("err %v lines %q pgid %d", err, lines, pg)
	}
	if got, _ := os.ReadFile(count); string(got) != "run\n" {
		t.Fatalf("command ran %q times", got)
	}
	second.Forget("r1")
	if m, _ := filepath.Glob(filepath.Join(dir, "runs", "r1-*")); len(m) != 0 {
		t.Fatalf("files left: %v", m)
	}
}

// TestGone: a log whose process is gone and left no exit status (a
// reboot) ends the stream with ErrGone instead of waiting forever.
func TestGone(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "r2-0.log"), []byte("half a line"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "r2-0.pid"), []byte("2147483000"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &Runner{Dir: dir, Poll: 10 * time.Millisecond}
	var lines []string
	err := d.Stream(context.Background(), "r2-0", nil, func(l string) { lines = append(lines, l) }, nil)
	if !errors.Is(err, ErrGone) || strings.Join(lines, ",") != "half a line" {
		t.Fatalf("err %v lines %q", err, lines)
	}
}
