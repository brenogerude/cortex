// Package detach runs commands outside Cortex, so restarting or redeploying
// Cortex never stops a backup or a deploy.
//
// Each command runs under a key (<run id>-<command index>). Its output goes to
// <dir>/<key>.log, its process group to <key>.pid, and its exit status, once it
// ends on its own, to <key>.exit. On a systemd host the command is a transient
// unit named <Unit><key> (its own cgroup: stopping Cortex's service does not
// kill it); elsewhere (dev) it is a setsid child. Streaming a key whose log
// exists attaches to it instead of starting it again: the log is read from the
// start and followed until the exit file appears, so a Cortex that restarted
// mid-run picks it up where it is.
package detach

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"cortex/api/lib/sudo"
)

// wrapper runs the command and records its exit status ($0 is the exit file).
// A command killed by a signal never gets here, so a missing exit file with no
// process left means it was stopped from outside (cancel, reboot).
const wrapper = `c=0; "$@" || c=$?; echo "$c" > "$0.tmp" && mv "$0.tmp" "$0"`

// ErrGone is a command that is no longer running and left no exit status.
var ErrGone = errors.New("its process is gone without an exit status (the server restarted, or it was killed outside Cortex)")

// exitStatus is a command's non-zero exit status.
type exitStatus int

func (e exitStatus) Error() string { return fmt.Sprintf("exit status %d", int(e)) }
func (e exitStatus) ExitCode() int { return int(e) }

// Runner runs commands outside Cortex. See the file comment.
type Runner struct {
	Dir     string   // where logs, pids and exit files live
	Prefix  []string // sudo -n when Cortex is not root
	Unit    string   // what the names of its systemd units start with
	About   string   // what systemd shows before the key
	Systemd bool     // run as transient systemd units
	Poll    time.Duration
}

func (d *Runner) path(key, ext string) string { return filepath.Join(d.Dir, key+ext) }

// Stream starts (or attach to) key and follow its log.
// Cancelling ctx stops the command (SIGCONT then SIGTERM to its group); a
// Cortex that just exits leaves it running.
func (d *Runner) Stream(ctx context.Context, key string, argv []string, line func(string), started func(pgid int)) error {
	if err := os.MkdirAll(d.Dir, 0o700); err != nil {
		return err
	}
	logPath := d.path(key, ".log")
	attached := fileExists(logPath)
	if !attached {
		if err := d.launch(ctx, key, argv); err != nil {
			return err
		}
	}
	pgid := d.pgid(key)
	if attached && pgid > 0 && !d.finished(key) {
		// A rest or pause in force when Cortex stopped would hold it
		// forever; the caller stops it again if the user paused it.
		_ = syscall.Kill(-pgid, syscall.SIGCONT)
	}
	if started != nil {
		started(pgid)
	}
	return d.follow(ctx, key, pgid, line)
}

