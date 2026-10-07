// internal/services/services.go - the Services page: list systemd services,
// run start/stop/restart/enable/disable on one, register a new one and remove
// one that an administrator added. lib/systemd builds the commands; this
// package decides what is allowed.
//
// Safety rules:
//   - Cortex itself and the units that keep the box reachable (ssh, dbus,
//     networking, systemd's own daemons) can be started or enabled, never
//     stopped, restarted, disabled or removed from here.
//   - Only a regular unit file in /etc/systemd/system can be removed. Package
//     units (/usr/lib/systemd/system) are disabled instead, and snapd's units
//     belong to snapd. A removed unit file is copied to the backup dir first.
//   - One action runs at a time.
package services

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/privfs"
	"cortex/api/lib/systemd"
)

var (
	ErrInvalid   = errors.New("invalid request")
	ErrNotFound  = errors.New("service not found")
	ErrProtected = errors.New("service is protected")
	ErrConflict  = errors.New("service already exists")
	ErrBusy      = errors.New("another service action is running")
)

// InvalidError carries a message that is safe to show.
type InvalidError struct{ Msg string }

func (e InvalidError) Error() string { return e.Msg }
func (e InvalidError) Unwrap() error { return ErrInvalid }

func invalid(f string, a ...any) error { return InvalidError{Msg: fmt.Sprintf(f, a...)} }

// Deps is everything the service touches on the host.
type Deps struct {
	Run        func(ctx context.Context, argv []string) (string, error)
	ReadFile   func(path string) ([]byte, error)
	WriteFile  func(path string, data []byte) error // replaces path atomically
	Remove     func(path string) error
	Lstat      func(path string) (os.FileInfo, error)
	Stat       func(path string) (os.FileInfo, error)
	LookupUser func(name string) error
	UnitDir    string
	VendorDirs []string // package unit dirs, read for a description only
	BackupDir  string   // removed unit files are copied here first
	Self       string   // this server's own unit name, e.g. "cortex"
}

// Service implements the Services page.
type Service struct {
	d  Deps
	mu sync.Mutex
}

// New fills unset deps with the real host primitives.
func New(d Deps) *Service {
	if d.ReadFile == nil {
		d.ReadFile = os.ReadFile
	}
	if d.WriteFile == nil {
		d.WriteFile = writeAtomic
	}
	if d.Remove == nil {
		d.Remove = privfs.Remove
	}
	if d.Lstat == nil {
		d.Lstat = os.Lstat
	}
	if d.Stat == nil {
		d.Stat = os.Stat
	}
	if d.LookupUser == nil {
		d.LookupUser = func(name string) error { _, err := user.Lookup(name); return err }
	}
	if d.UnitDir == "" {
		d.UnitDir = systemd.UnitDir
	}
	if d.VendorDirs == nil {
		d.VendorDirs = []string{"/usr/lib/systemd/system", "/lib/systemd/system"}
	}
	if d.Self == "" {
		d.Self = "cortex-core"
	}
	return &Service{d: d}
}

// essential are the units whose stop would cut the server off or break it: remote
// access, the message bus, networking. Matched exactly, or as a prefix when
// the entry ends in '-' or '@'.
var essential = []string{
	"ssh", "sshd", "dbus", "dbus-broker", "polkit", "NetworkManager", "networking",
	"wpa_supplicant", "systemd-", "getty@", "serial-getty@", "user@", "user-runtime-dir@",
	"emergency", "rescue",
}

// protected says why a unit may not be stopped, restarted, disabled or
// removed, or "".
func (s *Service) protected(name string) string {
	if name == s.d.Self {
		return "it is Cortex itself"
	}
	for _, e := range essential {
		last := e[len(e)-1]
		if name == e || ((last == '-' || last == '@') && strings.HasPrefix(name, e)) {
			return "the server needs it to stay reachable and running"
		}
	}
	return ""
}

