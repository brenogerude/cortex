// internal/containers/edit.go - the files a container was given, edited from
// its sheet: the folders and files of this machine that are mounted in it,
// and nothing else of the machine.
//
// Applying a change restarts the container with a way back. Where the
// program can test its own configuration (nginx) it does so first. Then the
// container is stopped BEFORE the file is written: some programs (AdGuard
// Home) write their configuration when they end, over what was changed
// meanwhile. One that ran before and does not stay up gets the old text back.
package containers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"cortex/api/internal/hostfile"
	"cortex/api/internal/types"
	"cortex/api/lib/docker"
)

// ErrChanged: the file is another than the one the change was made from.
var ErrChanged = errors.New("it was changed meanwhile")

const (
	editsDir = "edits"
	// editsKept is how many earlier texts of one file are kept.
	editsKept = 10
	editStamp = "20060102-150405.000000"
	// editTimeout bounds one piece of work on the files.
	editTimeout = 30 * time.Second
	// applyTimeout bounds a whole apply: two stops and two starts at most.
	applyTimeout = 5 * time.Minute
	testTimeout  = 20 * time.Second
	// saidLines is how much of a log says why a container ended.
	saidLines = 30
)

// How long a container has to stay up to count as running, and how often it
// is looked at. Variables for the tests.
var (
	upFor   = 8 * time.Second
	upEvery = time.Second
)

// place is one path of a container on this machine.
type place struct {
	c         types.Container
	path      string // in the container
	root, rel string // the mount's own folder here, and the path in it
	host      string // both as one
}

func (s *Service) edit(ctx context.Context, q hostfile.Request) (hostfile.Answer, error) {
	if s.d.Edit == nil {
		return hostfile.Answer{}, errors.New("files cannot be edited on this machine")
	}
	q.Own = s.d.Own
	ctx, cancel := context.WithTimeout(ctx, editTimeout)
	defer cancel()
	a, err := s.d.Edit(ctx, q)
	if err != nil {
		return a, err
	}
	err = a.Err()
	var e *hostfile.Error
	if errors.As(err, &e) && e.Code == hostfile.Changed {
		return a, ErrChanged
	}
	return a, err
}

func (p place) request(op string) hostfile.Request {
	return hostfile.Request{Op: op, Root: p.root, Rel: p.rel}
}

// locate finds path of container id on this machine. The mount with the
// longest name has it: one can be mounted in another.
func (s *Service) locate(ctx context.Context, id, p string) (place, error) {
	c, _, err := s.find(ctx, id)
	if err != nil {
		return place{}, err
	}
	return in(c, p)
}

func in(c types.Container, p string) (place, error) {
	if !path.IsAbs(p) {
		return place{}, errors.New("not a full path")
	}
	p = path.Clean(p)
	var at *types.ContainerMount
	for i, m := range c.Mounts {
		if within(p, path.Clean(m.Target)) && (at == nil || len(m.Target) > len(at.Target)) {
			at = &c.Mounts[i]
		}
	}
	if at == nil || at.Kind != "bind" {
		return place{}, fmt.Errorf("%s is not in a folder of this machine", p)
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(p, path.Clean(at.Target)), "/")
	return place{c: c, path: p, root: at.Source, rel: rel, host: path.Join(at.Source, rel)}, nil
}

