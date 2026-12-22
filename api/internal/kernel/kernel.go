// internal/kernel/kernel.go - the Kernel page: options of drivers and flags
// of the kernel command line, kept across restarts and kernel updates.
//
// Rules:
//   - Cortex keeps the wanted state in <storage>/kernel.json and writes it to
//     files of its own (boot.go), so it holds without Cortex running.
//   - Where the boot loader can (GRUB), a change of flags gets one trial start.
//     A machine that does not come up returns without it at the next power
//     cycle; one that does asks for the flags to be kept.
//   - A change that cannot be applied is undone whole, and says why.
//   - Nothing here restarts the machine.
package kernel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"cortex/api/internal/types"
	"cortex/api/lib/btrfs"
	"cortex/api/lib/privfs"
)

var (
	ErrInvalid = errors.New("invalid request")
	ErrBusy    = errors.New("another change is being applied")
)

type invalidError struct{ msg string }

func (e invalidError) Error() string { return e.msg }
func (e invalidError) Unwrap() error { return ErrInvalid }

func invalid(f string, a ...any) error { return invalidError{fmt.Sprintf(f, a...)} }

// Deps reach the host; New fills the real ones. Root is put before every
// system path (tests and the dev loop).
type Deps struct {
	Run     func(ctx context.Context, argv []string) (string, error) // as root
	Root    string
	Storage string
}

type option struct {
	Driver string `json:"driver"`
	Name   string `json:"name"`
	Value  string `json:"value"`
	Boot   string `json:"boot"` // the start it was set in
}

// trial is a set of flags waiting for its one start, or in it.
type trial struct {
	ID    string   `json:"id"`
	Flags []string `json:"flags"`
	Boot  string   `json:"boot"` // the start it was asked in
	Ran   bool     `json:"ran"`  // it came up once
}

type state struct {
	Options []option `json:"options"`
	Flags   []string `json:"flags"`
	Trial   *trial   `json:"trial,omitempty"`
	// Written are the flags Cortex put in extlinux.conf, to take out again.
	Written []string `json:"written,omitempty"`
	// Image is the driver options the boot image was last made with.
	Image string `json:"image,omitempty"`
	// Gone was taken out in the start Left while in force: it stays so until
	// the restart. Flags, and options as driver.name.
	Gone []string `json:"gone,omitempty"`
	Left string   `json:"left,omitempty"`
}

type Service struct {
	d        Deps
	mu       sync.Mutex
	applying bool
	err      string
	wg       sync.WaitGroup
}

func New(d Deps) *Service {
	if d.Run == nil {
		d.Run = btrfs.Run
	}
	return &Service{d: d}
}

// Wait returns once no change is being applied.
func (s *Service) Wait() { s.wg.Wait() }

func (s *Service) at(path string) string { return filepath.Join(s.d.Root, path) }

func (s *Service) read(path string) string {
	b, _ := os.ReadFile(s.at(path))
	return strings.TrimSpace(string(b))
}

func (s *Service) exists(path string) bool {
	_, err := os.Stat(s.at(path))
	return err == nil
}

func (s *Service) stateFile() string { return filepath.Join(s.d.Storage, "kernel.json") }

func (s *Service) load() (state, error) {
	var st state
	b, err := os.ReadFile(s.stateFile())
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return st, fmt.Errorf("%s: %w", s.stateFile(), err)
	}
	return st, nil
}

func (s *Service) save(st state) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.d.Storage, 0o750); err != nil {
		return err
	}
	return privfs.WriteFileAtomic(s.stateFile(), b, 0o640)
}

const (
	cmdlinePath = "/proc/cmdline"
	bootIDPath  = "/proc/sys/kernel/random/boot_id"
	releasePath = "/proc/sys/kernel/osrelease"
	trialMark   = "cortex.trial="
	// trialPanic makes a kernel that panics in its trial start again by
	// itself, without the flags.
	trialPanic = "panic=20"
)

func (s *Service) cmdline() []string { return strings.Fields(s.read(cmdlinePath)) }

// gone is what was taken out in this start.
func (s *Service) gone(st state) []string {
	if st.Left != s.read(bootIDPath) {
		return nil
	}
	return st.Gone
}

// ours are the flags this page answers for.
func ours(st state) []string {
	out := slices.Clone(st.Flags)
	if st.Trial != nil {
		out = append(out, st.Trial.Flags...)
	}
	return out
}

// trialState is where a trial stands in this start of the machine.
func (s *Service) trialState(t *trial) string {
	switch {
	case slices.Contains(s.cmdline(), trialMark+t.ID):
		return "running"
	case s.read(bootIDPath) == t.Boot:
		return "waiting"
	case t.Ran:
		return "expired"
	}
	return "failed"
}