// List reads every service unit: the loaded ones with their state and every
// installed unit file with its boot state.
func (s *Service) List(ctx context.Context) (types.ServicesData, error) {
	out := types.ServicesData{Services: []types.SystemService{}, UnitDir: s.d.UnitDir}
	unitsOut, err := s.d.Run(ctx, systemd.ListUnitsArgv())
	if err != nil {
		return out, fmt.Errorf("systemctl list-units: %s", firstLine(unitsOut, err))
	}
	filesOut, err := s.d.Run(ctx, systemd.ListUnitFilesArgv())
	if err != nil {
		return out, fmt.Errorf("systemctl list-unit-files: %s", firstLine(filesOut, err))
	}
	units, err := systemd.ParseListUnits(unitsOut)
	if err != nil {
		return out, err
	}
	files, err := systemd.ParseUnitFiles(filesOut)
	if err != nil {
		return out, err
	}

	byName := map[string]*types.SystemService{}
	get := func(unit string) *types.SystemService {
		name := strings.TrimSuffix(unit, ".service")
		if sv, ok := byName[name]; ok {
			return sv
		}
		sv := &types.SystemService{Name: name, Active: "inactive", Sub: "dead", Load: "not loaded"}
		byName[name] = sv
		return sv
	}
	for _, f := range files {
		if !strings.HasSuffix(f.UnitFile, ".service") {
			continue
		}
		get(f.UnitFile).UnitFile = f.State
	}
	for _, u := range units {
		if !strings.HasSuffix(u.Unit, ".service") {
			continue
		}
		name := strings.TrimSuffix(u.Unit, ".service")
		// A unit some other unit merely mentions, with no file anywhere
		// (acct.service on a box without acct), is noise.
		if _, known := byName[name]; !known && u.Load == "not-found" {
			continue
		}
		sv := get(u.Unit)
		sv.Load, sv.Active, sv.Sub = u.Load, u.Active, u.Sub
		if u.Description != "" && u.Description != u.Unit {
			sv.Description = u.Description
		}
	}
	for name, sv := range byName {
		sv.Template = strings.HasSuffix(name, "@")
		sv.Protected = s.protected(name)
		if sv.UnitFile == "" {
			sv.UnitFile = "-"
		}
		path := filepath.Join(s.d.UnitDir, systemd.Unit(name))
		if fi, err := s.d.Lstat(path); err == nil && fi.Mode().IsRegular() {
			sv.Custom = true
			if b, err := s.d.ReadFile(path); err == nil {
				sv.Managed = strings.HasPrefix(string(b), systemd.ManagedMarker)
				if sv.Description == "" {
					sv.Description = systemd.Description(string(b))
				}
			}
		}
		// systemd only knows the description of a loaded unit; for an idle
		// disabled one, read it from the package's unit file.
		for _, dir := range s.d.VendorDirs {
			if sv.Description != "" {
				break
			}
			if b, err := s.d.ReadFile(filepath.Join(dir, systemd.Unit(name))); err == nil {
				sv.Description = systemd.Description(string(b))
			}
		}
		out.Services = append(out.Services, *sv)
	}
	sort.Slice(out.Services, func(i, j int) bool { return out.Services[i].Name < out.Services[j].Name })
	return out, nil
}

// find returns one unit from a fresh list.
func (s *Service) find(ctx context.Context, name string) (types.ServicesData, types.SystemService, error) {
	if !systemd.ValidName(name) {
		return types.ServicesData{}, types.SystemService{}, invalid("%q is not a valid service name", name)
	}
	data, err := s.List(ctx)
	if err != nil {
		return data, types.SystemService{}, err
	}
	for _, sv := range data.Services {
		if sv.Name == name {
			return data, sv, nil
		}
	}
	return data, types.SystemService{}, fmt.Errorf("%w: %s", ErrNotFound, name)
}

var actions = map[types.ServiceAction]bool{
	types.ServiceStart: true, types.ServiceStop: true, types.ServiceRestart: true,
	types.ServiceEnable: true, types.ServiceDisable: true,
}

// Action runs one systemctl verb on one unit and returns the new list.
func (s *Service) Action(ctx context.Context, name string, a types.ServiceAction) (types.ServicesData, error) {
	if !actions[a] {
		return types.ServicesData{}, invalid("action must be start, stop, restart, enable or disable")
	}
	if !s.mu.TryLock() {
		return types.ServicesData{}, ErrBusy
	}
	defer s.mu.Unlock()
	data, sv, err := s.find(ctx, name)
	if err != nil {
		return data, err
	}
	if sv.Template {
		return data, invalid("%s is a template; start an instance of it (name@instance) instead", sv.Name)
	}
	if why := sv.Protected; why != "" && (name == s.d.Self || (a != types.ServiceStart && a != types.ServiceEnable)) {
		return data, fmt.Errorf("%w: %s cannot be %s here: %s", ErrProtected, name, pastTense(a), why)
	}
	out, runErr := s.d.Run(ctx, systemd.ActionArgv(string(a), name))
	log.Printf("services: systemctl %s %s -> err=%v out=%q", a, name, runErr, out)
	after, err := s.List(ctx)
	if err != nil {
		return after, err
	}
	if runErr != nil {
		return after, fmt.Errorf("systemctl %s %s failed: %s", a, name, firstLine(out, runErr))
	}
	return after, nil
}