// Places lists the folders and files container id was given.
func (s *Service) Places(ctx context.Context, id string) (types.ContainerPlaces, error) {
	out := types.ContainerPlaces{Places: []types.ContainerPlace{}}
	c, _, err := s.find(ctx, id)
	if err != nil {
		return out, err
	}
	for _, m := range c.Mounts {
		if m.Kind != "bind" {
			continue
		}
		v := types.ContainerPlace{Path: path.Clean(m.Target), Host: m.Source, ReadOnly: m.ReadOnly}
		a, err := s.edit(ctx, hostfile.Request{Op: hostfile.Look, Root: m.Source})
		if err != nil {
			v.Why = err.Error()
		}
		v.Kind = a.Kind
		out.Places = append(out.Places, v)
	}
	slices.SortFunc(out.Places, func(a, b types.ContainerPlace) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

// Folder lists a folder of container id.
func (s *Service) Folder(ctx context.Context, id, p string) (types.ContainerFolder, error) {
	at, err := s.locate(ctx, id, p)
	if err != nil {
		return types.ContainerFolder{}, err
	}
	a, err := s.edit(ctx, at.request(hostfile.List))
	if err != nil {
		return types.ContainerFolder{}, err
	}
	out := types.ContainerFolder{Path: at.path, Host: at.host, Entries: []types.ContainerFile{}, More: a.More}
	for _, e := range a.Entries {
		out.Entries = append(out.Entries, types.ContainerFile{Name: e.Name, Kind: e.Kind, Link: e.Link, Size: e.Size, Modified: e.Modified.Format(time.RFC3339)})
	}
	return out, nil
}

// ReadFile is a text file of container id.
func (s *Service) ReadFile(ctx context.Context, id, p string) (types.ContainerText, error) {
	at, err := s.locate(ctx, id, p)
	if err != nil {
		return types.ContainerText{}, err
	}
	a, err := s.edit(ctx, at.request(hostfile.Read))
	if err != nil {
		return types.ContainerText{}, err
	}
	return types.ContainerText{Path: at.path, Host: at.host, Text: lf(a.Text), Hash: a.Hash, Modified: a.Modified.Format(time.RFC3339)}, nil
}

// lf and like keep a file's line ends: the editor knows only \n, and a file
// that had \r\n gets them back.
func lf(text string) string { return strings.ReplaceAll(text, "\r\n", "\n") }

func like(old, text string) string {
	if text = lf(text); strings.Contains(old, "\r\n") {
		return strings.ReplaceAll(text, "\n", "\r\n")
	}
	return text
}

// editing finds the file an edit is for, as it is now, and keeps its text.
func (s *Service) editing(ctx context.Context, id string, d types.ContainerTextEdit) (place, hostfile.Answer, error) {
	at, err := s.locate(ctx, id, d.Path)
	if err != nil {
		return at, hostfile.Answer{}, err
	}
	old, err := s.edit(ctx, at.request(hostfile.Read))
	if err != nil {
		return at, old, err
	}
	if d.Base != "" && d.Base != old.Hash {
		return at, old, ErrChanged
	}
	if err := hostfile.Text([]byte(d.Text)); err != nil {
		return at, old, err
	}
	return at, old, s.keep(at.host, old.Text)
}

// SaveFile writes a file and restarts nothing.
func (s *Service) SaveFile(ctx context.Context, id string, d types.ContainerTextEdit, from string) (types.ContainerFileOutcome, error) {
	if !s.edits.TryLock() {
		return types.ContainerFileOutcome{}, errEditing
	}
	defer s.edits.Unlock()
	ctx = context.WithoutCancel(ctx)
	at, old, err := s.editing(ctx, id, d)
	if err != nil {
		return types.ContainerFileOutcome{}, err
	}
	hash, err := s.put(ctx, at, like(old.Text, d.Text), old.Hash)
	s.note("save "+at.path, at.c.Name, at.c.Stack, from, err)
	return types.ContainerFileOutcome{State: types.FileSaved, Hash: hash}, err
}

var errEditing = errors.New("another file is being applied: wait for it")

// put writes text to at; base "": over anything.
func (s *Service) put(ctx context.Context, at place, text, base string) (string, error) {
	q := at.request(hostfile.Write)
	q.Text, q.Base = text, base
	a, err := s.edit(ctx, q)
	return a.Hash, err
}

// ApplyFile writes a file and restarts the container with it, or puts the
// old text back.
func (s *Service) ApplyFile(ctx context.Context, id string, d types.ContainerTextEdit, from string) (types.ContainerFileOutcome, error) {
	var none types.ContainerFileOutcome
	if !s.edits.TryLock() {
		return none, errEditing
	}
	defer s.edits.Unlock()
	// The page may lose this call (it can be behind this very container): the
	// work goes on to its end.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), applyTimeout)
	defer cancel()
	at, err := s.locate(ctx, id, d.Path)
	if err != nil {
		return none, err
	}
	c := at.c
	if c.Protected && d.Confirm != c.Name {
		return none, fmt.Errorf("%w: type %s to restart it", ErrConfirm, c.Name)
	}
	if err := s.atRest(c.Stack, c.ID, "restart"); err != nil {
		return none, err
	}
	if s.deploying(c.Stack) {
		return none, ErrBusy
	}
	at, old, err := s.editing(ctx, id, d)
	if err != nil {
		return none, err
	}
	out, err := s.apply(ctx, at, old, like(old.Text, d.Text), from)
	failed := err
	if err == nil && out.State != types.FileApplied {
		failed = fmt.Errorf("%s", map[types.FileState]string{
			types.FileRefused: "its own test refused the file, nothing was restarted",
			types.FileUndone:  "it did not stay up, so the old file is back",
			types.FileDown:    "it does not stay up",
		}[out.State])
	}
	s.note("apply "+at.path, c.Name, c.Stack, from, failed)
	return out, err
}

// deploying reports whether a deploy of stack runs.
func (s *Service) deploying(stack string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[stack]
	return stack != "" && j != nil && j.view().State == "running"
}

func (s *Service) apply(ctx context.Context, at place, old hostfile.Answer, text, from string) (types.ContainerFileOutcome, error) {
	var none types.ContainerFileOutcome
	c := at.c
	ran := c.State == "running"
	if ran && nginxRe.MatchString(c.Image+" "+at.path) {
		hash, err := s.put(ctx, at, text, old.Hash)
		if err != nil {
			return none, err
		}
		if said, ok := s.accepts(ctx, c.ID); !ok {
			back, err := s.put(ctx, at, old.Text, hash)
			return types.ContainerFileOutcome{State: types.FileRefused, Said: said, Back: true, Hash: back}, err
		}
	}
	if c.State != "exited" && c.State != "created" && c.State != "dead" {
		if err := s.do(ctx, c, "stop", from); err != nil {
			if _, perr := s.put(ctx, at, old.Text, ""); perr != nil {
				log.Printf("containers: put %s back: %v", at.host, perr)
			}
			return none, err
		}
	}
	// What the program wrote as it ended is kept before it is written over.
	if now, err := s.edit(ctx, at.request(hostfile.Read)); err == nil && now.Hash != old.Hash && now.Text != text {
		if err := s.keep(at.host, now.Text); err != nil {
			log.Printf("containers: keep %s: %v", at.host, err)
		}
	}
	hash, err := s.put(ctx, at, text, "")
	if err != nil {
		if ran {
			err = errors.Join(err, s.startAgain(ctx, c, from))
		}
		return none, err
	}
	said, up, err := s.startAndWatch(ctx, c, from)
	if up {
		return types.ContainerFileOutcome{State: types.FileApplied, Hash: hash}, s.sharers(ctx, c, from)
	}
	if err != nil && said == "" {
		said = err.Error()
	}
	if !ran { // it did not run with the old text either: there is no better one
		return types.ContainerFileOutcome{State: types.FileDown, Said: said, Hash: hash}, nil
	}
	back, err := s.put(ctx, at, old.Text, "")
	if err != nil {
		return none, fmt.Errorf("%s does not stay up, and its old file could not be put back: %w", c.Name, err)
	}
	out := types.ContainerFileOutcome{State: types.FileUndone, Said: said, Back: true, Hash: back}
	again, up, _ := s.startAndWatch(ctx, c, from)
	if !up {
		out.State, out.Said = types.FileDown, again
		return out, nil
	}
	return out, s.sharers(ctx, c, from)
}

// nginxRe is where nginx's own test can say something of a file.
var nginxRe = regexp.MustCompile(`(?i)nginx|openresty`)

// accepts asks nginx in container id to test its configuration. A container
// without the program has nothing against the file.
func (s *Service) accepts(ctx context.Context, id string) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	said, code, err := s.d.Client.Output(ctx, id, "", []string{"nginx", "-t"})
	if err != nil || code == 126 || code == 127 {
		return "", true
	}
	return strings.TrimSpace(said), code == 0
}

// startAgain starts what was stopped for a change that was not made.
func (s *Service) startAgain(ctx context.Context, c types.Container, from string) error {
	return errors.Join(s.do(ctx, c, "start", from), s.sharers(ctx, c, from))
}

// sharers restarts what uses the network of c, which has a new one now.
func (s *Service) sharers(ctx context.Context, c types.Container, from string) error {
	_, all, err := s.find(ctx, c.ID)
	if err != nil {
		return err
	}
	return s.renew(ctx, c, all, from)
}

// startAndWatch starts c and looks whether it stays up. When it does not it
// is stopped, so it does not start over and over, and said is its log.
func (s *Service) startAndWatch(ctx context.Context, c types.Container, from string) (said string, up bool, err error) {
	began := time.Now()
	if err := s.do(ctx, c, "start", from); err != nil {
		return "", false, err
	}
	first, raw, err := s.record(ctx, c.ID)
	for end := time.Now().Add(upFor); err == nil; {
		var r record
		if r, raw, err = s.record(ctx, c.ID); err != nil {
			break
		}
		if !r.State.Running || r.State.StartedAt != first.State.StartedAt || r.RestartCount != first.RestartCount {
			break
		}
		if !time.Now().Before(end) {
			return "", true, nil
		}
		select {
		case <-ctx.Done():
			return "", false, ctx.Err()
		case <-time.After(upEvery):
		}
	}
	if err != nil {
		return "", false, err
	}
	// One that keeps crashing is stopped. One that ended says it is stopped
	// already, which is no error.
	if err := s.d.Client.Act(ctx, c.ID, "stop"); err != nil {
		log.Printf("containers: stop %s: %v", c.Name, err)
	}
	_, tty := runs(raw)
	return s.lastWords(ctx, c.ID, tty, began), false, nil
}

// lastWords is what a stopped container printed since began.
func (s *Service) lastWords(ctx context.Context, id string, tty bool, began time.Time) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var lines []string
	_ = s.d.Client.Logs(ctx, id, docker.LogOptions{Tail: saidLines, TTY: tty}, func(l docker.Line) {
		if at, err := time.Parse(time.RFC3339Nano, l.At); err != nil || at.Before(began.Add(-time.Second)) {
			return
		}
		lines = append(lines, l.Text)
	})
	return strings.Join(lines, "\n")
}

