package docker

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// fakeExec is one terminal of the fake engine.
type fakeExec struct {
	name, user string
	shell      bool // false: one command, done at once
	none       bool // the image has no shell
	running    bool
	cols, rows int
	hangup     func()
	argv       []string
	code       int
}

// Terminals is how many shells run.
func (f *Fake) Terminals() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, e := range f.execs {
		if e.running {
			n++
		}
	}
	return n
}

// exec is the engine's exec endpoints around a toy shell: it echoes what is
// typed, knows a few commands, and an image in NoShell has none.
func (f *Fake) exec(w http.ResponseWriter, r *http.Request, path string, answer func(int, any)) {
	p := strings.Split(path, "/")
	if p[0] == "containers" {
		var in struct {
			Tty  bool
			User string
			Cmd  []string
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, c := range f.list {
			if c.ID != p[1] {
				continue
			}
			e := &fakeExec{name: strings.TrimPrefix(c.Names[0], "/"), user: in.User, shell: in.Tty, argv: in.Cmd, none: f.NoShell != "" && strings.Contains(c.Image, f.NoShell)}
			if e.user == "" {
				e.user = "root"
			}
			f.execs = append(f.execs, e)
			answer(http.StatusCreated, map[string]string{"Id": fmt.Sprint(len(f.execs) - 1)})
			return
		}
		answer(http.StatusNotFound, map[string]string{"message": "No such container: " + p[1]})
		return
	}
	var i int
	f.mu.Lock()
	if _, err := fmt.Sscan(p[1], &i); err != nil || i >= len(f.execs) {
		f.mu.Unlock()
		answer(http.StatusNotFound, map[string]string{"message": "No such exec instance"})
		return
	}
	e := f.execs[i]
	f.mu.Unlock()
	switch p[2] {
	case "json":
		f.mu.Lock()
		defer f.mu.Unlock()
		answer(http.StatusOK, map[string]any{"Running": e.running, "ExitCode": e.code})
	case "resize":
		f.mu.Lock()
		defer f.mu.Unlock()
		_, _ = fmt.Sscan(r.URL.Query().Get("w"), &e.cols)
		_, _ = fmt.Sscan(r.URL.Query().Get("h"), &e.rows)
		w.WriteHeader(http.StatusOK)
	default:
		if f.Ran != nil && len(e.argv) > 0 && e.argv[0] != "sh" {
			out, code := f.Ran(e.name, e.argv)
			f.mu.Lock()
			e.code = code
			f.mu.Unlock()
			_, _ = w.Write(append(binary.BigEndian.AppendUint32([]byte{1, 0, 0, 0}, uint32(len(out))), out...))
			return
		}
		if !e.shell { // the one command Cortex runs: end the shells
			f.mu.Lock()
			for _, o := range f.execs {
				if o.running && o.name == e.name {
					o.running = false
					o.hangup()
				}
			}
			f.mu.Unlock()
			w.WriteHeader(http.StatusOK)
			return
		}
		var in struct{ ConsoleSize [2]int }
		_ = json.NewDecoder(r.Body).Decode(&in)
		_, _ = io.Copy(io.Discard, r.Body)
		f.mu.Lock()
		e.rows, e.cols = in.ConsoleSize[0], in.ConsoleSize[1]
		f.mu.Unlock()
		f.shell(w, e)
	}
}

func (f *Fake) shell(w http.ResponseWriter, e *fakeExec) {
	conn, rw, err := w.(http.Hijacker).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	say := func(format string, a ...any) { fmt.Fprintf(conn, format, a...) }
	say("HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
	if e.none {
		say("OCI runtime exec failed: exec failed: unable to start container process: exec: \"sh\": executable file not found in $PATH: unknown\r\n")
		return
	}
	f.mu.Lock()
	e.running, e.hangup = true, func() { conn.Close() }
	f.mu.Unlock()
	prompt := fmt.Sprintf("%s@%s:/# ", e.user, e.name)
	say("\x0142\x02%s", prompt)
	line := ""
	for in := bufio.NewReader(rw); ; {
		r, _, err := in.ReadRune()
		if err != nil {
			return // the engine lets the command run on
		}
		switch {
		case r == '\r':
			say("\r\n")
			switch cmd := strings.TrimSpace(line); cmd {
			case "":
			case "exit":
				f.mu.Lock()
				e.running = false
				f.mu.Unlock()
				return
			case "whoami":
				say("%s\r\n", e.user)
			case "hostname":
				say("%s\r\n", e.name)
			case "date":
				say("%s\r\n", time.Now().Format(time.UnixDate))
			case "stty size":
				f.mu.Lock()
				rows, cols := e.rows, e.cols
				f.mu.Unlock()
				say("%d %d\r\n", rows, cols)
			default:
				say("sh: %s: not in this demo\r\n", cmd)
			}
			line = ""
			say("%s", prompt)
		case r == 0x7f:
			if line != "" {
				line = line[:len(line)-1]
				say("\b \b")
			}
		case r >= ' ':
			line += string(r)
			say("%c", r)
		}
	}
}
