package updates

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"cortex/api/internal/types"
)

// unit is the systemd unit a job runs in; only one can exist.
const unit = "cortex-updates"

const logLimit = 400

// The scripts of a job. Names arrive as arguments, never as text. needrestart
// would restart services by itself; this page asks first.
const (
	aptSh = `export LC_ALL=C DEBIAN_FRONTEND=noninteractive NEEDRESTART_SUSPEND=1
apt() { echo "\$ apt-get $*"; apt-get -y -o DPkg::Lock::Timeout=600 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold "$@"; }
`
	// A run cut short leaves packages half set up, and apt refuses to go on.
	mendSh       = `dpkg --force-confdef --force-confold --configure -a` + "\n"
	refreshSh    = mendSh + `apt update || echo "The lists could not be refreshed; going on with the ones already here."` + "\n"
	checkSh      = aptSh + `apt update -o APT::Update::Error-Mode=any`
	updateKeepSh = aptSh + refreshSh + `apt install --only-upgrade --no-remove "$@"`
	updateSh     = aptSh + refreshSh + `apt install --only-upgrade "$@"`
	setupSh      = aptSh + refreshSh + `apt install ` + autoPackage
	restartSh    = `code=0
for u in "$@"; do
  echo "\$ systemctl restart $u"
  case "$u" in
  init.scope) systemctl daemon-reexec || code=1 ;;
  cortex-core.service) systemctl restart --no-block "$u" || code=1 ;;
  *) systemctl restart "$u" || code=1 ;;
  esac
done
exit $code`

	// wrapSh runs a job's script and leaves its exit code in a file, so the
	// result outlives whoever started it.
	wrapSh = `out=$1 script=$2; shift 2; sh -c "$script" sh "$@"; code=$?; echo "$code" > "$out.new"; mv "$out.new" "$out"`
)

func launchUnit(run func(context.Context, []string) (string, error)) func(context.Context, string, []string) error {
	return func(ctx context.Context, logFile string, argv []string) error {
		full := append([]string{"systemd-run", "--quiet", "--collect", "--unit=" + unit,
			"--property=StandardOutput=append:" + logFile, "--property=StandardError=append:" + logFile, "--"}, argv...)
		if o, err := run(ctx, full); err != nil {
			return errors.New("could not start the job: " + aptError(o, err))
		}
		return nil
	}
}

func unitAlive(run func(context.Context, []string) (string, error)) func(context.Context) bool {
	return func(ctx context.Context) bool {
		o, _ := run(ctx, []string{"systemctl", "show", "-p", "ActiveState", "--value", unit + ".service"})
		switch strings.TrimSpace(o) {
		case "active", "activating", "deactivating", "reloading":
			return true
		}
		return false
	}
}

func (s *Service) currentJob() *types.UpdatesJob {
	s.jobMu.Lock()
	defer s.jobMu.Unlock()
	if s.job == nil {
		return nil
	}
	j := *s.job
	return &j
}

func (s *Service) start(ctx context.Context, action string, names []string, script string, args ...string) error {
	if s.d.Alive(ctx) {
		return ErrBusy
	}
	if err := os.MkdirAll(s.d.Dir, 0o750); err != nil {
		return err
	}
	for _, f := range []string{"exit", "exit.new"} {
		if err := os.Remove(s.path(f)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := os.WriteFile(s.path("log"), nil, 0o640); err != nil {
		return err
	}
	now := s.d.Now()
	j := &types.UpdatesJob{ID: strconv.FormatInt(now.UnixNano(), 36), Action: action, Names: append([]string{}, names...), State: "running",
		Log: []string{}, Started: now.UTC().Format(time.RFC3339)}
	if err := s.saveJob(j); err != nil {
		return err
	}
	if err := s.d.Launch(ctx, s.path("log"), append([]string{"sh", "-c", wrapSh, "sh", s.path("exit"), script}, args...)); err != nil {
		_ = os.Remove(s.path("job.json"))
		return err
	}
	log.Printf("updates: %s started: %s", action, strings.Join(names, " "))
	s.follow(j)
	return nil
}

func (s *Service) saveJob(j *types.UpdatesJob) error {
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	return os.WriteFile(s.path("job.json"), b, 0o640)
}

// follow shows j and reads it until it ends.
func (s *Service) follow(j *types.UpdatesJob) {
	done := make(chan struct{})
	s.jobMu.Lock()
	s.job, s.done = j, done
	s.jobMu.Unlock()
	go func() {
		defer close(done)
		gone := 0
		for {
			time.Sleep(s.d.Poll)
			if s.poll(j, &gone) {
				return
			}
		}
	}()
}

// poll reads the job's files once; true when it has ended.
func (s *Service) poll(j *types.UpdatesJob, gone *int) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// Order matters: an exit code read first means the log is complete.
	code, err := os.ReadFile(s.path("exit"))
	lines := readLog(s.path("log"))
	state, problem := "running", ""
	switch {
	case err == nil && strings.TrimSpace(string(code)) == "0":
		state = "ok"
	case err == nil:
		state, problem = "failed", failure(lines)
	case !s.d.Alive(ctx):
		// The unit may have ended between the two reads.
		if *gone++; *gone > 2 {
			state, problem = "failed", "it was interrupted before it finished"
		}
	}
	s.jobMu.Lock()
	defer s.jobMu.Unlock()
	j.Log = lines
	if state == "running" {
		return false
	}
	j.State, j.Error = state, problem
	j.Finished = s.d.Now().UTC().Format(time.RFC3339)
	if err := s.saveJob(j); err != nil {
		log.Printf("updates: keep the job: %v", err)
	}
	log.Printf("updates: %s %s %s", j.Action, state, problem)
	return true
}

func readLog(path string) []string {
	b, _ := os.ReadFile(path)
	lines := []string{}
	for _, l := range strings.Split(string(b), "\n") {
		if i := strings.LastIndexByte(l, '\r'); i >= 0 && i < len(l)-1 {
			l = l[i+1:]
		}
		if l = strings.TrimRight(l, "\r "); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > logLimit {
		lines = lines[len(lines)-logLimit:]
	}
	return lines
}

func failure(lines []string) string {
	return aptError(strings.Join(lines, "\n"), errors.New("it failed without saying why"))
}

// Resume shows the last job again after a restart of Cortex, following it
// when it still runs.
func (s *Service) Resume() {
	b, err := os.ReadFile(s.path("job.json"))
	if err != nil {
		return
	}
	j := &types.UpdatesJob{}
	if json.Unmarshal(b, j) != nil || j.ID == "" {
		return
	}
	if j.State == "running" {
		s.follow(j)
		return
	}
	s.jobMu.Lock()
	s.job = j
	s.jobMu.Unlock()
}

// Dismiss clears a finished job.
func (s *Service) Dismiss(ctx context.Context, id string) (types.UpdatesData, error) {
	s.jobMu.Lock()
	if s.job != nil && s.job.ID == id && s.job.State != "running" {
		s.job = nil
		_ = os.Remove(s.path("job.json"))
	}
	s.jobMu.Unlock()
	return s.Data(ctx)
}

// Wait blocks until the current job ends (tests).
func (s *Service) Wait() {
	s.jobMu.Lock()
	done := s.done
	s.jobMu.Unlock()
	if done != nil {
		<-done
	}
}
