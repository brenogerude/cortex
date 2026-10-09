// internal/scheduler/scheduler.go - the Scheduler page: every cron job on the
// server and the systemd timers, with add, edit, enable/disable and remove for
// jobs in user crontabs.
//
// Safety rules:
//   - Only user crontabs are written, and only through `crontab -u <user> -`,
//     which checks the file and leaves the old one in place on an error.
//     /etc/crontab and /etc/cron.d belong to the system and packages: shown,
//     never written.
//   - Every write names the revision it was based on; a crontab changed since
//     (by hand, or in another tab) is refused, never overwritten.
//   - The previous text of a crontab is kept in the backup dir before each
//     write. A disabled job stays in the file, commented out with a marker.
//   - One write runs at a time.
package scheduler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/cron"
	"cortex/api/lib/privfs"
	"cortex/api/lib/systemd"
)

var (
	ErrInvalid  = errors.New("invalid request")
	ErrNotFound = errors.New("job not found")
	ErrStale    = errors.New("crontab changed")
	ErrBusy     = errors.New("another scheduler change is running")
)

// InvalidError carries a message that is safe to show.
type InvalidError struct{ Msg string }

func (e InvalidError) Error() string { return e.Msg }
func (e InvalidError) Unwrap() error { return ErrInvalid }

func invalid(f string, a ...any) error { return InvalidError{Msg: fmt.Sprintf(f, a...)} }

// Deps is everything the scheduler touches on the host.
type Deps struct {
	Run        func(ctx context.Context, argv []string) (string, error)
	RunInput   func(ctx context.Context, argv []string, stdin string) (string, error)
	ReadFile   func(path string) ([]byte, error)
	WriteFile  func(path string, data []byte) error
	ReadDir    func(path string) ([]string, error)
	LookupUser func(name string) error
	Now        func() time.Time
	SpoolDir   string // /var/spool/cron/crontabs
	Crontab    string // /etc/crontab
	CronD      string // /etc/cron.d
	Passwd     string // /etc/passwd
	BackupDir  string
}

// Service implements the Scheduler page.
type Service struct {
	d  Deps
	mu sync.Mutex
}

// New fills unset deps with the real host primitives and paths.
func New(d Deps) *Service {
	if d.ReadFile == nil {
		d.ReadFile = os.ReadFile
	}
	if d.WriteFile == nil {
		d.WriteFile = func(p string, b []byte) error { return privfs.WriteFileAtomic(p, b, 0o600) }
	}
	if d.ReadDir == nil {
		d.ReadDir = func(p string) ([]string, error) {
			es, err := os.ReadDir(p)
			names := make([]string, 0, len(es))
			for _, e := range es {
				names = append(names, e.Name())
			}
			return names, err
		}
	}
	if d.LookupUser == nil {
		d.LookupUser = func(name string) error { _, err := user.Lookup(name); return err }
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.SpoolDir == "" {
		d.SpoolDir = "/var/spool/cron/crontabs"
	}
	if d.Crontab == "" {
		d.Crontab = "/etc/crontab"
	}
	if d.CronD == "" {
		d.CronD = "/etc/cron.d"
	}
	if d.Passwd == "" {
		d.Passwd = "/etc/passwd"
	}
	return &Service{d: d}
}

func rev(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8])
}

// userRe-equivalent check: crontab user names are passed as argv, never to a
// shell, but must still be plain account names.
func validUser(u string) bool {
	if u == "" || len(u) > 32 || strings.HasPrefix(u, "-") {
		return false
	}
	for _, r := range u {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.') {
			return false
		}
	}
	return true
}

// readUser returns one user's crontab text ("" when they have none).
func (s *Service) readUser(ctx context.Context, u string) (string, error) {
	out, err := s.d.Run(ctx, cron.ListArgv(u))
	if err != nil {
		if cron.NoCrontab(out) {
			return "", nil
		}
		return "", fmt.Errorf("crontab -l -u %s: %s", u, firstLine(out, err))
	}
	return out, nil
}

// crontabUsers are root plus everyone with a crontab in the spool.
func (s *Service) crontabUsers() []string {
	set := map[string]bool{"root": true}
	if names, err := s.d.ReadDir(s.d.SpoolDir); err == nil {
		for _, n := range names {
			if validUser(n) && !strings.HasPrefix(n, ".") {
				set[n] = true
			}
		}
	}
	return sortedKeys(set)
}