func pastTense(a types.ServiceAction) string {
	switch a {
	case types.ServiceStop:
		return "stopped"
	case types.ServiceRestart:
		return "restarted"
	case types.ServiceDisable:
		return "disabled"
	case types.ServiceStart:
		return "started"
	case types.ServiceEnable:
		return "enabled"
	}
	return string(a) + "ed"
}

// Detail reads one unit's status (with its latest log lines) and unit file.
func (s *Service) Detail(ctx context.Context, name string) (types.ServiceDetail, error) {
	if _, _, err := s.find(ctx, name); err != nil {
		return types.ServiceDetail{}, err
	}
	// status exits non-zero for an inactive or failed unit; its text is still
	// the answer.
	status, _ := s.d.Run(ctx, systemd.StatusArgv(name))
	unit, err := s.d.Run(ctx, systemd.CatArgv(name))
	if err != nil {
		unit = firstLine(unit, err)
	}
	return types.ServiceDetail{Name: name, Status: status, UnitText: unit}, nil
}

var restarts = map[string]bool{"no": true, "on-failure": true, "always": true}

// clean rejects control characters (a newline would start a new unit
// directive) and trims the value.
func clean(field, v string, max int) (string, error) {
	v = strings.TrimSpace(v)
	if len(v) > max {
		return "", invalid("%s is longer than %d characters", field, max)
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return "", invalid("%s must be a single line", field)
		}
	}
	return v, nil
}

// validate checks a new service and returns it normalized.
func (s *Service) validate(sp types.ServiceSpec) (types.ServiceSpec, error) {
	var err error
	sp.Name = strings.TrimSuffix(strings.TrimSpace(sp.Name), ".service")
	if !systemd.ValidName(sp.Name) || strings.Contains(sp.Name, "@") {
		return sp, invalid("name must be letters, digits, '.', '_', ':' or '-' (no '@' templates), up to 128 characters")
	}
	if s.protected(sp.Name) != "" || strings.HasPrefix(sp.Name, "snap.") {
		return sp, invalid("%s is a reserved name", sp.Name)
	}
	if sp.Description, err = clean("description", sp.Description, 200); err != nil {
		return sp, err
	}
	if sp.Description == "" {
		sp.Description = sp.Name
	}
	if sp.ExecStart, err = clean("command", sp.ExecStart, 1024); err != nil {
		return sp, err
	}
	bin, _, _ := strings.Cut(sp.ExecStart, " ")
	if !strings.HasPrefix(bin, "/") {
		return sp, invalid("the command must start with the program's absolute path, e.g. /usr/bin/python3 /opt/app/run.py")
	}
	if fi, err := s.d.Stat(bin); err != nil || fi.IsDir() || fi.Mode().Perm()&0o111 == 0 {
		return sp, invalid("%s is not an executable file on the server", bin)
	}
	if sp.WorkingDirectory, err = clean("working directory", sp.WorkingDirectory, 512); err != nil {
		return sp, err
	}
	if sp.WorkingDirectory != "" {
		if !strings.HasPrefix(sp.WorkingDirectory, "/") {
			return sp, invalid("the working directory must be an absolute path")
		}
		if fi, err := s.d.Stat(sp.WorkingDirectory); err != nil || !fi.IsDir() {
			return sp, invalid("%s is not a folder on the server", sp.WorkingDirectory)
		}
	}
	if sp.User, err = clean("user", sp.User, 32); err != nil {
		return sp, err
	}
	if sp.User != "" {
		if err := s.d.LookupUser(sp.User); err != nil {
			return sp, invalid("there is no user %q on the server", sp.User)
		}
	}
	if sp.Restart == "" {
		sp.Restart = "on-failure"
	}
	if !restarts[sp.Restart] {
		return sp, invalid("restart must be no, on-failure or always")
	}
	return sp, nil
}

