package containers

import (
	"context"
	"io"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/docker"
)

// realDocker is a service on the developer's own engine. Its tests touch
// only containers they make, named cortex-test-*.
func realDocker(t *testing.T) (*Service, func(args ...string) string) {
	sock := os.Getenv("DOCKER_TEST_SOCKET")
	if sock == "" {
		t.Skip("DOCKER_TEST_SOCKET not set")
	}
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("docker", append([]string{"-H", "unix://" + sock}, args...)...).Output()
		if err != nil {
			t.Fatalf("docker %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	exe := func(ctx context.Context, argv []string) (string, string, error) {
		var out, errOut strings.Builder
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Stdout, cmd.Stderr = &out, &errOut
		err := cmd.Run()
		return out.String(), errOut.String(), err
	}
	return New(Deps{Client: docker.New(docker.Unix(sock)), Dir: t.TempDir(), Exec: exe, Installed: func() bool { return true }, Stopped: func(context.Context) bool { return false }}), run
}

func TestRealControl(t *testing.T) {
	s, run := realDocker(t)
	const name = "cortex-test-control"
	id := run("run", "-d", "--name", name, "--memory", "64m", "alpine:3", "sh", "-c",
		`trap 'echo bye; exit 0' TERM; echo to-err >&2; i=0; while :; do i=$((i+1)); [ $((i % 20000)) = 0 ] && echo tick $i; done`)
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })

	_, stopPage := s.Subscribe()
	defer stopPage()
	uses, stopUse := s.SubscribeUse()
	defer stopUse()
	var last types.ContainerUse
	for end := time.After(9 * time.Second); ; {
		select {
		case u := <-uses:
			if v, ok := u.Use[id]; ok {
				last = v
			}
			continue
		case <-end:
		}
		break
	}
	cli := strings.Split(run("stats", "--no-stream", "--format", "{{.CPUPerc}}|{{.MemUsage}}|{{.PIDs}}", name), "|")
	want, _ := strconv.ParseFloat(strings.TrimSuffix(cli[0], "%"), 64)
	t.Logf("cortex %.1f%% %d of %d bytes, %d pids; docker stats %v", last.CPU, last.Memory, last.MemoryLimit, last.PIDs, cli)
	if math.Abs(last.CPU-want) > 25 || last.MemoryLimit != 64<<20 || strconv.Itoa(last.PIDs) != cli[2] {
		t.Error("the figures do not agree with docker stats")
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	texts := make(chan types.ContainerLogLine, 10000)
	go func() {
		_ = s.Logs(ctx, []string{id}, 5000, func(l types.ContainerLogs) {
			for _, x := range l.Lines {
				texts <- x
			}
		})
	}()
	wait := func(text string) types.ContainerLogLine {
		t.Helper()
		for {
			select {
			case l := <-texts:
				if l.Text == text {
					return l
				}
			case <-time.After(15 * time.Second):
				t.Fatalf("%q never came", text)
			}
		}
	}
	if !wait("to-err").Err {
		t.Error("standard error is not told apart")
	}
	step := func(verb, state string) {
		t.Helper()
		if err := s.Act(t.Context(), id, verb, "", "test"); err != nil {
			t.Fatal(err)
		}
		if got := run("inspect", "-f", "{{.State.Status}}", name); got != state {
			t.Fatalf("after %s: %s", verb, got)
		}
	}
	if v, err := s.Size(t.Context(), id); err != nil || v.Total == 0 {
		t.Errorf("size: %+v %v", v, err)
	}
	if err := s.Act(t.Context(), id, "remove", "", "test"); err == nil {
		t.Fatal("a running container was removed")
	} else {
		t.Log(err)
	}
	step("stop", "exited")
	wait("bye")
	step("start", "running")
	wait("to-err") // the log is followed again by itself
	step("restart", "running")
	step("kill", "exited")
	if err := s.Act(t.Context(), id, "remove", "", "test"); err != nil {
		t.Fatal(err)
	}
	if left := run("ps", "-aq", "--filter", "name=^"+name+"$"); left != "" {
		t.Fatal("it is still there")
	}
}

// page is a terminal's far side in a test.
type page struct {
	in  chan string
	out chan string
}

func (p page) Read() ([]byte, int, int, error) {
	s, ok := <-p.in
	if !ok {
		return nil, 0, 0, io.EOF
	}
	if s == "resize" {
		return nil, 120, 40, nil
	}
	return []byte(s), 0, 0, nil
}

func (p page) Write(b []byte) error { p.out <- string(b); return nil }

func TestRealTerminal(t *testing.T) {
	s, run := realDocker(t)
	const name = "cortex-test-terminal"
	id := run("run", "-d", "--name", name, "--init", "alpine:3", "sleep", "600")
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })
	p := page{in: make(chan string), out: make(chan string, 1000)}
	end := make(chan error, 1)
	go func() { end <- s.Terminal(t.Context(), id, Shell{Cols: 80, Rows: 24}, "test", p) }()
	seen := ""
	until := func(want string) {
		t.Helper()
		for late := time.After(10 * time.Second); !strings.Contains(seen, want); {
			select {
			case o := <-p.out:
				seen += o
			case <-late:
				t.Fatalf("no %q in %q", want, seen)
			}
		}
		seen = ""
	}
	until("#")
	p.in <- "stty size\r"
	until("24 80")
	p.in <- "resize"
	p.in <- "stty size; whoami\r"
	until("40 120\r\nroot")
	p.in <- "vi /tmp/x\r"
	until("/tmp/x")
	for _, key := range []string{"i", "hello", "\x1b", ":wq\r"} {
		p.in <- key
		time.Sleep(300 * time.Millisecond)
	}
	until("#")
	p.in <- "cat /tmp/x; top\r"
	until("hello")
	until("Load average")
	if n := strings.Count(run("top", name), "top"); n == 0 {
		t.Error("top does not run")
	}
	close(p.in) // the tab is closed with top running
	if err := <-end; err == nil || !strings.Contains(err.Error(), "closed") {
		t.Errorf("ended %v", err)
	}
	if left := run("top", name, "-o", "pid,args"); strings.Count(left, "\n") != 2 {
		t.Errorf("left running:\n%s", left)
	}

	err := s.Terminal(t.Context(), id, Shell{Program: "zsh", Cols: 80, Rows: 24}, "test", page{in: make(chan string), out: make(chan string, 10)})
	if err == nil || !strings.Contains(err.Error(), "no zsh in this container") {
		t.Errorf("zsh: %v", err)
	}
}
