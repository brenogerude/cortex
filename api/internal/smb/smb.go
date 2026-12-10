// internal/smb/smb.go - the live Samba service: read smbd/nmbd state from
// systemd, edit the [global] settings of smb.conf, and start, stop, restart,
// enable or disable the daemons. Share sections are never written here.
//
// An edit is staged next to smb.conf, checked with testparm, the old file is
// kept as smb.conf.cortex.bak, and only then is smb.conf replaced and the
// running daemons told to reload it. One action runs at a time.
package smb

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"cortex/api/internal/types"
	"cortex/api/lib/privfs"
	"cortex/api/lib/samba"
)

var (
	ErrInvalid      = errors.New("invalid request")
	ErrBusy         = errors.New("another SMB action is running")
	ErrNotInstalled = errors.New("samba is not installed")
	ErrNotFound     = errors.New("not found")
)

// InvalidError carries a message that is safe to show.
type InvalidError struct{ Msg string }

func (e InvalidError) Error() string { return e.Msg }
func (e InvalidError) Unwrap() error { return ErrInvalid }

func invalid(f string, a ...any) error { return InvalidError{Msg: fmt.Sprintf(f, a...)} }

// Deps is everything the service touches on the host.
type Deps struct {
	Run       func(ctx context.Context, argv []string) (string, error)
	ReadFile  func(path string) ([]byte, error)
	WriteFile func(path string, data []byte) error // replaces path atomically
	Remove    func(path string) error
	Hostname  func() (string, error)
	ConfPath  string

	// Share paths: checked on the real filesystem (the process runs as root).
	Stat         func(path string) (os.FileInfo, error)
	EvalSymlinks func(path string) (string, error)
	Roots        func(ctx context.Context) []string // mounted pools/volumes, for suggestions

	// Subvolume facts for share paths: whether a path is a btrfs subvolume and
	// which snapshot policy, if any, covers exactly that path.
	IsSubvolume    func(path string) (bool, error)
	SnapshotPolicy func(path string) string
}

// Service implements the SMB tab.
type Service struct {
	d  Deps
	mu sync.Mutex
}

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
	if d.Hostname == nil {
		d.Hostname = os.Hostname
	}
	if d.Stat == nil {
		d.Stat = os.Stat
	}
	if d.EvalSymlinks == nil {
		d.EvalSymlinks = filepath.EvalSymlinks
	}
	if d.IsSubvolume == nil {
		d.IsSubvolume = func(string) (bool, error) { return false, nil }
	}
	if d.SnapshotPolicy == nil {
		d.SnapshotPolicy = func(string) string { return "" }
	}
	if d.ConfPath == "" {
		d.ConfPath = "/etc/samba/smb.conf"
	}
	return &Service{d: d}
}

// writeAtomic writes a sibling temp file, keeps the old file's mode, and
// renames it over path, so a crash never leaves half a smb.conf. Through
// sudo when Cortex is not root.
func writeAtomic(path string, data []byte) error {
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	return privfs.WriteFileAtomic(path, data, mode)
}

// Status reads systemd and smb.conf. A missing or unreadable smb.conf is
// reported in Error, not as a failure, so the daemons can still be managed.
func (s *Service) Status(ctx context.Context) (types.SmbStatus, error) {
	out := types.SmbStatus{Units: []types.SmbUnit{}, Shares: []string{}, ConfigPath: s.d.ConfPath}
	show, err := s.d.Run(ctx, samba.ShowArgv())
	if err != nil {
		return out, fmt.Errorf("systemctl show: %w", err)
	}
	for _, u := range samba.ParseShow(show) {
		out.Units = append(out.Units, types.SmbUnit{Name: u.Name, Load: u.Load, Active: u.Active, Sub: u.Sub, UnitFile: u.UnitFile, Since: u.Since})
		if u.Name == "smbd" {
			out.Installed = u.Load == "loaded"
			out.Running = u.Active == "active"
			out.Enabled = u.UnitFile == "enabled"
		}
	}
	out.Defaults = s.defaults(ctx)
	if !out.Installed {
		return out, nil
	}
	b, err := s.d.ReadFile(s.d.ConfPath)
	if err != nil {
		out.Error = "could not read " + s.d.ConfPath + ": " + err.Error()
		return out, nil
	}
	out.Global = fromConf(samba.Global(string(b)))
	out.Shares = samba.Shares(string(b))
	return out, nil
}

