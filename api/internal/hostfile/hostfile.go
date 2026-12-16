// internal/hostfile - reading and changing text files in one folder of this
// machine, for the file editor of a container.
//
// The folder is one a container writes to, and the work is done as root, so
// a name in it is not trusted: every access goes through an os.Root opened
// on the folder, and a symlink that leads out of it is an error. Do is the
// whole of it. A Cortex that is not root runs it in a program of its own
// (Main, through sudo), asked on stdin and answered on stdout.
package hostfile

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"cortex/api/lib/sudo"
)

const (
	// MaxText is the largest file that is opened.
	MaxText = 1 << 20
	// MaxEntries is the most of a folder that is listed.
	MaxEntries = 2000
	// maxRequest bounds a request: a text as JSON, at its worst.
	maxRequest = 8 << 20
)

// What can be asked.
const (
	Look   = "look"   // what Root is, and whether it may be used
	List   = "list"   // the folder Rel
	Read   = "read"   // the file Rel
	Write  = "write"  // Text into the file Rel, which is there
	Make   = "make"   // a new empty file Rel, or a folder
	Rename = "rename" // the file Rel to To
	Remove = "remove" // the file Rel, or the empty folder
)

// Request is one thing to do in Root, a folder or a single file. Rel is a
// path in it, "" for Root itself.
type Request struct {
	Op     string `json:"op"`
	Root   string `json:"root"`
	Rel    string `json:"rel,omitempty"`
	To     string `json:"to,omitempty"`
	Text   string `json:"text,omitempty"`
	Folder bool   `json:"folder,omitempty"`
	// Base is the hash of what the change was made from: a file that is
	// another by now is not written over. "": write over anything.
	Base string `json:"base,omitempty"`
	// Own are folders of Cortex itself, which are never opened.
	Own []string `json:"own,omitempty"`
}

