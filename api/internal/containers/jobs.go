// internal/containers/jobs.go - deploys and removals. Each runs outside
// Cortex (lib/detach) and is followed live; one at a time per stack. What it
// prints is kept with the version it deployed, secret values taken out. A
// deploy that fails is never undone here: a database may already have
// changed its files.
package containers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/detach"
)

// Runner runs commands that outlive Cortex (detach.Runner).
type Runner interface {
	// Stream starts key, or follows it when it was started before.
	Stream(ctx context.Context, key string, argv []string, line func(string), started func(pgid int)) error
	Has(key string) bool
	Forget(run string)
}

// ErrBusy: the stack is being deployed or removed.
var ErrBusy = errors.New("another change of this stack is still running")

// jobLines is how many lines of a job are kept.
const jobLines = 5000

// job is one deploy or removal.
type job struct {
	mu      sync.Mutex
	v       types.StackJob
	lines   []string
	changed chan struct{} // closed, and replaced, on every change
}

func (j *job) view() types.StackJob {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.v
}

func (j *job) change(f func()) {
	j.mu.Lock()
	defer j.mu.Unlock()
	f()
	close(j.changed)
	j.changed = make(chan struct{})
}

// notInFile is what an image's name has and a file's must not.
var notInFile = regexp.MustCompile(`[^a-z0-9_-]+`)

func runID(v types.StackJob) string { return v.ID + "-" + notInFile.ReplaceAllString(v.Stack, "-") }

// begin takes a stack for a new job.
func (s *Service) begin(stack, action, from string) (*job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old := s.jobs[stack]; old != nil && old.view().State == "running" {
		return nil, ErrBusy
	}
	now := time.Now().UTC()
	j := &job{changed: make(chan struct{}), v: types.StackJob{
		ID: strings.Replace(now.Format("20060102-150405.000"), ".", "-", 1), Stack: stack, Action: action, State: "running", From: from, At: now.Format(time.RFC3339)}}
	s.jobs[stack] = j
	return j, nil
}

// Deploy checks d, keeps it as the stack's files and starts deploying it.
func (s *Service) Deploy(ctx context.Context, d types.StackDraft, from string) (types.StackJob, error) {
	if err := s.atRest(d.Name, d.Replaces, "deploy"); err != nil {
		return types.StackJob{}, err
	}
	return s.deploy(ctx, d, from)
}

func (s *Service) deploy(ctx context.Context, d types.StackDraft, from string) (types.StackJob, error) {
	c, dr, err := s.check(ctx, d)
	if err != nil {
		return types.StackJob{}, err
	}
	if c.Error != "" {
		return types.StackJob{}, errors.New(c.Error)
	}
	for _, n := range c.Notes {
		if n.Stop {
			return types.StackJob{}, fmt.Errorf("%s %s", n.Service, n.Text)
		}
	}
	if c.Confirm && d.Confirm != d.Name {
		return types.StackJob{}, fmt.Errorf("%w: type %s to replace a protected container", ErrConfirm, d.Name)
	}
	first, err := s.snapshotArgs(d.Name, dr.m, d.Snapshots)
	if err != nil {
		return types.StackJob{}, err
	}
	j, err := s.begin(d.Name, "deploy", from)
	if err != nil {
		return types.StackJob{}, err
	}
	if err := s.save(d.Name, j.v.ID, types.StackFiles{Compose: d.Compose, Env: d.Env}); err != nil {
		s.end(j, err, nil)
		return types.StackJob{}, err
	}
	s.writeJob(j.v)
	dir := s.stackDir(d.Name)
	args := []string{"up", "-d", "--remove-orphans"}
	if d.Pull {
		args = append(args, "--pull", "always")
	}
	argv := s.compose(d.Name, dir, filepath.Join(dir, composeFile), args...)
	if d.Replaces != "" {
		old, _, err := s.find(ctx, d.Replaces)
		if err != nil {
			s.end(j, err, nil)
			return types.StackJob{}, err
		}
		argv = takeOver(argv, d.Name, old.Name)
	}
	go s.run(j, append(first, argv...), secretValues(parseEnv(d.Env), dr.m.env()), nil)
	s.reread()
	return j.view(), nil
}