// defaults are Samba's values for an absent line. The NetBIOS name defaults
// to the host name, the server string to "Samba <version>".
func (s *Service) defaults(ctx context.Context) types.SmbGlobal {
	d := types.SmbGlobal{Workgroup: "WORKGROUP", ServerString: "Samba", MinProtocol: "SMB2_02", Encryption: "default"}
	if h, err := s.d.Hostname(); err == nil {
		h = strings.ToUpper(strings.SplitN(h, ".", 2)[0])
		if len(h) > 15 {
			h = h[:15]
		}
		d.NetbiosName = h
	}
	if v, err := s.d.Run(ctx, []string{"smbd", "-V"}); err == nil {
		d.ServerString = "Samba " + strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), "Version"))
	}
	return d
}

// fromConf maps parsed [global] lines to the fields the UI edits.
func fromConf(g map[string]string) types.SmbGlobal {
	return types.SmbGlobal{
		Workgroup:    g["workgroup"],
		NetbiosName:  g["netbios name"],
		ServerString: g["server string"],
		MinProtocol:  strings.ToUpper(g["server min protocol"]),
		Encryption:   strings.ToLower(g["server smb encrypt"]),
		GuestAccess:  guestOn(g["map to guest"]),
	}
}

// guestOn: any mapping other than never sends unknown users to guest.
func guestOn(v string) bool {
	v = strings.ToLower(strings.Join(strings.Fields(v), " "))
	return v != "" && v != "never"
}

