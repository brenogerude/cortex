// internal/updates/updates.go - the Updates page: what apt can update on this
// machine, taking it, the services left running old files, and the system's
// own automatic updates (unattended-upgrades).
//
// Rules:
//   - A package or service is named only if this machine lists it now; the
//     rest of every command is fixed here.
//   - An update never removes a package the person did not see and accept.
//   - Nothing here restarts the machine. Automatic updates do, only when asked
//     to, at the chosen time.
//   - apt runs in a unit of its own (job.go): restarting Cortex, which its own
//     updates do, must not cut dpkg in half.
package updates

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/btrfs"
	"cortex/api/lib/privfs"
)

var (
	ErrInvalid = errors.New("invalid request")
	ErrBusy    = errors.New("an update job is already running")
)

type invalidError struct{ msg string }

func (e invalidError) Error() string { return e.msg }
func (e invalidError) Unwrap() error { return ErrInvalid }

func invalid(f string, a ...any) error { return invalidError{fmt.Sprintf(f, a...)} }

// Deps reach the host; New fills the real ones. Launch starts argv detached
// from this process, as root, with its output appended to log; Alive says
// whether it still runs.
type Deps struct {
	Run       func(ctx context.Context, argv []string) (string, error)
	ReadFile  func(path string) ([]byte, error)
	WriteFile func(path string, b []byte, mode os.FileMode) error
	Remove    func(path string) error
	Launch    func(ctx context.Context, log string, argv []string) error
	Alive     func(ctx context.Context) bool
	Now       func() time.Time
	Dir       string        // where the job keeps its files
	Poll      time.Duration // how often a job is read
}

type Service struct {
	d    Deps
	mu   sync.Mutex // one reading or change at a time
	last *types.UpdatesData

	jobMu sync.Mutex
	job   *types.UpdatesJob
	done  chan struct{}
}