// takeOverScript stops a container, keeps it aside under another name and
// runs the deploy ("$@"). When that fails, or what it made does not stay up,
// the old one comes back.
const takeOverScript = `stack=$1 old=$2 aside=$2-before-cortex; shift 2
echo "Stopping $old"
docker stop "$old" >/dev/null && docker rename "$old" "$aside" || { docker start "$old" >/dev/null; exit 1; }
if "$@" && sleep 8 && [ -z "$(docker ps -aq --filter "label=com.docker.compose.project=$stack" --filter status=exited --filter status=restarting --filter status=dead)" ]; then
  docker rm "$aside" >/dev/null; echo "Removed the old $old"; exit 0
fi
docker ps -aq --filter "label=com.docker.compose.project=$stack" | xargs docker rm -f >/dev/null 2>&1
docker rename "$aside" "$old" && docker start "$old" >/dev/null && echo "The new container did not stay up, so the old $old is back"
exit 1`

// takeOver wraps a deploy in takeOverScript, in the same bare environment.
func takeOver(argv []string, stack, old string) []string {
	return scripted(argv, takeOverScript, stack, old)
}

// RemoveStack takes a stack down: its containers and networks, and what opts
// asks for. It needs no Compose file, so it works on any stack.
func (s *Service) RemoveStack(ctx context.Context, stack string, opts types.StackRemoval, from string) (types.StackJob, error) {
	if err := s.atRest(stack, "", "remove"); err != nil {
		return types.StackJob{}, err
	}
	return s.removeStack(ctx, stack, opts, from)
}

func (s *Service) removeStack(ctx context.Context, stack string, opts types.StackRemoval, from string) (types.StackJob, error) {
	if err := s.readable(ctx); err != nil {
		return types.StackJob{}, err
	}
	kept, found := s.managed(stack), false
	for _, c := range s.Data(ctx).Containers {
		if c.Stack != stack {
			continue
		}
		found = true
		if c.Protected && opts.Confirm != stack {
			return types.StackJob{}, fmt.Errorf("%w: %s is protected, type %s to remove the stack", ErrConfirm, c.Name, stack)
		}
	}
	if !found && !kept {
		return types.StackJob{}, ErrNotFound
	}
	j, err := s.begin(stack, "remove", from)
	if err != nil {
		return types.StackJob{}, err
	}
	args := []string{"down", "--remove-orphans"}
	if opts.Volumes {
		args = append(args, "--volumes")
	}
	dir, file := "", ""
	var secrets []string
	if kept {
		dir = s.stackDir(stack)
		file = filepath.Join(dir, composeFile)
		f, _ := readFiles(dir)
		secrets = secretValues(parseEnv(f.Env))
	}
	go s.run(j, s.compose(stack, dir, file, args...), secrets, func() error {
		if opts.Files {
			return s.forgetFiles(stack)
		}
		return nil
	})
	s.reread()
	return j.view(), nil
}

// noiseRe is the part of the output that only fills the screen: the progress
// of one image layer, and warnings the check already showed.
var noiseRe = regexp.MustCompile(`^ ?[0-9a-f]{12}[ :]|level=warning`)

// deploys: the job puts a version of the stack in place.
func deploys(action string) bool { return action == "deploy" || action == "update" || action == "back" }

// run follows a job to its end. then runs when it ended well.
func (s *Service) run(j *job, argv, secrets []string, then func() error) {
	v := j.view()
	last := ""
	err := s.d.Runner.Stream(context.Background(), runID(v)+"-0", argv, func(l string) {
		l = scrub(strings.TrimSpace(l), secrets)
		if l == "" || l == last || noiseRe.MatchString(l) {
			return
		}
		last = l
		j.change(func() {
			if len(j.lines) < jobLines {
				j.lines = append(j.lines, l)
			}
		})
	}, nil)
	if err != nil && last != "" && !errors.Is(err, detach.ErrGone) {
		err = errors.New(strings.TrimPrefix(last, "Error response from daemon: "))
	}
	if err == nil && then != nil {
		err = then()
	}
	s.end(j, err, secrets)
}