// launch starts argv under key.
func (d *Runner) launch(ctx context.Context, key string, argv []string) error {
	logPath, exitPath := d.path(key, ".log"), d.path(key, ".exit")
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		return err
	}
	sh := append([]string{"/bin/sh", "-c", wrapper, exitPath}, argv...)
	if d.Systemd {
		unit := d.Unit + key
		run := append(append([]string{}, d.Prefix...), "systemd-run", "--unit="+unit, "--collect", "--quiet",
			"--description="+d.About+" "+key,
			"--property=StandardOutput=append:"+logPath, "--property=StandardError=append:"+logPath, "--")
		run = append(run, sh...)
		if out, err := exec.CommandContext(ctx, run[0], run[1:]...).CombinedOutput(); err != nil {
			return fmt.Errorf("start %s: %v: %s", unit, err, strings.TrimSpace(string(out[:min(len(out), 300)])))
		}
		// systemd puts a service in its own session: MainPID leads the group.
		for i := 0; i < 50; i++ {
			out, _ := d.cmd("systemctl", "show", "-p", "MainPID", "--value", unit).Output()
			if pid, _ := strconv.Atoi(strings.TrimSpace(string(out))); pid > 0 {
				return os.WriteFile(d.path(key, ".pid"), []byte(strconv.Itoa(pid)), 0o600)
			}
			if d.finished(key) {
				return nil
			}
			time.Sleep(100 * time.Millisecond)
		}
		return nil
	}
	f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	full := append(append([]string{}, d.Prefix...), sh...)
	cmd := exec.Command(full[0], full[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdout, cmd.Stderr = f, f
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }() // reap it while this Cortex lives
	return os.WriteFile(d.path(key, ".pid"), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
}

func (d *Runner) cmd(argv ...string) *exec.Cmd {
	full := append(append([]string{}, d.Prefix...), argv...)
	return exec.Command(full[0], full[1:]...)
}

func (d *Runner) pgid(key string) int {
	b, _ := os.ReadFile(d.path(key, ".pid"))
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n
}

func (d *Runner) finished(key string) bool { return fileExists(d.path(key, ".exit")) }

// exit reads the recorded exit status.
func (d *Runner) exit(key string) (int, bool) {
	b, err := os.ReadFile(d.path(key, ".exit"))
	if err != nil {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return -1, true
	}
	return n, true
}

// alive reports whether key's command still runs (stopped counts as running).
func (d *Runner) alive(key string, pgid int) bool {
	if d.Systemd {
		return d.cmd("systemctl", "is-active", "--quiet", d.Unit+key).Run() == nil
	}
	return pgid > 0 && syscall.Kill(-pgid, 0) == nil
}

// follow hands over the log line by line until the command ends.
func (d *Runner) follow(ctx context.Context, key string, pgid int, line func(string)) error {
	f, err := os.Open(d.path(key, ".log"))
	if err != nil {
		return err
	}
	defer f.Close()
	poll := d.Poll
	if poll == 0 {
		poll = 250 * time.Millisecond
	}
	var pending []byte
	buf := make([]byte, 64*1024)
	emit := func(final bool) {
		for {
			i := bytes.IndexAny(pending, "\r\n")
			if i < 0 {
				break
			}
			if l := string(pending[:i]); !sudo.Noise(l) {
				line(l)
			}
			pending = pending[i+1:]
		}
		if final && len(pending) > 0 {
			line(string(pending))
			pending = nil
		}
	}
	drain := func() {
		for {
			n, _ := f.Read(buf)
			if n == 0 {
				break
			}
			pending = append(pending, buf[:n]...)
			emit(false)
		}
		emit(true)
	}
	var stopAt, checked time.Time
	for {
		n, err := f.Read(buf)
		if n > 0 {
			pending = append(pending, buf[:n]...)
			emit(false)
			continue
		}
		if err != nil && err != io.EOF {
			return err
		}
		if code, ok := d.exit(key); ok {
			drain()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if code != 0 {
				return exitStatus(code)
			}
			return nil
		}
		if ctx.Err() != nil && stopAt.IsZero() {
			stopAt = time.Now()
			if pgid > 0 {
				_ = syscall.Kill(-pgid, syscall.SIGCONT)
				_ = syscall.Kill(-pgid, syscall.SIGTERM)
			}
			if d.Systemd {
				_ = d.cmd("systemctl", "stop", "--no-block", d.Unit+key).Run()
			}
		}
		if !stopAt.IsZero() && time.Since(stopAt) > 30*time.Second && pgid > 0 {
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
		}
		// Asking systemd is a fork: at most every 2 seconds.
		if time.Since(checked) < 2*time.Second && d.Systemd {
			time.Sleep(poll)
			continue
		}
		checked = time.Now()
		if !d.alive(key, pgid) {
			if _, ok := d.exit(key); !ok {
				drain()
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return ErrGone
			}
			continue
		}
		time.Sleep(poll)
	}
}

// Has reports whether key was started and not forgotten.
func (d *Runner) Has(key string) bool { return fileExists(d.path(key, ".log")) }

// Forget removes the files of a finished run's commands.
func (d *Runner) Forget(runID string) {
	m, _ := filepath.Glob(filepath.Join(d.Dir, runID+"-*"))
	for _, p := range m {
		_ = os.Remove(p)
	}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }
