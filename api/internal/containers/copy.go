// internal/containers/copy.go - copying a folder to another machine with
// rsync. Two rsyncs talk: one here that reads, one there that writes. rsync
// wants to start the far one itself, through a program like ssh; that
// program is Cortex (Pipe), which hands rsync's two ends to the daemon over
// a socket, and the daemon to the far daemon over the core's own connection.
// No port opens and no login exists for it.
package containers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"cortex/api/lib/sudo"
)

// Wire joins the two machines of a copy: bytes, or a note.
type Wire interface {
	Send(data []byte, note *CopyNote) error
	Recv() ([]byte, *CopyNote, error)
}

// CopyNote is what the two sides, and the master between them, say beside
// the bytes of a copy. One field at a time.
type CopyNote struct {
	Args []string      `json:"args,omitempty"` // how the source's rsync starts the far one
	End  bool          `json:"end,omitempty"`  // no more bytes from this side
	Code *int          `json:"code,omitempty"` // how the far rsync ended
	At   *CopyProgress `json:"at,omitempty"`   // for the master only
}

// CopyProgress is how far a copy is.
type CopyProgress struct {
	Bytes int64  `json:"bytes"`
	Pct   int    `json:"pct"`
	Rate  string `json:"rate,omitempty"`
	Left  string `json:"left,omitempty"`
}

// Copier copies folders over a wire.
type Copier interface {
	// Send reads src, a file or a folder, here; what left src leaves the
	// copy too.
	Send(ctx context.Context, src string, file bool, w Wire) error
	// Receive writes dst here.
	Receive(ctx context.Context, dst string, file bool, w Wire) error
}

// SendCopy sends source over w, for a move.
func (s *Service) SendCopy(ctx context.Context, source string, w Wire) error {
	file, err := s.sending(ctx, source)
	if err != nil {
		return err
	}
	return s.copier().Send(ctx, source, file, &oneWire{Wire: w})
}

// ReceiveCopy writes what comes for source in move id.
func (s *Service) ReceiveCopy(ctx context.Context, id, source string, w Wire) error {
	dst, file, err := s.receiving(ctx, id, source)
	if err != nil {
		return err
	}
	return s.copier().Receive(ctx, dst, file, &oneWire{Wire: w})
}

func (s *Service) copier() Copier {
	if s.d.Copier != nil {
		return s.d.Copier
	}
	return rsync{root: s.d.Root}
}

// oneWire lets several write to a wire.
type oneWire struct {
	Wire
	mu sync.Mutex
}

func (w *oneWire) Send(data []byte, note *CopyNote) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.Wire.Send(data, note)
}

type rsync struct{ root []string }

// copyFlags: owners by number, times, links, hard links, ACLs, extended
// attributes and holes as they are; what is half there goes on where it was.
var copyFlags = []string{"-aHAXS", "--numeric-ids", "--partial", "--no-inc-recursive", "--info=progress2", "--outbuf=L"}

// vanished: files went away while they were read, as they do while the
// source runs.
const vanished = 24

// rsyncCodes says in words how rsync failed.
var rsyncCodes = map[int]string{11: "a file could not be read or written", 12: "the other side ended", 20: "it was stopped", 23: "some files could not be copied", 30: "the other side does not answer"}

// command is argv as root, ended politely: sudo passes a TERM on, not a KILL.
func (r rsync) command(ctx context.Context, argv ...string) *exec.Cmd {
	argv = append(slices.Clone(r.root), argv...)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

// failed is why an rsync ended, from its last words.
func failed(err error, said string) error {
	if err == nil {
		return nil
	}
	code := -1
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	}
	if code == vanished {
		return nil
	}
	var why []string
	for _, l := range strings.Split(sudo.Clean([]byte(said)), "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "rsync error:") && len(why) < 3 {
			why = append(why, strings.TrimPrefix(l, "rsync: "))
		}
	}
	text := rsyncCodes[code]
	if text == "" {
		text = "rsync ended with code " + strconv.Itoa(code)
	}
	if len(why) > 0 {
		text += ": " + strings.Join(why, "; ")
	}
	return errors.New(text)
}

func (r rsync) Send(ctx context.Context, src string, file bool, w Wire) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	dir, err := os.MkdirTemp("", "cx") // 0700: only Cortex and root get to the socket
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	defer ln.Close()
	self, err := os.Executable()
	if err != nil {
		return err
	}
	args := append([]string{"rsync"}, copyFlags...)
	if !file {
		args = append(args, "--delete", "--exclude=/.snapshots", "--exclude=/lost+found")
		src = strings.TrimSuffix(src, "/") + "/"
	}
	cmd := r.command(ctx, append(args, "-e", "'"+self+"' pipe '"+sock+"'", "--", src, "cortex:/")...)
	var said tail
	cmd.Stderr = &said
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	var far sync.WaitGroup
	far.Go(func() {
		c, err := ln.Accept()
		if err != nil {
			return // rsync never got that far
		}
		stop := context.AfterFunc(ctx, func() { c.Close() })
		defer stop()
		defer c.Close()
		if err := joinPipe(c, w); err != nil {
			cancel(err)
		}
	})
	progress(out, func(p CopyProgress) { _ = w.Send(nil, &CopyNote{At: &p}) })
	err = cmd.Wait()
	ln.Close()
	far.Wait()
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return failed(err, said.String())
}

// progress reads rsync's running total: "1,234,567  45%  12.34MB/s  0:00:10".
func progress(r io.Reader, tell func(CopyProgress)) {
	sc := bufio.NewScanner(r)
	sc.Split(func(b []byte, end bool) (int, []byte, error) {
		if i := bytes.IndexAny(b, "\r\n"); i >= 0 {
			return i + 1, b[:i], nil
		}
		if end && len(b) > 0 {
			return len(b), b, nil
		}
		return 0, nil, nil
	})
	var last time.Time
	var p CopyProgress
	held := false
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 4 || !strings.HasSuffix(f[1], "%") {
			continue
		}
		p = CopyProgress{Rate: f[2], Left: f[3]}
		p.Bytes, _ = strconv.ParseInt(strings.ReplaceAll(f[0], ",", ""), 10, 64)
		p.Pct, _ = strconv.Atoi(strings.TrimSuffix(f[1], "%"))
		if held = time.Since(last) < time.Second; !held {
			last = time.Now()
			tell(p)
		}
	}
	if held {
		tell(p)
	}
	_, _ = io.Copy(io.Discard, r)
}

// joinPipe carries what Pipe says on c over the wire and back, until the far
// rsync ended.
func joinPipe(c net.Conn, w Wire) error {
	in := bufio.NewReaderSize(c, 64<<10)
	line, err := in.ReadBytes('\n')
	if err != nil {
		return err
	}
	var args []string
	if err := json.Unmarshal(line, &args); err != nil {
		return err
	}
	if err := w.Send(nil, &CopyNote{Args: args}); err != nil {
		return err
	}
	go pump(in, w)
	for {
		data, note, err := w.Recv()
		switch {
		case err != nil:
			return err
		case note != nil && note.Code != nil:
			// The code is the last byte: Pipe ends with it.
			_, _ = c.Write([]byte{1, byte(*note.Code)})
			return nil
		case len(data) > 0:
			if err := writeChunk(c, data); err != nil {
				return nil // rsync here is gone, and says why
			}
		}
	}
}

// pump sends what r gives, then that it ended.
func pump(r io.Reader, w Wire) {
	buf := make([]byte, 128<<10)
	for {
		n, err := r.Read(buf)
		if n > 0 && w.Send(bytes.Clone(buf[:n]), nil) != nil {
			return
		}
		if err != nil {
			_ = w.Send(nil, &CopyNote{End: true})
			return
		}
	}
}

// writeChunk is how the daemon hands bytes to Pipe: 0, the length in four
// bytes, the bytes. 1 and a byte is the exit code.
func writeChunk(w io.Writer, b []byte) error {
	n := len(b)
	_, err := w.Write(append([]byte{0, byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}, b...))
	return err
}

// Pipe is what rsync runs in place of ssh: "pipe <socket> <host> rsync
// --server ...". It joins rsync to the daemon and ends as the far rsync did.
func Pipe(args []string) int {
	const broken = 12 // rsync's own code for a lost stream
	if len(args) < 3 {
		fmt.Fprintln(os.Stderr, "pipe: started by rsync only")
		return broken
	}
	c, err := net.Dial("unix", args[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "pipe:", err)
		return broken
	}
	defer c.Close()
	b, _ := json.Marshal(args[2:])
	if _, err := c.Write(append(b, '\n')); err != nil {
		return broken
	}
	go func() {
		_, _ = io.Copy(c, os.Stdin)
		_ = c.(*net.UnixConn).CloseWrite()
	}()
	in := bufio.NewReaderSize(c, 128<<10)
	for {
		kind, err := in.ReadByte()
		if err != nil {
			return broken
		}
		if kind == 1 {
			code, _ := in.ReadByte()
			return int(code)
		}
		var n [4]byte
		if _, err := io.ReadFull(in, n[:]); err != nil {
			return broken
		}
		if _, err := io.CopyN(os.Stdout, in, int64(n[0])<<24|int64(n[1])<<16|int64(n[2])<<8|int64(n[3])); err != nil {
			return broken
		}
	}
}

// serverArg is what the source may ask of the rsync started here. None names
// a file or a program.
var serverArg = regexp.MustCompile(`^(--server|-[A-Za-z]+(\.[A-Za-z]*)?|--numeric-ids|--partial|--delete|--delete-(before|during|delay|after)|--no-inc-recursive|--no-i-r|--log-format=[%A-Za-z]*|--out-format=[%A-Za-z]*|--info=[A-Za-z0-9,]+|--outbuf=L)$`)

// serverArgs checks how the source wants the rsync here started, and puts
// dst in place of the folder it names.
func serverArgs(args []string, dst string) ([]string, error) {
	if len(args) < 4 || args[0] != "rsync" || args[1] != "--server" || args[len(args)-2] != "." {
		return nil, errors.New("not an rsync to write a copy")
	}
	for _, a := range args[1 : len(args)-2] {
		if !serverArg.MatchString(a) {
			return nil, fmt.Errorf("rsync option %q is not allowed", a)
		}
	}
	return append(slices.Clone(args[:len(args)-1]), dst), nil
}

func (r rsync) Receive(ctx context.Context, dst string, file bool, w Wire) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	_, note, err := w.Recv()
	if err != nil {
		return err
	}
	if note == nil {
		return errors.New("a copy starts with how")
	}
	make := dst
	if file {
		make = path.Dir(dst)
	} else {
		dst = strings.TrimSuffix(dst, "/") + "/"
	}
	argv, err := serverArgs(note.Args, dst)
	if err != nil {
		return err
	}
	if out, err := r.command(ctx, "mkdir", "-p", "--", make).CombinedOutput(); err != nil {
		return errors.New(sudo.Clean(out))
	}
	cmd := r.command(ctx, argv...)
	var said tail
	cmd.Stderr = &said
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		defer in.Close()
		for {
			data, note, err := w.Recv()
			if err != nil {
				cancel() // the source or the master is gone
				return
			}
			if note != nil && note.End {
				return
			}
			if len(data) > 0 {
				if _, err := in.Write(data); err != nil {
					return // it ended, and says why below
				}
			}
		}
	}()
	pump(out, w)
	err = failed(cmd.Wait(), said.String())
	if err != nil {
		return err
	}
	code := 0
	return w.Send(nil, &CopyNote{Code: &code})
}

// tail keeps the first words of a program's errors.
type tail struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if room := 4096 - t.b.Len(); room > 0 {
		t.b.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.b.String()
}
