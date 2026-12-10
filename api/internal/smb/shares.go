// internal/smb/shares.go - the share sections of smb.conf: list them with the
// state of their paths, and create, edit, rename or delete one. Every write
// goes through apply (stage, testparm, backup, swap, reload), the same as a
// [global] edit, and touches only the share's own section.
package smb

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"cortex/api/internal/types"
	"cortex/api/lib/samba"
)

// shareKeys are the parameters the form edits. Every other line of a share
// is a custom parameter, kept as-is.
var shareKeys = map[string]bool{
	"path": true, "comment": true, "available": true, "browseable": true,
	"read only": true, "writeable": true, "guest ok": true, "valid users": true,
}

var (
	shareNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}\$?$`)
	userRe      = regexp.MustCompile(`^[@+&]?[A-Za-z0-9][A-Za-z0-9._-]{0,31}$`)
	paramKeyRe  = regexp.MustCompile(`^[a-z][a-z0-9 :_-]{0,63}$`)
	reserved    = map[string]bool{"global": true, "homes": true, "printers": true, "print$": true, "ipc$": true}
	// systemDirs may never be shared, nor anything below them.
	systemDirs = []string{"/etc", "/proc", "/sys", "/dev", "/boot", "/root", "/usr", "/bin", "/sbin", "/lib", "/run", "/var",
		"/home", "/opt", "/srv", "/tmp", "/srv/cortex"}
	// percentRe matches every %-substitution in a value; only %U (user) and
	// %G (group) are accepted, the rest expose server details or paths.
	percentRe = regexp.MustCompile(`%.?`)
)

// allowedParams are the custom keys (lower-cased, single-spaced) a share may
// carry. Anything else is refused: Samba has keys that run commands as root,
// load other files, change the user files are written as or open guest
// access, and a blocklist cannot keep up with them.
var allowedParams = map[string]bool{
	"comment": true, "browseable": true, "read only": true, "writable": true,
	"valid users": true, "invalid users": true, "read list": true, "write list": true,
	"create mask": true, "directory mask": true, "force create mode": true, "force directory mode": true,
	"hide dot files": true, "hide files": true, "veto files": true, "delete veto files": true,
	"inherit permissions": true, "inherit acls": true, "ea support": true,
	"case sensitive": true, "preserve case": true, "short preserve case": true,
	"oplocks": true, "level2 oplocks": true, "strict sync": true, "store dos attributes": true,
	"map archive": true, "map hidden": true, "map system": true,
	"fruit:metadata": true, "fruit:resource": true, "fruit:time machine": true, "fruit:time machine max size": true,
	"vfs objects": true,
}

// allowedVFS are the modules "vfs objects" may load: the ones macOS and
// Windows clients need (Time Machine, streams, ACLs, recycle bin, previous
// versions). Other modules can run programs or log file contents.
var allowedVFS = map[string]bool{
	"fruit": true, "streams_xattr": true, "catia": true, "acl_xattr": true,
	"recycle": true, "shadow_copy2": true,
}

func parseBool(v string, def bool) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "yes", "true", "1", "on":
		return true
	case "no", "false", "0", "off":
		return false
	}
	return def
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// splitUsers reads "valid users", which Samba separates by spaces or commas.
func splitUsers(v string) []string {
	out := []string{}
	for _, f := range strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' }) {
		out = append(out, f)
	}
	return out
}

// shareFrom maps a section to a Share using Samba's defaults for absent
// lines: available yes, browseable yes, read only yes, guest ok no.
func shareFrom(sec samba.Section) types.Share {
	sh := types.Share{Name: sec.Name, Enabled: true, ReadOnly: true, Browseable: true, ValidUsers: []string{}, Custom: []types.ShareParam{}}
	for _, p := range sec.Params {
		k := samba.Canonical(p.Key)
		switch k {
		case "path":
			sh.Path = p.Value
		case "comment":
			sh.Comment = p.Value
		case "available":
			sh.Enabled = parseBool(p.Value, true)
		case "browseable":
			sh.Browseable = parseBool(p.Value, true)
		case "read only":
			sh.ReadOnly = parseBool(p.Value, true)
		case "writeable":
			sh.ReadOnly = !parseBool(p.Value, false)
		case "guest ok":
			sh.GuestOK = parseBool(p.Value, false)
		case "valid users":
			sh.ValidUsers = splitUsers(p.Value)
		default:
			sh.Custom = append(sh.Custom, types.ShareParam{Key: p.Key, Value: p.Value})
		}
	}
	return sh
}

// params is the full set of lines a share should have. An absent key maps
// to "" so an existing line is removed.
func params(sh types.Share, existing []samba.Param) map[string]string {
	set := map[string]string{}
	for _, p := range existing {
		set[samba.Canonical(p.Key)] = ""
	}
	set["path"] = sh.Path
	set["comment"] = sh.Comment
	set["available"] = ""
	if !sh.Enabled {
		set["available"] = "no"
	}
	set["browseable"] = yesNo(sh.Browseable)
	set["read only"] = yesNo(sh.ReadOnly)
	set["writeable"] = ""
	set["guest ok"] = yesNo(sh.GuestOK)
	set["valid users"] = strings.Join(sh.ValidUsers, " ")
	for _, c := range sh.Custom {
		set[samba.Canonical(c.Key)] = c.Value
	}
	return set
}

// checkPath says why path cannot be shared, "" when it can.
func (s *Service) checkPath(p string) string {
	if !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return "must be an absolute path with no '..', '//' or trailing '/'"
	}
	if p == "/" {
		return "the root of the system disk cannot be shared"
	}
	real, err := s.d.EvalSymlinks(p)
	if err != nil {
		if os.IsNotExist(err) {
			return "does not exist"
		}
		return "cannot be read: " + err.Error()
	}
	for _, c := range []string{p, real} {
		for _, d := range systemDirs {
			if c == d || strings.HasPrefix(c, d+"/") {
				return "is a system directory (" + d + ")"
			}
		}
	}
	fi, err := s.d.Stat(real)
	if err != nil {
		return "cannot be read: " + err.Error()
	}
	if !fi.IsDir() {
		return "is not a directory"
	}
	return ""
}

// suggest finds a folder with the path's last name on a mounted root, for a
// share whose path went missing (a pool mounted somewhere new).
func (s *Service) suggest(p string, roots []string) string {
	base := filepath.Base(p)
	for _, r := range roots {
		c := filepath.Join(r, base)
		if c != p && s.checkPath(c) == "" {
			return c
		}
	}
	return ""
}

// validateShare checks everything the form sends. Values are written into
// smb.conf verbatim, so line breaks and control characters are refused.
func (s *Service) validateShare(sh types.Share) error {
	if !shareNameRe.MatchString(sh.Name) || reserved[strings.ToLower(sh.Name)] {
		return invalid("share name must be 1-63 letters, digits, '.', '_' or '-' (an optional trailing '$' hides it), and not global, homes, printers, print$ or ipc$")
	}
	if prob := s.checkPath(sh.Path); prob != "" {
		if prob != "does not exist" || !sh.CreateSubvolume {
			return invalid("path %s %s", sh.Path, prob)
		}
		// A new subvolume: its parent folder has to pass the same checks.
		if pp := s.checkPath(filepath.Dir(sh.Path)); pp != "" || filepath.Dir(sh.Path) == "/" {
			return invalid("cannot create %s as a subvolume: its parent folder %s %s", sh.Path, filepath.Dir(sh.Path), orText(pp, "is the system root"))
		}
	}
	if err := plainText("description", sh.Comment, 128); err != nil {
		return err
	}
	for _, u := range sh.ValidUsers {
		if !userRe.MatchString(u) {
			return invalid("%q is not a valid user or @group name", u)
		}
	}
	seen := map[string]bool{}
	for _, c := range sh.Custom {
		k := samba.Canonical(strings.Join(strings.Fields(strings.ToLower(c.Key)), " "))
		switch {
		case !paramKeyRe.MatchString(k):
			return invalid("%q is not a valid parameter name", c.Key)
		case shareKeys[k]:
			return invalid("%q has its own field; set it there", c.Key)
		case !allowedParams[k]:
			return invalid("parameter %q is not allowed", c.Key)
		case seen[k]:
			return invalid("%q is listed twice", c.Key)
		}
		seen[k] = true
		if err := plainText(c.Key, c.Value, 256); err != nil {
			return err
		}
		if c.Value == "" {
			return invalid("%q has no value", c.Key)
		}
		if k == "vfs objects" {
			for _, m := range strings.Fields(c.Value) {
				if !allowedVFS[m] {
					return invalid("vfs module %q is not allowed", m)
				}
			}
		}
		for _, m := range percentRe.FindAllString(c.Value, -1) {
			if m != "%U" && m != "%G" {
				return invalid("%q may use %% only as %%U or %%G", c.Key)
			}
		}
	}
	return nil
}

func plainText(field, v string, max int) error {
	if len(v) > max {
		return invalid("%s must be at most %d characters", field, max)
	}
	for _, r := range v {
		if r < 0x20 || r > 0x7e {
			return invalid("%s must be plain printable text on one line", field)
		}
	}
	return nil
}

// normalize trims what the form sends and lowercases custom keys.
func normalize(sh types.Share) types.Share {
	sh.Name = strings.TrimSpace(sh.Name)
	sh.Path = strings.TrimSpace(sh.Path)
	sh.Comment = strings.TrimSpace(sh.Comment)
	users := []string{}
	for _, u := range sh.ValidUsers {
		if u = strings.TrimSpace(u); u != "" {
			users = append(users, u)
		}
	}
	sh.ValidUsers = users
	custom := []types.ShareParam{}
	for _, c := range sh.Custom {
		k := strings.Join(strings.Fields(strings.ToLower(c.Key)), " ")
		if k == "" && strings.TrimSpace(c.Value) == "" {
			continue // an empty row in the form
		}
		custom = append(custom, types.ShareParam{Key: k, Value: strings.TrimSpace(c.Value)})
	}
	sh.Custom = custom
	return sh
}

// Shares lists every share in smb.conf with the state of its path.
func (s *Service) Shares(ctx context.Context) (types.SharesData, error) {
	out := types.SharesData{Shares: []types.Share{}, Roots: []string{}, Users: []string{}, ConfigPath: s.d.ConfPath}
	if s.d.Roots != nil {
		out.Roots = s.d.Roots(ctx)
	}
	if o, err := s.d.Run(ctx, []string{"pdbedit", "-L"}); err == nil {
		for _, l := range strings.Split(o, "\n") {
			if name, _, ok := strings.Cut(strings.TrimSpace(l), ":"); ok && name != "" {
				out.Users = append(out.Users, name)
			}
		}
		sort.Strings(out.Users)
	}
	b, err := s.d.ReadFile(s.d.ConfPath)
	if err != nil {
		out.Error = "could not read " + s.d.ConfPath + ": " + err.Error()
		return out, nil
	}
	for _, sec := range samba.Sections(string(b)) {
		if reserved[strings.ToLower(sec.Name)] {
			continue // [homes], [printers]: special sections, not folders
		}
		sh := shareFrom(sec)
		sh.PathProblem = s.checkPath(sh.Path)
		if sh.Path == "" {
			sh.PathProblem = "has no path"
		}
		sh.PathOK = sh.PathProblem == ""
		if !sh.PathOK && sh.Path != "" {
			sh.Suggested = s.suggest(sh.Path, out.Roots)
		}
		if sh.PathOK {
			sh.Subvolume, _ = s.d.IsSubvolume(sh.Path)
			sh.SnapshotPolicy = s.d.SnapshotPolicy(sh.Path)
		}
		out.Shares = append(out.Shares, sh)
	}
	return out, nil
}

// findSection returns the section named name (case-insensitive, as Samba
// matches share names).
func findSection(text, name string) (samba.Section, bool) {
	for _, sec := range samba.Sections(text) {
		if strings.EqualFold(sec.Name, name) {
			return sec, true
		}
	}
	return samba.Section{}, false
}

// SaveShare creates a share (old == "") or replaces share old with sh,
// renaming it when the name changed. Lines the form does not know are kept
// only if they are still listed in sh.Custom.
func (s *Service) SaveShare(ctx context.Context, old string, sh types.Share) (types.SharesData, error) {
	sh = normalize(sh)
	if err := s.validateShare(sh); err != nil {
		return types.SharesData{}, err
	}
	if !s.mu.TryLock() {
		return types.SharesData{}, ErrBusy
	}
	defer s.mu.Unlock()
	st, err := s.Status(ctx)
	if err != nil {
		return types.SharesData{}, err
	}
	if !st.Installed {
		return types.SharesData{}, ErrNotInstalled
	}
	b, err := s.d.ReadFile(s.d.ConfPath)
	if err != nil {
		return types.SharesData{}, err
	}
	cur := string(b)
	existing, found := findSection(cur, old)
	if old != "" && !found {
		return types.SharesData{}, fmt.Errorf("%w: share %s", ErrNotFound, old)
	}
	if clash, ok := findSection(cur, sh.Name); ok && (old == "" || !strings.EqualFold(clash.Name, old)) {
		return types.SharesData{}, invalid("a share named %s already exists", clash.Name)
	}
	if sh.CreateSubvolume && s.checkPath(sh.Path) == "does not exist" {
		// Made before smb.conf changes: a failed create leaves the config as it was.
		if out, err := s.d.Run(ctx, []string{"btrfs", "subvolume", "create", sh.Path}); err != nil {
			return types.SharesData{}, invalid("create subvolume %s: %s", sh.Path, orText(strings.TrimSpace(out), err.Error()))
		}
	}
	next := cur
	what := "add share [" + sh.Name + "]"
	if found {
		next = samba.SetParams(next, existing.Name, params(sh, existing.Params))
		if existing.Name != sh.Name {
			next = samba.RenameSection(next, existing.Name, sh.Name)
			what = "edit share [" + existing.Name + "] -> [" + sh.Name + "]"
		} else {
			what = "edit share [" + sh.Name + "]"
		}
	} else {
		next = samba.SetParams(next, sh.Name, params(sh, nil))
	}
	return s.finishShares(ctx, cur, next, what, st.Units)
}

// DeleteShare removes a share section. The folder and its files stay.
func (s *Service) DeleteShare(ctx context.Context, name string) (types.SharesData, error) {
	if !s.mu.TryLock() {
		return types.SharesData{}, ErrBusy
	}
	defer s.mu.Unlock()
	st, err := s.Status(ctx)
	if err != nil {
		return types.SharesData{}, err
	}
	if !st.Installed {
		return types.SharesData{}, ErrNotInstalled
	}
	b, err := s.d.ReadFile(s.d.ConfPath)
	if err != nil {
		return types.SharesData{}, err
	}
	sec, ok := findSection(string(b), name)
	if !ok || reserved[strings.ToLower(sec.Name)] {
		return types.SharesData{}, fmt.Errorf("%w: share %s", ErrNotFound, name)
	}
	next := samba.RemoveSection(string(b), sec.Name)
	return s.finishShares(ctx, string(b), next, "delete share ["+sec.Name+"]", st.Units)
}

func (s *Service) finishShares(ctx context.Context, cur, next, what string, units []types.SmbUnit) (types.SharesData, error) {
	if next == cur {
		return s.Shares(ctx)
	}
	err := s.apply(ctx, cur, next, what, units)
	out, lerr := s.Shares(ctx)
	if err != nil {
		return out, err
	}
	return out, lerr
}

// orText returns s, or alt when s is empty.
func orText(s, alt string) string {
	if s == "" {
		return alt
	}
	return s
}