func New(d Deps) *Service {
	if d.Run == nil {
		d.Run = btrfs.Run
	}
	if d.ReadFile == nil {
		d.ReadFile = os.ReadFile
	}
	if d.WriteFile == nil {
		d.WriteFile = privfs.WriteFileAtomic
	}
	if d.Remove == nil {
		d.Remove = privfs.Remove
	}
	if d.Launch == nil {
		d.Launch = launchUnit(d.Run)
	}
	if d.Alive == nil {
		d.Alive = unitAlive(d.Run)
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Poll == 0 {
		d.Poll = time.Second
	}
	if d.Dir == "" {
		d.Dir = "/var/lib/cortex/updates"
	}
	return &Service{d: d}
}

// Data reads the page. While a job runs the rest stays as it was before it:
// apt is in the middle of changing it.
func (s *Service) Data(ctx context.Context) (types.UpdatesData, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data(ctx)
}

func (s *Service) data(ctx context.Context) (types.UpdatesData, error) {
	job := s.currentJob()
	if job != nil && job.State == "running" && s.last != nil {
		d := *s.last
		d.Job = job
		return d, nil
	}
	d, err := s.read(ctx)
	if err != nil && job != nil && job.State == "running" {
		// Cortex came back in the middle of a job: show it, the rest later.
		return types.UpdatesData{Packages: []types.UpdatePackage{}, Kept: []types.KeptPackage{}, Services: []types.StaleService{},
			Restart: types.UpdatesRestart{Packages: []string{}}, Runs: []types.UpdateRun{}, Job: job}, nil
	}
	if err != nil {
		return types.UpdatesData{}, err
	}
	s.last = &d
	out := d
	out.Job = job
	return out, nil
}

// change runs f on a fresh reading and answers with another.
func (s *Service) change(ctx context.Context, f func(d types.UpdatesData) error) (types.UpdatesData, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx = context.WithoutCancel(ctx)
	d, err := s.data(ctx)
	if err != nil {
		return d, err
	}
	if d.Job != nil && d.Job.State == "running" {
		return d, ErrBusy
	}
	if err := f(d); err != nil {
		return d, err
	}
	return s.data(ctx)
}

// Check refreshes the package lists.
func (s *Service) Check(ctx context.Context) (types.UpdatesData, error) {
	return s.change(ctx, func(types.UpdatesData) error {
		return s.start(ctx, "check", nil, checkSh)
	})
}

// pick checks that every name is a package waiting for an update.
func pick(d types.UpdatesData, names []string) error {
	if len(names) == 0 {
		return invalid("choose at least one package")
	}
	for _, n := range names {
		if !slices.ContainsFunc(d.Packages, func(p types.UpdatePackage) bool { return p.Name == n }) {
			return invalid("%q has no update waiting", n)
		}
	}
	return nil
}

// Preview says what apt would do for these packages, others it needs
// included.
func (s *Service) Preview(ctx context.Context, r types.UpdatesRequest) (types.UpdatesPreview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.data(ctx)
	if err != nil {
		return types.UpdatesPreview{}, err
	}
	if d.Job != nil && d.Job.State == "running" {
		return types.UpdatesPreview{}, ErrBusy
	}
	if err := pick(d, r.Names); err != nil {
		return types.UpdatesPreview{}, err
	}
	return s.simulate(ctx, r.Names)
}

func (s *Service) simulate(ctx context.Context, names []string) (types.UpdatesPreview, error) {
	out, err := s.d.Run(ctx, append([]string{"env", "LC_ALL=C", "apt-get", "-s", "install", "--only-upgrade"}, names...))
	if err != nil {
		return types.UpdatesPreview{}, errors.New("apt cannot do this: " + aptError(out, err))
	}
	sim := parseSim(out)
	p := types.UpdatesPreview{Updated: []string{}, Added: sim.added, Removed: sim.removed}
	for _, u := range sim.packages {
		p.Updated = append(p.Updated, u.Name)
	}
	return p, nil
}

// Update takes the new version of the named packages.
func (s *Service) Update(ctx context.Context, r types.UpdatesRequest) (types.UpdatesData, error) {
	return s.change(ctx, func(d types.UpdatesData) error {
		if err := pick(d, r.Names); err != nil {
			return err
		}
		p, err := s.simulate(ctx, r.Names)
		if err != nil {
			return err
		}
		for _, n := range p.Removed {
			if !slices.Contains(r.Remove, n) {
				return invalid("this would also remove %s: look at the list again", strings.Join(p.Removed, ", "))
			}
		}
		sh := updateSh
		if len(p.Removed) == 0 {
			sh = updateKeepSh
		}
		return s.start(ctx, "update", r.Names, sh, r.Names...)
	})
}

// RestartServices restarts services that still run old files. Cortex itself
// goes last, so the rest is done by the time this process ends.
func (s *Service) RestartServices(ctx context.Context, r types.UpdatesRequest) (types.UpdatesData, error) {
	return s.change(ctx, func(d types.UpdatesData) error {
		if len(r.Names) == 0 {
			return invalid("choose at least one service")
		}
		for _, n := range r.Names {
			i := slices.IndexFunc(d.Services, func(x types.StaleService) bool { return x.Unit == n })
			if i < 0 {
				return invalid("%q is not waiting for a restart", n)
			}
			if k := d.Services[i].Restart; k != "safe" && k != "careful" {
				return invalid("%s cannot be restarted on its own", n)
			}
		}
		return s.startRestart(ctx, r.Names)
	})
}

func (s *Service) startRestart(ctx context.Context, units []string) error {
	units = slices.Clone(units)
	slices.SortStableFunc(units, func(a, b string) int { return cortexLast(a) - cortexLast(b) })
	return s.start(ctx, "restart", units, restartSh, units...)
}

func cortexLast(unit string) int {
	switch {
	case unit == "cortex-core.service":
		return 2
	case strings.HasPrefix(unit, "cortex-"):
		return 1
	}
	return 0
}

// Hold keeps a package at its version for every update, automatic included.
func (s *Service) Hold(ctx context.Context, r types.UpdatesHold) (types.UpdatesData, error) {
	return s.change(ctx, func(d types.UpdatesData) error {
		verb := "hold"
		if r.Held {
			if err := pick(d, []string{r.Name}); err != nil {
				return err
			}
		} else {
			verb = "unhold"
			if !slices.ContainsFunc(d.Kept, func(k types.KeptPackage) bool { return k.Name == r.Name && k.Reason == "held" }) {
				return invalid("%q is not held", r.Name)
			}
		}
		if o, err := s.d.Run(ctx, []string{"apt-mark", verb, r.Name}); err != nil {
			return errors.New("apt-mark: " + aptError(o, err))
		}
		return nil
	})
}

var clockRe = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

// SetAuto turns the automatic updates on or off and sets how they work. The
// program that does them is installed when missing.
func (s *Service) SetAuto(ctx context.Context, a types.AutoSettings) (types.UpdatesData, error) {
	return s.change(ctx, func(d types.UpdatesData) error {
		if a.Scope != "security" && a.Scope != "system" && a.Scope != "all" {
			return invalid("choose what updates by itself")
		}
		if !clockRe.MatchString(a.At) || !clockRe.MatchString(a.RestartAt) {
			return invalid("a time is HH:MM, such as 04:00")
		}
		if err := s.writeAuto(ctx, a); err != nil {
			return err
		}
		if a.On && !d.Auto.Installed {
			// The page shows the last reading while the job runs.
			if v, err := s.readAuto(ctx); err == nil {
				s.last.Auto = v
			}
			return s.start(ctx, "setup", []string{autoPackage}, setupSh)
		}
		return nil
	})
}

func (s *Service) path(name string) string { return filepath.Join(s.d.Dir, name) }

// aptError is the line of apt's output that says what went wrong.
func aptError(out string, err error) string {
	var last string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l == "" {
			continue
		}
		if e, ok := strings.CutPrefix(l, "E: "); ok {
			return e
		}
		last = l
	}
	if last == "" {
		return err.Error()
	}
	return last
}