// MakeFile makes an empty file or a folder.
func (s *Service) MakeFile(ctx context.Context, id string, d types.ContainerFileChange, from string) error {
	return s.change(ctx, id, d, "create ", from, func(at place) hostfile.Request {
		q := at.request(hostfile.Make)
		q.Folder = d.Folder
		return q
	})
}

// RemoveFile removes a file, whose text is kept, or an empty folder.
func (s *Service) RemoveFile(ctx context.Context, id string, d types.ContainerFileChange, from string) error {
	return s.change(ctx, id, d, "delete ", from, func(at place) hostfile.Request {
		if a, err := s.edit(ctx, at.request(hostfile.Read)); err == nil {
			if err := s.keep(at.host, a.Text); err != nil {
				log.Printf("containers: keep %s: %v", at.host, err)
			}
		}
		return at.request(hostfile.Remove)
	})
}

// RenameFile gives a file another name in the same mount.
func (s *Service) RenameFile(ctx context.Context, id string, d types.ContainerFileChange, from string) error {
	return s.change(ctx, id, d, "rename ", from, func(at place) hostfile.Request {
		q := at.request(hostfile.Rename)
		if to, err := in(at.c, d.To); err == nil && to.root == at.root {
			q.To = to.rel
		}
		return q
	})
}