// Entry is one thing in a folder. Kind is dir, file or other; Link: it is a
// symlink to that. A link that leads out of the folder is other.
type Entry struct {
	Name     string    `json:"name"`
	Kind     string    `json:"kind"`
	Link     bool      `json:"link,omitempty"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// Code is why something was not done, for who has to tell them apart.
type Code string

const (
	Missing Code = "missing" // it is not there
	Changed Code = "changed" // it is another than Base
	Refused Code = "refused" // it is not for this editor
	Failed  Code = "failed"
)

// Answer is what came of a Request.
type Answer struct {
	Code  Code   `json:"code,omitempty"`
	Error string `json:"error,omitempty"`

	Kind     string    `json:"kind,omitempty"` // look: dir or file
	Entries  []Entry   `json:"entries,omitempty"`
	More     bool      `json:"more,omitempty"` // it has more than MaxEntries
	Text     string    `json:"text,omitempty"`
	Hash     string    `json:"hash,omitempty"`
	Modified time.Time `json:"modified,omitzero"`
}

// Err is the answer as an error, nil when it was done.
func (a Answer) Err() error {
	if a.Error == "" {
		return nil
	}
	return &Error{Code: a.Code, Text: a.Error}
}

// Error is why a request was not done.
type Error struct {
	Code Code
	Text string
}

func (e *Error) Error() string { return e.Text }

func refuse(format string, v ...any) error {
	return &Error{Code: Refused, Text: fmt.Sprintf(format, v...)}
}

// system are the folders that belong to the system, with all in them; whole
// are only refused themselves (a disk is often mounted in one of them).
var (
	system = regexp.MustCompile(`^/(proc|sys|dev|run|var/run|boot|etc|usr|bin|sbin|lib|lib32|lib64|root/\.ssh|var/lib/docker|var/lib/containerd|srv/cortex(-[a-z0-9-]+)?)(/|$)`)
	whole  = regexp.MustCompile(`^/(var|srv|home|root|opt|mnt|media|var/lib)?$`)
)

// Allowed is an error when p is not a folder to edit in: the system's, or
// one that holds Cortex.
func Allowed(p string, own []string) error {
	p = filepath.Clean(p)
	if system.MatchString(p) || whole.MatchString(p) {
		return refuse("%s is part of the system, so it is not edited here", p)
	}
	for _, o := range own {
		if o = filepath.Clean(o); o != "/" && (under(p, o) || under(o, p)) {
			return refuse("Cortex itself is in %s, so it is not edited here", p)
		}
	}
	return nil
}

// under reports whether p is dir or in it.
func under(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// Hash names a file's content.
func Hash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// Do does one request in this process.
func Do(q Request) Answer {
	a, err := do(q)
	if err == nil {
		return a
	}
	var e *Error
	switch {
	case errors.As(err, &e):
		return Answer{Code: e.Code, Error: e.Text}
	case errors.Is(err, fs.ErrNotExist):
		return Answer{Code: Missing, Error: "it is not there anymore"}
	}
	return Answer{Code: Failed, Error: plain(err)}
}

// plain is a file error without the system call it came from.
func plain(err error) string {
	var p *fs.PathError
	if !errors.As(err, &p) {
		return err.Error()
	}
	if strings.Contains(p.Err.Error(), "escapes") {
		return "it is a link to outside this folder"
	}
	return p.Err.Error()
}

func do(q Request) (Answer, error) {
	if !filepath.IsAbs(q.Root) {
		return Answer{}, refuse("%s is not a full path", q.Root)
	}
	if err := Allowed(q.Root, q.Own); err != nil {
		return Answer{}, err
	}
	// Where it really is has to be allowed too.
	dir, err := filepath.EvalSymlinks(q.Root)
	if err != nil {
		return Answer{}, err
	}
	if err := Allowed(dir, q.Own); err != nil {
		return Answer{}, err
	}
	st, err := os.Stat(dir)
	if err != nil {
		return Answer{}, err
	}
	kind := kindOf(st.Mode())
	if kind == "other" {
		return Answer{}, refuse("it is not a file or a folder")
	}
	if q.Op == Look {
		return Answer{Kind: kind}, nil
	}
	rel, err := inside(q.Rel)
	if err != nil {
		return Answer{}, err
	}
	if kind == "file" { // one file was given to the container
		if rel != "." || q.Op != Read && q.Op != Write {
			return Answer{}, refuse("the container was given this one file: it can be changed, not moved or removed")
		}
		dir, rel = filepath.Dir(dir), filepath.Base(dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Answer{}, err
	}
	defer root.Close()
	switch q.Op {
	case List:
		return list(root, rel)
	case Read:
		b, st, err := read(root, rel)
		if err != nil {
			return Answer{}, err
		}
		return Answer{Text: string(b), Hash: Hash(b), Modified: st.ModTime().UTC()}, nil
	case Write:
		return write(root, rel, []byte(q.Text), q.Base)
	}
	if rel == "." {
		return Answer{}, refuse("this is the folder the container was given: it stays")
	}
	switch q.Op {
	case Make:
		return Answer{}, create(root, rel, q.Folder)
	case Rename:
		to, err := inside(q.To)
		if err != nil {
			return Answer{}, err
		}
		return Answer{}, rename(root, rel, to)
	case Remove:
		return Answer{}, remove(root, rel)
	}
	return Answer{}, fmt.Errorf("unknown request %q", q.Op)
}

// inside cleans a path in the folder; "." is the folder itself.
func inside(rel string) (string, error) {
	if rel = strings.TrimPrefix(rel, "/"); rel == "" {
		return ".", nil
	}
	if !filepath.IsLocal(rel) || strings.ContainsFunc(rel, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return "", refuse("%q is not a valid name", rel)
	}
	return filepath.Clean(rel), nil
}

func kindOf(m fs.FileMode) string {
	switch {
	case m.IsDir():
		return "dir"
	case m.IsRegular():
		return "file"
	}
	return "other"
}

func list(root *os.Root, rel string) (Answer, error) {
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_DIRECTORY, 0)
	if err != nil {
		return Answer{}, err
	}
	defer f.Close()
	found, err := f.ReadDir(MaxEntries + 1)
	if err != nil && err != io.EOF {
		return Answer{}, err
	}
	out := Answer{Entries: []Entry{}, More: len(found) > MaxEntries}
	for _, d := range found[:min(len(found), MaxEntries)] {
		st, err := d.Info()
		if err != nil {
			continue // it went away meanwhile
		}
		e := Entry{Name: d.Name(), Kind: kindOf(st.Mode()), Size: st.Size(), Modified: st.ModTime().UTC()}
		if st.Mode()&fs.ModeSymlink != 0 {
			e.Link = true
			if to, err := root.Stat(filepath.Join(rel, d.Name())); err == nil {
				e.Kind, e.Size, e.Modified = kindOf(to.Mode()), to.Size(), to.ModTime().UTC()
			}
		}
		out.Entries = append(out.Entries, e)
	}
	sort.Slice(out.Entries, func(i, j int) bool {
		a, b := out.Entries[i], out.Entries[j]
		if (a.Kind == "dir") != (b.Kind == "dir") {
			return a.Kind == "dir"
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	return out, nil
}

// privateKey is how every PEM private key starts.
var privateKey = []byte("PRIVATE KEY-----")

// Text is an error when b is not for a text editor.
func Text(b []byte) error {
	switch {
	case len(b) > MaxText:
		return refuse("it is larger than 1 MB")
	case bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b):
		return refuse("it is not a text file")
	case bytes.Contains(b, privateKey):
		return refuse("it holds a private key")
	}
	return nil
}

// open opens the regular file rel; it never waits, as a pipe would make it.
func open(root *os.Root, rel string, flag int) (*os.File, fs.FileInfo, error) {
	f, err := root.OpenFile(rel, flag|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err == nil && !st.Mode().IsRegular() {
		err = refuse("it is not a file")
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, st, nil
}

// text reads the whole of f when it is text.
func text(f *os.File) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(f, MaxText+1))
	if err == nil {
		err = Text(b)
	}
	return b, err
}

func read(root *os.Root, rel string) ([]byte, fs.FileInfo, error) {
	f, st, err := open(root, rel, os.O_RDONLY)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	b, err := text(f)
	return b, st, err
}

// write changes the file in place: a container that was given this one file
// holds on to it, and its owner and mode stay. The old text is put back when
// the new one does not fit on the disk.
func write(root *os.Root, rel string, b []byte, base string) (Answer, error) {
	if err := Text(b); err != nil {
		return Answer{}, err
	}
	f, _, err := open(root, rel, os.O_RDWR)
	if err != nil {
		return Answer{}, err
	}
	defer f.Close()
	old, err := text(f)
	if err != nil {
		return Answer{}, err
	}
	if base != "" && Hash(old) != base {
		return Answer{}, &Error{Code: Changed, Text: "it was changed meanwhile"}
	}
	if !bytes.Equal(old, b) {
		if err := fill(f, b); err != nil {
			return Answer{}, errors.Join(err, fill(f, old))
		}
	}
	st, err := f.Stat()
	if err != nil {
		return Answer{}, err
	}
	return Answer{Hash: Hash(b), Modified: st.ModTime().UTC()}, nil
}

func fill(f *os.File, b []byte) error {
	if _, err := f.WriteAt(b, 0); err != nil {
		return err
	}
	if err := f.Truncate(int64(len(b))); err != nil {
		return err
	}
	return f.Sync()
}

func taken(root *os.Root, rel string) error {
	if _, err := root.Lstat(rel); err == nil {
		return refuse("%s is already there", filepath.Base(rel))
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// create makes rel with the owner of the folder it is in, so the container
// can use it like what is beside it.
func create(root *os.Root, rel string, folder bool) error {
	if err := taken(root, rel); err != nil {
		return err
	}
	in, err := root.Stat(filepath.Dir(rel))
	if err != nil {
		return err
	}
	mode := fs.FileMode(0o644)
	if folder {
		mode = 0o755
		err = root.Mkdir(rel, mode)
	} else {
		var f *os.File
		if f, err = root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode); err == nil {
			err = f.Close()
		}
	}
	if err != nil {
		return err
	}
	if st, ok := in.Sys().(*syscall.Stat_t); ok && os.Geteuid() == 0 {
		return root.Lchown(rel, int(st.Uid), int(st.Gid))
	}
	return nil
}

func rename(root *os.Root, rel, to string) error {
	if to == "." {
		return refuse("give it a name")
	}
	if err := own(root, rel); err != nil {
		return err
	}
	if err := taken(root, to); err != nil {
		return err
	}
	return root.Rename(rel, to)
}

// own is an error unless rel is a file this editor opens: what it cannot
// show (a database, a key) it does not move or remove either.
func own(root *os.Root, rel string) error {
	st, err := root.Lstat(rel)
	if err != nil || st.Mode()&fs.ModeSymlink != 0 {
		return err
	}
	_, _, err = read(root, rel)
	return err
}

func remove(root *os.Root, rel string) error {
	st, err := root.Lstat(rel)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		if err := own(root, rel); err != nil {
			return err
		}
		return root.Remove(rel)
	}
	if err := root.Remove(rel); errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST) {
		return refuse("the folder is not empty")
	} else if err != nil {
		return err
	}
	return nil
}

// ---- as root ------------------------------------------------------------

// Main answers the request on in, for a program run as root.
func Main(in io.Reader, out io.Writer) int {
	var q Request
	a := Answer{Code: Failed}
	if err := json.NewDecoder(io.LimitReader(in, maxRequest)).Decode(&q); err != nil {
		a.Error = err.Error()
	} else {
		a = Do(q)
	}
	if json.NewEncoder(out).Encode(a) != nil {
		return 1
	}
	return 0
}

// AsRoot does requests as root: here when this process is, else in this same
// program run with argv (sudo, the program and its word for Main).
func AsRoot(argv []string) func(context.Context, Request) (Answer, error) {
	return func(ctx context.Context, q Request) (Answer, error) {
		if os.Geteuid() == 0 {
			return Do(q), nil
		}
		b, err := json.Marshal(q)
		if err != nil {
			return Answer{}, err
		}
		var out, said bytes.Buffer
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(b), &out, &said
		if err := cmd.Run(); err != nil {
			return Answer{}, fmt.Errorf("could not work on the files as root: %v %s", err, sudo.Clean(said.Bytes()))
		}
		var a Answer
		return a, json.Unmarshal(out.Bytes(), &a)
	}
}