// end records how a job went, and only then says it ended.
func (s *Service) end(j *job, err error, secrets []string) {
	v := j.view()
	v.State, v.Ended = "done", time.Now().UTC().Format(time.RFC3339)
	var failed error
	if err != nil {
		v.State, v.Error = "failed", scrub(err.Error(), secrets)
		failed = errors.New(v.Error)
	}
	if deploys(v.Action) {
		j.mu.Lock()
		text := strings.Join(j.lines, "\n") + "\n"
		j.mu.Unlock()
		if err := writeFile(filepath.Join(s.versionDir(v.Stack, v.ID), logFile), []byte(text)); err != nil {
			log.Printf("containers: %s: %v", v.Stack, err)
		}
		s.writeJob(v)
	}
	if v.Action == "pull" {
		s.note(v.Action, v.Stack, "", v.From, failed)
	} else {
		s.note(v.Action, "", v.Stack, v.From, failed)
	}
	s.d.Runner.Forget(runID(v))
	j.change(func() { j.v = v })
	s.reread()
}

// Resume follows again the deploys a restart of Cortex left running.
func (s *Service) Resume() {
	list, _ := os.ReadDir(filepath.Join(s.d.Dir, "stacks"))
	for _, e := range list {
		v := s.lastJob(e.Name())
		if v == nil || v.State != "running" {
			continue
		}
		j := &job{changed: make(chan struct{}), v: *v}
		s.mu.Lock()
		s.jobs[v.Stack] = j
		s.mu.Unlock()
		if !s.d.Runner.Has(runID(*v) + "-0") {
			s.end(j, errors.New("Cortex restarted before it began: deploy it again"), nil)
			continue
		}
		go func() {
			f, _ := readFiles(s.stackDir(v.Stack))
			vars := []map[string]string{parseEnv(f.Env)}
			ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
			defer cancel()
			if dr, err := s.read(ctx, types.StackDraft{Name: v.Stack, Compose: f.Compose, Env: f.Env}); err == nil {
				vars = append(vars, dr.m.env())
			}
			s.run(j, nil, secretValues(vars...), nil)
		}()
	}
}

// JobNow is a stack's last job and the end of what it printed.
func (s *Service) JobNow(stack string) (types.StackJobNow, error) {
	s.mu.Lock()
	j := s.jobs[stack]
	s.mu.Unlock()
	if j == nil {
		return types.StackJobNow{}, ErrNotFound
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return types.StackJobNow{Job: j.v, Lines: append([]string{}, j.lines[max(0, len(j.lines)-20):]...)}, nil
}

// FollowJob hands over a stack's last job and what it prints, until it ends.
func (s *Service) FollowJob(ctx context.Context, stack string, emit func(types.StackJobFrame)) error {
	s.mu.Lock()
	j := s.jobs[stack]
	s.mu.Unlock()
	if j == nil {
		if !s.managed(stack) {
			return ErrNotFound
		}
		v := s.lastJob(stack)
		if v == nil {
			return ErrNotFound
		}
		emit(types.StackJobFrame{Job: *v, Lines: s.versionLog(stack, v.ID)})
		return nil
	}
	for sent := 0; ; {
		j.mu.Lock()
		f := types.StackJobFrame{Job: j.v, Lines: slices.Clone(j.lines[sent:])}
		changed := j.changed
		j.mu.Unlock()
		if f.Lines == nil {
			f.Lines = []string{}
		}
		sent += len(f.Lines)
		emit(f)
		if f.Job.State != "running" {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-changed:
		}
	}
}