// Create writes a new unit file, reloads systemd, then enables and starts it
// when asked. A unit name that exists anywhere (package or admin) is refused.
// If systemd cannot load the new file it is removed again.
func (s *Service) Create(ctx context.Context, sp types.ServiceSpec) (types.ServicesData, error) {
	sp, err := s.validate(sp)
	if err != nil {
		return types.ServicesData{}, err
	}
	if !s.mu.TryLock() {
		return types.ServicesData{}, ErrBusy
	}
	defer s.mu.Unlock()
	data, err := s.List(ctx)
	if err != nil {
		return data, err
	}
	for _, sv := range data.Services {
		if sv.Name == sp.Name {
			return data, fmt.Errorf("%w: %s.service is already installed", ErrConflict, sp.Name)
		}
	}
	path := filepath.Join(s.d.UnitDir, systemd.Unit(sp.Name))
	if _, err := s.d.Lstat(path); err == nil {
		return data, fmt.Errorf("%w: %s already exists", ErrConflict, path)
	}
	body := systemd.RenderUnit(systemd.UnitSpec{
		Description: sp.Description, ExecStart: sp.ExecStart, WorkingDirectory: sp.WorkingDirectory,
		User: sp.User, Restart: sp.Restart,
	})
	if err := s.d.WriteFile(path, []byte(body)); err != nil {
		return data, fmt.Errorf("write %s: %w", path, err)
	}
	log.Printf("services: wrote %s", path)
	if out, err := s.d.Run(ctx, systemd.DaemonReloadArgv()); err != nil {
		_ = s.d.Remove(path)
		after, _ := s.List(ctx)
		return after, fmt.Errorf("systemctl daemon-reload failed, %s was removed again: %s", path, firstLine(out, err))
	}
	var steps []string
	if sp.Enable {
		steps = append(steps, string(types.ServiceEnable))
	}
	if sp.Start {
		steps = append(steps, string(types.ServiceStart))
	}
	var failed error
	for _, verb := range steps {
		out, err := s.d.Run(ctx, systemd.ActionArgv(verb, sp.Name))
		log.Printf("services: systemctl %s %s -> err=%v out=%q", verb, sp.Name, err, out)
		if err != nil {
			failed = fmt.Errorf("%s.service was created, but systemctl %s failed: %s", sp.Name, verb, firstLine(out, err))
			break
		}
	}
	after, err := s.List(ctx)
	if err != nil {
		return after, err
	}
	return after, failed
}

// Delete stops and disables a unit, copies its file to the backup dir,
// removes it and reloads systemd. Only regular files in the unit dir qualify.
func (s *Service) Delete(ctx context.Context, name string) (types.ServicesData, error) {
	if !s.mu.TryLock() {
		return types.ServicesData{}, ErrBusy
	}
	defer s.mu.Unlock()
	data, sv, err := s.find(ctx, name)
	if err != nil {
		return data, err
	}
	if sv.Protected != "" {
		return data, fmt.Errorf("%w: %s cannot be removed here: %s", ErrProtected, name, sv.Protected)
	}
	if strings.HasPrefix(name, "snap.") {
		return data, fmt.Errorf("%w: %s belongs to snapd; remove the snap instead", ErrProtected, name)
	}
	if !sv.Custom {
		return data, invalid("%s comes from an installed package, so it can only be stopped and disabled here; uninstall the package to remove it", name)
	}
	path := filepath.Join(s.d.UnitDir, systemd.Unit(name))
	body, err := s.d.ReadFile(path)
	if err != nil {
		return data, fmt.Errorf("read %s: %w", path, err)
	}
	if s.d.BackupDir != "" {
		backup := filepath.Join(s.d.BackupDir, fmt.Sprintf("%s.%s", systemd.Unit(name), time.Now().UTC().Format("20060102-150405")))
		if err := os.MkdirAll(s.d.BackupDir, 0o700); err != nil {
			return data, fmt.Errorf("backup dir: %w", err)
		}
		if err := s.d.WriteFile(backup, body); err != nil {
			return data, fmt.Errorf("back up %s: %w", path, err)
		}
		log.Printf("services: backed up %s to %s", path, backup)
	}
	// stop and disable may fail for a unit that is already stopped or has no
	// [Install] section; neither blocks the removal.
	for _, verb := range []string{"stop", "disable"} {
		out, err := s.d.Run(ctx, systemd.ActionArgv(verb, name))
		log.Printf("services: systemctl %s %s -> err=%v out=%q", verb, name, err, out)
	}
	if err := s.d.Remove(path); err != nil {
		after, _ := s.List(ctx)
		return after, fmt.Errorf("remove %s: %w", path, err)
	}
	log.Printf("services: removed %s", path)
	if out, err := s.d.Run(ctx, systemd.DaemonReloadArgv()); err != nil {
		after, _ := s.List(ctx)
		return after, fmt.Errorf("%s was removed, but systemctl daemon-reload failed: %s", path, firstLine(out, err))
	}
	_, _ = s.d.Run(ctx, systemd.ResetFailedArgv(name))
	return s.List(ctx)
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

// writeAtomic replaces a unit file in one rename, so a crash never leaves a
// half-written unit; through sudo when Cortex is not root.
func writeAtomic(path string, data []byte) error {
	return privfs.WriteFileAtomic(path, data, 0o644)
}