// loginUsers are the accounts a new job may run as: root and the regular
// accounts (uid 1000 and up, excluding nobody).
func (s *Service) loginUsers(have []string) []string {
	set := map[string]bool{}
	for _, u := range have {
		set[u] = true
	}
	if b, err := s.d.ReadFile(s.d.Passwd); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Split(line, ":")
			if len(f) < 7 {
				continue
			}
			uid, err := strconv.Atoi(f[2])
			if err == nil && (uid == 0 || (uid >= 1000 && uid < 65534)) && validUser(f[0]) {
				set[f[0]] = true
			}
		}
	}
	return sortedKeys(set)
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (s *Service) job(id, source, u string, l cron.Line, editable bool) types.CronJob {
	j := types.CronJob{
		ID: id, Source: source, User: u, Schedule: l.Schedule, Command: l.Command,
		Enabled: l.Enabled, Editable: editable, Describe: cron.Describe(l.Schedule),
	}
	if sc, err := cron.ParseSchedule(l.Schedule); err == nil && l.Enabled {
		if t, ok := sc.Next(s.d.Now()); ok {
			j.NextRun = t.Format(time.RFC3339)
		}
	}
	return j
}

// List reads every user crontab, the system crontabs and the systemd timers.
// One unreadable source is reported on its own; the rest still show.
func (s *Service) List(ctx context.Context) (types.SchedulerData, error) {
	out := types.SchedulerData{Jobs: []types.CronJob{}, Sources: []types.CronSource{}, Timers: []types.SystemTimer{}}
	out.TimeZone = s.d.Now().Format("MST -07:00")
	// Everyone who may have a crontab: the spool's owners plus root and the
	// regular accounts (the spool is root-only, so it may not list them all).
	users := s.loginUsers(s.crontabUsers())
	for _, u := range users {
		src := types.CronSource{Name: "crontab of " + u, User: u, Editable: true}
		text, err := s.readUser(ctx, u)
		if err != nil {
			src.Error = err.Error()
			out.Sources = append(out.Sources, src)
			continue
		}
		src.Rev = rev(text)
		out.Sources = append(out.Sources, src)
		for i, raw := range strings.Split(text, "\n") {
			if l := cron.ParseLine(raw, false); l.Kind == cron.Job {
				out.Jobs = append(out.Jobs, s.job(fmt.Sprintf("%s:%d", u, i), src.Name, u, l, true))
			}
		}
	}
	files := []string{s.d.Crontab}
	if names, err := s.d.ReadDir(s.d.CronD); err == nil {
		sort.Strings(names)
		for _, n := range names {
			// cron skips names with a dot (package leftovers like .placeholder
			// or foo.dpkg-old), so they are not shown as jobs.
			if !strings.Contains(n, ".") {
				files = append(files, filepath.Join(s.d.CronD, n))
			}
		}
	}
	for _, f := range files {
		src := types.CronSource{Name: f}
		b, err := s.d.ReadFile(f)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				src.Error = err.Error()
				out.Sources = append(out.Sources, src)
			}
			continue
		}
		src.Rev = rev(string(b))
		out.Sources = append(out.Sources, src)
		for i, raw := range strings.Split(string(b), "\n") {
			if l := cron.ParseLine(raw, true); l.Kind == cron.Job {
				out.Jobs = append(out.Jobs, s.job(fmt.Sprintf("%s:%d", f, i), f, l.User, l, false))
			}
		}
	}
	if tOut, err := s.d.Run(ctx, systemd.ListTimersArgv()); err == nil {
		if timers, err := systemd.ParseTimers(tOut); err == nil {
			for _, t := range timers {
				out.Timers = append(out.Timers, types.SystemTimer{
					Unit: t.Unit, Activates: t.Activates, Next: usec(t.Next), Last: usec(t.Last),
				})
			}
		}
	}
	out.Users = users
	return out, nil
}

func usec(v int64) string {
	if v <= 0 {
		return ""
	}
	return time.UnixMicro(v).Format(time.RFC3339)
}

// validate checks the editable fields of a job.
func validate(r types.CronJobRequest) (types.CronJobRequest, error) {
	r.Schedule = strings.Join(strings.Fields(r.Schedule), " ")
	if _, err := cron.ParseSchedule(r.Schedule); err != nil {
		return r, invalid("schedule: %s", err.Error())
	}
	r.Command = strings.TrimSpace(r.Command)
	if r.Command == "" {
		return r, invalid("the command is empty")
	}
	if len(r.Command) > 1000 {
		return r, invalid("the command is longer than 1000 characters")
	}
	for _, c := range r.Command {
		if c < 0x20 || c == 0x7f {
			return r, invalid("the command must be a single line")
		}
	}
	// cron turns an unescaped % into a newline and feeds the rest to stdin,
	// which silently breaks commands like `date +%F`.
	for i := 0; i < len(r.Command); i++ {
		if r.Command[i] == '%' && (i == 0 || r.Command[i-1] != '\\') {
			return r, invalid("cron treats %% as a line break; write it as \\%% (for example date +\\%%F)")
		}
	}
	return r, nil
}