var (
	netbiosRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,14}$`)
	minProtocols = map[string]bool{"": true, "SMB2": true, "SMB2_10": true, "SMB3": true, "SMB3_11": true}
	encryptions  = map[string]bool{"": true, "off": true, "if_required": true, "desired": true, "required": true}
)

// Validate checks every field. Values are written into smb.conf verbatim, so
// anything that could break a line (newline, control characters) is refused.
func Validate(g types.SmbGlobal) error {
	if g.Workgroup != "" && !netbiosRe.MatchString(g.Workgroup) {
		return invalid("workgroup must be 1-15 letters, digits, '.', '_' or '-', starting with a letter or digit")
	}
	if g.NetbiosName != "" && !netbiosRe.MatchString(g.NetbiosName) {
		return invalid("NetBIOS name must be 1-15 letters, digits, '.', '_' or '-', starting with a letter or digit")
	}
	if len(g.ServerString) > 64 {
		return invalid("server string must be at most 64 characters")
	}
	for _, r := range g.ServerString {
		if r < 0x20 || r > 0x7e {
			return invalid("server string must be plain printable text on one line")
		}
	}
	if g.ServerString != strings.TrimSpace(g.ServerString) {
		return invalid("server string must not start or end with a space")
	}
	if !minProtocols[g.MinProtocol] {
		return invalid("minimum protocol must be SMB2, SMB2_10, SMB3 or SMB3_11")
	}
	if !encryptions[g.Encryption] {
		return invalid("encryption must be off, if_required, desired or required")
	}
	return nil
}

// changes lists the smb.conf keys whose value differs between cur and want,
// so an unchanged field never rewrites its line (keeping, say, an alias
// spelling or "bad password" guest mapping the UI does not distinguish).
func changes(cur, want types.SmbGlobal) map[string]string {
	set := map[string]string{}
	if cur.Workgroup != want.Workgroup {
		set["workgroup"] = want.Workgroup
	}
	if cur.NetbiosName != want.NetbiosName {
		set["netbios name"] = want.NetbiosName
	}
	if cur.ServerString != want.ServerString {
		set["server string"] = want.ServerString
	}
	if !strings.EqualFold(cur.MinProtocol, want.MinProtocol) {
		set["server min protocol"] = want.MinProtocol
	}
	if !strings.EqualFold(cur.Encryption, want.Encryption) {
		set["server smb encrypt"] = want.Encryption
	}
	if cur.GuestAccess != want.GuestAccess {
		set["map to guest"] = ""
		if want.GuestAccess {
			set["map to guest"] = "bad user"
		}
	}
	return set
}

// SetGlobal writes the [global] settings that changed and has running daemons
// reload them. Clients stay connected.
func (s *Service) SetGlobal(ctx context.Context, want types.SmbGlobal) (types.SmbStatus, error) {
	if err := Validate(want); err != nil {
		return types.SmbStatus{}, err
	}
	if !s.mu.TryLock() {
		return types.SmbStatus{}, ErrBusy
	}
	defer s.mu.Unlock()

	st, err := s.Status(ctx)
	if err != nil {
		return st, err
	}
	if !st.Installed {
		return st, ErrNotInstalled
	}
	if st.Error != "" {
		return st, errors.New(st.Error)
	}
	cur, err := s.d.ReadFile(s.d.ConfPath)
	if err != nil {
		return st, err
	}
	set := changes(st.Global, want)
	if len(set) == 0 {
		return st, nil
	}
	next := samba.SetGlobal(string(cur), set)

	if err := s.apply(ctx, string(cur), next, fmt.Sprintf("[global] %v", set), st.Units); err != nil {
		after, serr := s.Status(ctx)
		if serr != nil {
			return after, serr
		}
		return after, err
	}
	return s.Status(ctx)
}

// errReload marks a write that landed but that a daemon did not pick up.
type errReload struct{ msg string }

func (e errReload) Error() string { return e.msg }

// apply replaces smb.conf with next: stage it beside the real file, have
// testparm check it, keep the current file as smb.conf.cortex.bak, swap,
// then have every running daemon reload. Callers hold s.mu.
func (s *Service) apply(ctx context.Context, cur, next, what string, units []types.SmbUnit) error {
	staged := s.d.ConfPath + ".cortex.new"
	if err := s.d.WriteFile(staged, []byte(next)); err != nil {
		return fmt.Errorf("stage smb.conf: %w", err)
	}
	defer s.d.Remove(staged)
	out, err := s.d.Run(ctx, samba.TestparmArgv(staged))
	if bad := samba.TestparmProblems(out); err != nil || len(bad) > 0 {
		log.Printf("smb: testparm rejected %s: err=%v out=%q", what, err, out)
		msg := strings.Join(bad, "; ")
		if msg == "" {
			msg = firstLine(out, err)
		}
		return invalid("testparm rejected the new smb.conf: %s", msg)
	}
	if err := s.d.WriteFile(s.d.ConfPath+".cortex.bak", []byte(cur)); err != nil {
		return fmt.Errorf("back up smb.conf: %w", err)
	}
	if err := s.d.WriteFile(s.d.ConfPath, []byte(next)); err != nil {
		return fmt.Errorf("write smb.conf: %w", err)
	}
	log.Printf("smb: smb.conf updated: %s (previous kept as %s.cortex.bak)", what, s.d.ConfPath)
	var reloadErr error
	for _, u := range units {
		if u.Active != "active" {
			continue
		}
		if o, err := s.d.Run(ctx, samba.ReloadArgv(u.Name)); err != nil {
			log.Printf("smb: reload %s: %v %q", u.Name, err, o)
			reloadErr = errReload{fmt.Sprintf("smb.conf was saved, but %s did not reload it (%s); restart it to apply", u.Name, firstLine(o, err))}
		}
	}
	return reloadErr
}

// verbs are the systemctl actions the UI may run on smbd and nmbd.
var verbs = map[string]bool{"start": true, "stop": true, "restart": true, "enable": true, "disable": true}

// Service runs one systemctl verb on one daemon and returns the new state.
// smbd serves the files; nmbd only answers NetBIOS name lookups, so each is
// started, stopped and enabled on its own.
func (s *Service) Service(ctx context.Context, r types.SmbServiceRequest) (types.SmbStatus, error) {
	if !samba.IsUnit(r.Unit) {
		return types.SmbStatus{}, invalid("unit must be smbd or nmbd")
	}
	if !verbs[r.Action] {
		return types.SmbStatus{}, invalid("action must be start, stop, restart, enable or disable")
	}
	if !s.mu.TryLock() {
		return types.SmbStatus{}, ErrBusy
	}
	defer s.mu.Unlock()
	st, err := s.Status(ctx)
	if err != nil {
		return st, err
	}
	if !unitLoaded(st, r.Unit) {
		return st, fmt.Errorf("%w: %s is not installed", ErrNotInstalled, r.Unit)
	}
	out, runErr := s.d.Run(ctx, samba.ActionArgv(r.Action, r.Unit))
	log.Printf("smb: systemctl %s %s -> err=%v out=%q", r.Action, r.Unit, runErr, out)
	after, err := s.Status(ctx)
	if err != nil {
		return after, err
	}
	if runErr != nil {
		return after, fmt.Errorf("systemctl %s %s failed: %s", r.Action, r.Unit, firstLine(out, runErr))
	}
	return after, nil
}

func unitLoaded(st types.SmbStatus, name string) bool {
	for _, u := range st.Units {
		if u.Name == name {
			return u.Load == "loaded"
		}
	}
	return false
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
	return "no output"
}