func (s *Service) change(ctx context.Context, id string, d types.ContainerFileChange, word, from string, ask func(place) hostfile.Request) error {
	if !s.edits.TryLock() {
		return errEditing
	}
	defer s.edits.Unlock()
	at, err := s.locate(ctx, id, d.Path)
	if err != nil {
		return err
	}
	_, err = s.edit(ctx, ask(at))
	s.note(word+at.path, at.c.Name, at.c.Stack, from, err)
	return err
}

// ---- earlier texts -------------------------------------------------------

// editsOf is where the earlier texts of a file of this machine are.
func (s *Service) editsOf(host string) string {
	return filepath.Join(s.d.Dir, editsDir, hostfile.Hash([]byte(host))[:32])
}

// keep puts text aside as an earlier one of host, unless the newest is it.
func (s *Service) keep(host, text string) error {
	dir := s.editsOf(host)
	list := versions(dir)
	if len(list) > 0 {
		if b, err := os.ReadFile(filepath.Join(dir, list[0])); err == nil && string(b) == text {
			return nil
		}
	}
	if err := writeFile(filepath.Join(dir, time.Now().UTC().Format(editStamp)), []byte(text)); err != nil {
		return fmt.Errorf("the old text could not be kept: %w", err)
	}
	for _, n := range list[min(len(list), editsKept-1):] {
		if err := os.Remove(filepath.Join(dir, n)); err != nil {
			log.Printf("containers: %v", err)
		}
	}
	return nil
}

// versions are the names in dir, newest first.
func versions(dir string) []string {
	found, _ := os.ReadDir(dir)
	var out []string
	for _, f := range found {
		if _, err := time.Parse(editStamp, f.Name()); err == nil {
			out = append(out, f.Name())
		}
	}
	slices.Sort(out)
	slices.Reverse(out)
	return out
}

// FileVersions lists the earlier texts of a file of container id.
func (s *Service) FileVersions(ctx context.Context, id, p string) (types.ContainerFileVersions, error) {
	out := types.ContainerFileVersions{Versions: []types.ContainerFileVersion{}}
	at, err := s.locate(ctx, id, p)
	if err != nil {
		return out, err
	}
	dir := s.editsOf(at.host)
	for _, n := range versions(dir) {
		t, _ := time.Parse(editStamp, n)
		v := types.ContainerFileVersion{ID: n, At: t.Format(time.RFC3339)}
		if st, err := os.Stat(filepath.Join(dir, n)); err == nil {
			v.Size = st.Size()
		}
		out.Versions = append(out.Versions, v)
	}
	return out, nil
}

// FileVersion is one earlier text.
func (s *Service) FileVersion(ctx context.Context, id, p, version string) (types.ContainerText, error) {
	at, err := s.locate(ctx, id, p)
	if err != nil {
		return types.ContainerText{}, err
	}
	t, err := time.Parse(editStamp, version)
	if err != nil {
		return types.ContainerText{}, ErrNotFound
	}
	b, err := os.ReadFile(filepath.Join(s.editsOf(at.host), version))
	if err != nil {
		return types.ContainerText{}, ErrNotFound
	}
	return types.ContainerText{Path: at.path, Host: at.host, Text: lf(string(b)), Hash: hostfile.Hash(b), Modified: t.Format(time.RFC3339)}, nil
}