// splitID parses "<user>:<line>".
func splitID(id string) (string, int, error) {
	u, n, ok := strings.Cut(id, ":")
	line, err := strconv.Atoi(n)
	if !ok || err != nil || line < 0 || !validUser(u) {
		return "", 0, invalid("%q is not a job that can be edited here (only user crontab jobs can)", id)
	}
	return u, line, nil
}

// Save adds a job (ID empty) or replaces one, then installs the crontab.
func (s *Service) Save(ctx context.Context, r types.CronJobRequest) (types.SchedulerData, error) {
	r, err := validate(r)
	if err != nil {
		return types.SchedulerData{}, err
	}
	if !s.mu.TryLock() {
		return types.SchedulerData{}, ErrBusy
	}
	defer s.mu.Unlock()

	u, line := r.User, -1
	if r.ID != "" {
		if u, line, err = splitID(r.ID); err != nil {
			return types.SchedulerData{}, err
		}
		if r.User != "" && r.User != u {
			return types.SchedulerData{}, invalid("a job cannot move to another user; add it for %s and remove this one", r.User)
		}
	}
	if !validUser(u) || s.d.LookupUser(u) != nil {
		return types.SchedulerData{}, invalid("there is no user %q on the server", u)
	}
	text, err := s.readUser(ctx, u)
	if err != nil {
		return types.SchedulerData{}, err
	}
	newLine := cron.FormatJob(r.Schedule, r.Command, r.Enabled)
	lines := splitLines(text)
	if line < 0 {
		lines = append(lines, newLine)
	} else {
		if err := s.checkJob(text, r.Rev, lines, line, r.ID); err != nil {
			return types.SchedulerData{}, err
		}
		lines[line] = newLine
	}
	if err := s.install(ctx, u, text, lines); err != nil {
		data, _ := s.List(ctx)
		return data, err
	}
	return s.List(ctx)
}

// Delete removes one job line from a user crontab.
func (s *Service) Delete(ctx context.Context, id, wantRev string) (types.SchedulerData, error) {
	u, line, err := splitID(id)
	if err != nil {
		return types.SchedulerData{}, err
	}
	if !s.mu.TryLock() {
		return types.SchedulerData{}, ErrBusy
	}
	defer s.mu.Unlock()
	text, err := s.readUser(ctx, u)
	if err != nil {
		return types.SchedulerData{}, err
	}
	lines := splitLines(text)
	if err := s.checkJob(text, wantRev, lines, line, id); err != nil {
		return types.SchedulerData{}, err
	}
	lines = append(lines[:line], lines[line+1:]...)
	if err := s.install(ctx, u, text, lines); err != nil {
		data, _ := s.List(ctx)
		return data, err
	}
	return s.List(ctx)
}

// checkJob refuses an edit based on an old revision or aimed at a line that
// is not a job.
func (s *Service) checkJob(text, wantRev string, lines []string, line int, id string) error {
	if wantRev != rev(text) {
		return fmt.Errorf("%w: the crontab was changed since this page loaded it; reload and try again", ErrStale)
	}
	if line >= len(lines) || cron.ParseLine(lines[line], false).Kind != cron.Job {
		return fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return nil
}

// splitLines drops the final empty element a trailing newline leaves.
func splitLines(text string) []string {
	if text == "" {
		return []string{}
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

// install backs up the old text, then hands the new text to crontab.
func (s *Service) install(ctx context.Context, u, old string, lines []string) error {
	if s.d.BackupDir != "" {
		if err := os.MkdirAll(s.d.BackupDir, 0o700); err != nil {
			return fmt.Errorf("backup dir: %w", err)
		}
		if err := s.d.WriteFile(filepath.Join(s.d.BackupDir, u+".crontab.prev"), []byte(old)); err != nil {
			return fmt.Errorf("back up the crontab of %s: %w", u, err)
		}
	}
	text := strings.Join(lines, "\n") + "\n"
	out, err := s.d.RunInput(ctx, cron.InstallArgv(u), text)
	log.Printf("scheduler: crontab -u %s - -> err=%v out=%q", u, err, out)
	if err != nil {
		return fmt.Errorf("crontab refused the change: %s", firstLine(out, err))
	}
	return nil
}

func firstLine(out string, err error) string {
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	if err != nil {
		return err.Error()
	}
	return ""
}