// Data reads the page.
func (s *Service) Data(ctx context.Context) (types.KernelData, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data(ctx)
}

func (s *Service) data(ctx context.Context) (types.KernelData, error) {
	st, err := s.load()
	if err != nil {
		return types.KernelData{}, err
	}
	boot := s.loader(ctx)
	d := types.KernelData{Kernel: s.read(releasePath), Boot: boot.kind, Trials: boot.trials, Options: []types.KernelOption{},
		Flags: []types.KernelFlag{}, Applying: s.applying, Error: s.err}
	line := s.cmdline()
	active, _ := s.d.Run(ctx, []string{"systemctl", "is-active", "cortex-networkd"})
	d.Router = strings.TrimSpace(active) == "active"
	gone := s.gone(st)
	d.Restart = len(gone) > 0

	for _, o := range st.Options {
		v := types.KernelOption{Driver: o.Driver, Name: o.Name, Value: o.Value}
		v.Live, v.State = s.optionState(ctx, o)
		d.Restart = d.Restart || v.State == "restart"
		d.Options = append(d.Options, v)
	}

	var next []string // the flags on trial
	if st.Trial != nil {
		d.Trial = &types.KernelTrial{State: s.trialState(st.Trial)}
		next = st.Trial.Flags
		d.Restart = d.Restart || d.Trial.State == "waiting"
	}
	pending := d.Trial != nil && (d.Trial.State == "waiting" || d.Trial.State == "running")
	for _, f := range st.Flags {
		v := types.KernelFlag{Flag: f, State: "active"}
		switch {
		case pending && !slices.Contains(next, f):
			v.State = "leaving"
		case !slices.Contains(line, f):
			v.State = "restart"
			d.Restart = true
		}
		d.Flags = append(d.Flags, v)
	}
	for _, f := range next {
		if slices.Contains(st.Flags, f) {
			continue
		}
		states := map[string]string{"waiting": "trial", "running": "trying", "failed": "failed", "expired": "failed"}
		d.Flags = append(d.Flags, types.KernelFlag{Flag: f, State: states[d.Trial.State]})
	}
	d.Elsewhere = s.elsewhere(line, ours(st), gone)
	return d, nil
}

// elsewhere lists what this page does not manage: the rest of the command
// line and the driver options of other files.
func (s *Service) elsewhere(line, ours, gone []string) []types.KernelElsewhere {
	out := []types.KernelElsewhere{}
	tried := slices.ContainsFunc(line, func(f string) bool { return strings.HasPrefix(f, trialMark) })
	for _, f := range line {
		k, _, _ := strings.Cut(f, "=")
		if slices.Contains(ours, f) || k == "BOOT_IMAGE" || k == "initrd" || strings.HasPrefix(f, trialMark) || (tried && f == trialPanic) {
			continue
		}
		where := "Boot loader"
		if isBridgeArg(k) {
			where = "Disks page"
		} else if slices.Contains(gone, f) {
			where = "Until the restart"
		}
		out = append(out, types.KernelElsewhere{Text: f, Where: where})
	}
	for _, dir := range []string{"/etc/modprobe.d", "/run/modprobe.d", "/usr/lib/modprobe.d"} {
		files, _ := filepath.Glob(s.at(dir + "/*.conf"))
		for _, f := range files {
			path := dir + "/" + filepath.Base(f)
			if path == modprobeFile {
				continue
			}
			for _, l := range strings.Split(s.read(path), "\n") {
				w := strings.Fields(l)
				if len(w) < 3 || w[0] != "options" {
					continue
				}
				// The system ships options for hardware this machine may not have.
				if s.exists(filepath.Join(sysModule, driverName(w[1]))) || !strings.HasPrefix(dir, "/usr/") {
					out = append(out, types.KernelElsewhere{Text: strings.Join(w[1:], " "), Where: path})
				}
			}
		}
	}
	return out
}

func isBridgeArg(key string) bool {
	return strings.ReplaceAll(key, "-", "_") == "usb_storage.quirks"
}

var (
	flagRe  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*(=[A-Za-z0-9_.,:/@+%=-]*)?$`)
	valueRe = regexp.MustCompile(`^[A-Za-z0-9_.,:/@+%=-]{1,200}$`)
	nameRe  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$`)
	// bootKeys decide what the machine starts, or stop it on the way.
	bootKeys = []string{"root", "rootfstype", "rootflags", "init", "rdinit", "initrd", "ro", "rw", "BOOT_IMAGE", "break", "single", "emergency",
		"rescue", "s", "S", "1", "2", "3", "4", "5", "systemd.unit", "rd.break", "noinitrd", "boot", "ip"}
)

// maxFlags keeps the whole set inside GRUB's 1 KiB environment block.
const maxFlags = 600

func checkFlag(f string) error {
	k, _, _ := strings.Cut(f, "=")
	switch {
	case !flagRe.MatchString(f):
		return invalid("write one flag, like name or name=value, without spaces or quotes")
	case slices.Contains(bootKeys, k):
		return invalid("%s decides how the machine starts, so it is not set here", k)
	case isBridgeArg(k):
		return invalid("the Disks page manages %s", k)
	case strings.HasPrefix(k, "cortex."):
		return invalid("Cortex uses that name itself")
	}
	return nil
}

// SetFlag adds or takes out one flag. With trials the change waits for its
// one start; without, it is written for good.
func (s *Service) SetFlag(ctx context.Context, r types.KernelFlagRequest) (types.KernelData, error) {
	return s.change(ctx, func(st *state) error {
		f := strings.TrimSpace(r.Flag)
		boot := s.loader(ctx)
		if boot.kind == "" {
			return invalid("Cortex cannot write this machine's boot loader")
		}
		now := slices.Clone(st.Flags)
		if st.Trial != nil {
			switch s.trialState(st.Trial) {
			case "running":
				return invalid("keep or drop the flags being tried first")
			case "waiting":
				now = slices.Clone(st.Trial.Flags)
			}
		}
		i := slices.Index(now, f)
		if r.Remove {
			if i < 0 {
				// The leftover of a trial that did not come up.
				if st.Trial != nil && slices.Contains(st.Trial.Flags, f) {
					st.Trial = nil
					return nil
				}
				return invalid("%s is not set here", f)
			}
			now = slices.Delete(now, i, i+1)
		} else {
			if err := checkFlag(f); err != nil {
				return err
			}
			if i >= 0 {
				return invalid("%s is already set", f)
			}
			if slices.Contains(s.cmdline(), f) && !slices.Contains(ours(*st), f) && !slices.Contains(s.gone(*st), f) {
				return invalid("%s is already set outside this page", f)
			}
			now = append(now, f)
			if len(strings.Join(now, " ")) > maxFlags {
				return invalid("that is more than fits on the command line")
			}
		}
		if !boot.trials {
			st.Flags = now
			return nil
		}
		st.Trial = nil
		if !sameSet(now, st.Flags) {
			st.Trial = &trial{ID: newID(), Flags: now, Boot: s.read(bootIDPath)}
		}
		return nil
	})
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

func newID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// EndTrial keeps the flags this start is trying, or drops the change.
func (s *Service) EndTrial(ctx context.Context, r types.KernelTrialRequest) (types.KernelData, error) {
	return s.change(ctx, func(st *state) error {
		if st.Trial == nil {
			return invalid("no flags are being tried")
		}
		now := s.trialState(st.Trial)
		if r.Keep {
			if now != "running" {
				return invalid("the machine has not started with these flags")
			}
			st.Flags = st.Trial.Flags
		}
		st.Trial = nil
		return nil
	})
}

// SetOption sets or takes out one option of a driver.
func (s *Service) SetOption(ctx context.Context, r types.KernelOptionRequest) (types.KernelData, error) {
	return s.change(ctx, func(st *state) error {
		driver := driverName(r.Driver)
		i := slices.IndexFunc(st.Options, func(o option) bool { return o.Driver == driver && o.Name == r.Name })
		if r.Remove {
			if i < 0 {
				return invalid("%s of %s is not set here", r.Name, r.Driver)
			}
			st.Options = slices.Delete(st.Options, i, i+1)
			return nil
		}
		if driver == "usb_storage" && r.Name == "quirks" {
			return invalid("the Disks page manages the quirks of usb-storage")
		}
		d, err := s.driver(ctx, r.Driver)
		if err != nil {
			return err
		}
		if d.Builtin {
			return invalid("%s is part of the kernel itself: set it as the boot flag %s.%s=%s", d.Name, d.Name, r.Name, r.Value)
		}
		p := slices.IndexFunc(d.Params, func(p types.KernelParam) bool { return p.Name == r.Name })
		if p < 0 {
			return invalid("%s has no option %q", d.Name, r.Name)
		}
		v := strings.TrimSpace(r.Value)
		if err := checkValue(d.Params[p].Type, v); err != nil {
			return err
		}
		o := option{Driver: driver, Name: r.Name, Value: v, Boot: s.read(bootIDPath)}
		if i >= 0 {
			st.Options[i] = o
		} else {
			st.Options = append(st.Options, o)
		}
		return nil
	})
}

func checkValue(kind, v string) error {
	if !valueRe.MatchString(v) {
		return invalid("write a value without spaces or quotes")
	}
	list := strings.HasPrefix(kind, "array of ")
	kind = strings.TrimPrefix(kind, "array of ")
	parts := []string{v}
	if list {
		parts = strings.Split(v, ",")
	}
	for _, p := range parts {
		switch kind {
		case "bool", "invbool":
			if _, ok := boolOf(p); !ok {
				return invalid("this option is on or off: write 1 or 0")
			}
		case "byte", "short", "ushort", "int", "uint", "long", "ulong", "hexint", "ullong":
			if _, ok := numberOf(p); !ok {
				return invalid("this option takes a number")
			}
		}
	}
	return nil
}

func boolOf(v string) (on, ok bool) {
	switch strings.ToLower(v) {
	case "1", "y", "yes", "on", "true", "t":
		return true, true
	case "0", "n", "no", "off", "false", "f":
		return false, true
	}
	return false, false
}

func numberOf(v string) (int64, bool) {
	n, err := strconv.ParseInt(v, 0, 64)
	if err != nil {
		u, uerr := strconv.ParseUint(v, 0, 64)
		return int64(u), uerr == nil
	}
	return n, true
}

// change works a new state out, answers at once and applies it behind: making
// the boot files takes a while. What fails is undone.
func (s *Service) change(ctx context.Context, f func(st *state) error) (types.KernelData, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.applying {
		d, _ := s.data(ctx)
		return d, ErrBusy
	}
	old, err := s.load()
	if err != nil {
		return types.KernelData{}, err
	}
	next := old
	next.Options, next.Flags = slices.Clone(old.Options), slices.Clone(old.Flags)
	if err := f(&next); err != nil {
		d, _ := s.data(ctx)
		return d, err
	}
	s.note(ctx, old, &next)
	s.applying, s.err = true, ""
	s.wg.Add(1)
	go s.finish(context.WithoutCancel(ctx), old, next)
	return s.data(ctx)
}

// note remembers what next no longer asks for and the machine still uses.
func (s *Service) note(ctx context.Context, old state, next *state) {
	gone, line := slices.Clone(s.gone(old)), s.cmdline()
	for _, f := range ours(old) {
		if slices.Contains(line, f) {
			gone = append(gone, f)
		}
	}
	for _, o := range old.Options {
		if _, now := s.optionState(ctx, o); now == "active" || now == "hidden" || now == "differs" {
			gone = append(gone, o.Driver+"."+o.Name)
		}
	}
	kept := ours(*next)
	for _, o := range next.Options {
		kept = append(kept, o.Driver+"."+o.Name)
	}
	slices.Sort(gone)
	next.Gone = slices.DeleteFunc(slices.Compact(gone), func(g string) bool { return slices.Contains(kept, g) })
	next.Left = s.read(bootIDPath)
}

func (s *Service) finish(ctx context.Context, old, next state) {
	defer s.wg.Done()
	// Whatever happens on the way, what may have been written is known.
	next.Written = union(old.Written, next.Flags)
	old.Written = next.Written
	err := s.save(old)
	if err == nil {
		err = s.apply(ctx, &next)
	}
	if err == nil {
		err = s.save(next)
	}
	if err != nil {
		log.Printf("kernel: %v", err)
		if renderOptions(old.Options) != renderOptions(next.Options) {
			old.Image = staleImage
		}
		back := s.apply(ctx, &old)
		if serr := s.save(old); back == nil {
			back = serr
		}
		if back != nil {
			log.Printf("kernel: undo: %v", back)
			err = fmt.Errorf("%w. Undoing it failed too: %w", err, back)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applying = false
	if err != nil {
		s.err = err.Error()
	}
}

func union(a, b []string) []string {
	out := slices.Clone(a)
	for _, x := range b {
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

// Resume puts the kept state back where it is missing (a fresh install, a
// change cut short), and notes a trial that came up.
func (s *Service) Resume() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := os.Stat(s.stateFile()); errors.Is(err, fs.ErrNotExist) {
		return
	}
	st, err := s.load()
	if err != nil {
		log.Printf("kernel: %v", err)
		return
	}
	if st.Trial != nil && s.trialState(st.Trial) == "running" {
		st.Trial.Ran = true
	}
	s.applying = true
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		err := s.save(st)
		if err == nil {
			err = s.apply(context.Background(), &st)
		}
		if err == nil {
			err = s.save(st)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.applying = false
		if err != nil {
			s.err = err.Error()
			log.Printf("kernel: %v", err)
		}
	}()
}
