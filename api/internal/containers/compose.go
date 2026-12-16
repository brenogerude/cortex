// internal/containers/compose.go - what a deploy would do, asked of Compose
// itself: its reading of the files, and the hash it compares to tell a
// service that changed. Nothing is written where the stack lives.
package containers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"cortex/api/internal/types"
	"cortex/api/lib/docker"
	"cortex/api/lib/host"
)

// Host is what a deploy is checked against on this machine. A nil one is not
// checked.
type Host struct {
	// Listening lists the ports in use.
	Listening func() []host.Listener
	// Mounts lists the mount points there are, and those /etc/fstab names.
	Mounts func() (mounted, fstab []string)
	// Addresses lists this machine's own addresses.
	Addresses func() []netip.Addr
	// Links lists the addresses other machines reach this one at.
	Links func() []types.ServerAddress
	// Subvolume is the btrfs subvolume a folder is in; false: it is on
	// another filesystem, or on the system disk.
	Subvolume func(path string) (Subvolume, bool)
}

// model is the part of Compose's reading of a file that Cortex uses.
type model struct {
	Services map[string]composeService `json:"services"`
	Volumes  map[string]named          `json:"volumes"`
	Networks map[string]named          `json:"networks"`
	Configs  map[string]named          `json:"configs"`
	Secrets  map[string]named          `json:"secrets"`
}

// composeService is one service of it.
type composeService struct {
	Image       string             `json:"image"`
	Build       json.RawMessage    `json:"build"`
	Container   string             `json:"container_name"`
	Privileged  bool               `json:"privileged"`
	NetworkMode string             `json:"network_mode"`
	Pid         string             `json:"pid"`
	Environment map[string]*string `json:"environment"`
	Networks    map[string]any     `json:"networks"`
	Devices     []json.RawMessage  `json:"devices"`
	Gpus        json.RawMessage    `json:"gpus"`
	Runtime     string             `json:"runtime"`
	Ports       []port             `json:"ports"`
	Volumes     []struct {
		Type     string `json:"type"`
		Source   string `json:"source"`
		Target   string `json:"target"`
		ReadOnly bool   `json:"read_only"`
	} `json:"volumes"`
}

// port is one published port of a service.
type port struct {
	IP        string `json:"host_ip"`
	Published string `json:"published"`
	Target    int    `json:"target"`
	Proto     string `json:"protocol"`
}

// named is a volume, network, config or secret at the end of a file.
type named struct {
	Name     string `json:"name"`
	External bool   `json:"external"`
	File     string `json:"file"`
}

func (m model) env() map[string]string {
	out := map[string]string{}
	for n, s := range m.Services {
		for k, v := range s.Environment {
			if v != nil {
				out[n+"."+k] = *v
			}
		}
	}
	return out
}

// docker is the command line of one Docker CLI call. The environment is
// empty but for what the CLI needs: Compose would otherwise fill ${NAME} in a
// file from Cortex's own variables.
func (s *Service) docker(args ...string) []string {
	home, _ := os.UserHomeDir()
	argv := []string{"env", "-i", "PATH=" + os.Getenv("PATH"), "HOME=" + home}
	if _, err := os.Stat(filepath.Join(s.registryDir(), registryFile)); err == nil {
		argv = append(argv, "DOCKER_CONFIG="+s.registryDir())
	}
	return append(append(argv, "docker"), args...)
}

// compose is the command line of one Compose call on a stack.
func (s *Service) compose(stack, dir, file string, args ...string) []string {
	argv := s.docker("compose", "--ansi", "never", "--progress", "plain", "-p", stack)
	if file != "" {
		argv = append(argv, "--project-directory", dir, "-f", file)
	}
	return append(argv, args...)
}

// draft is what Compose made of a draft's files.
type draft struct {
	m     model
	hash  map[string]string // service -> hash
	notes []types.StackNote
}

// composeError is why Compose refuses a file.
type composeError struct {
	text string
	line int
}

func (e composeError) Error() string { return e.text }

var (
	// Compose names the place in one of these ways, by version.
	lineRe = regexp.MustCompile(`(?:\bat L\d+\.C\d+-L|\bat L|\bline )(\d+)`)
	// warnRe is one line of Compose's log on standard error.
	warnRe  = regexp.MustCompile(`^time="[^"]*" level=warning msg=(".*")$`)
	unsetRe = regexp.MustCompile(`^The "([^"]*)" variable is not set`)
)

// read has Compose read a draft. It works on a copy in a folder of its own;
// paths in the answer are then moved to where the stack lives, or every
// service with a relative folder would look changed.
func (s *Service) read(ctx context.Context, d types.StackDraft) (draft, error) {
	out := draft{hash: map[string]string{}}
	if err := os.MkdirAll(s.d.Dir, 0o700); err != nil {
		return out, err
	}
	base, err := filepath.EvalSymlinks(s.d.Dir)
	if err != nil {
		return out, err
	}
	tmp, err := os.MkdirTemp(base, "check-")
	if err != nil {
		return out, err
	}
	defer os.RemoveAll(tmp)
	if err := writeFiles(tmp, types.StackFiles{Compose: d.Compose, Env: d.Env}); err != nil {
		return out, err
	}
	// Relative folders outside the stack's own are not there to be found
	// beside the copy; Compose only writes their path.
	real := s.stackDir(d.Name)
	rest, said, err := s.d.Exec(ctx, s.compose(d.Name, tmp, filepath.Join(tmp, composeFile), "config", "--format", "json"))
	notes, why := splitWarnings(said)
	out.notes = notes
	if err != nil {
		if strings.TrimSpace(why) == "" {
			return out, err // it never ran
		}
		why = strings.TrimSpace(strings.ReplaceAll(why, tmp+"/", ""))
		e := composeError{text: why}
		if m := lineRe.FindStringSubmatch(why); m != nil {
			e.line, _ = strconv.Atoi(m[1])
		}
		return out, e
	}
	rest = strings.ReplaceAll(rest, tmp, real)
	if err := json.Unmarshal([]byte(rest), &out.m); err != nil {
		return out, fmt.Errorf("Compose's answer: %w", err)
	}
	if len(out.m.Services) == 0 {
		return out, composeError{text: "no service in this file"}
	}
	resolved := filepath.Join(tmp, "resolved.json")
	if err := os.WriteFile(resolved, []byte(rest), 0o600); err != nil {
		return out, err
	}
	text, said, err := s.d.Exec(ctx, s.compose(d.Name, tmp, resolved, "config", "--hash", "*"))
	if err != nil {
		return out, fmt.Errorf("Compose: %w: %s", err, strings.TrimSpace(said))
	}
	for _, l := range strings.Split(text, "\n") {
		if f := strings.Fields(l); len(f) == 2 {
			out.hash[f[0]] = f[1]
		}
	}
	return out, nil
}

// splitWarnings takes Compose's warnings, once each, out of what it printed.
func splitWarnings(text string) ([]types.StackNote, string) {
	var notes []types.StackNote
	var rest []string
	for _, l := range strings.Split(text, "\n") {
		m := warnRe.FindStringSubmatch(l)
		if m == nil {
			rest = append(rest, l)
			continue
		}
		msg, err := strconv.Unquote(m[1])
		if err != nil || strings.Contains(msg, "`version` is obsolete") {
			continue
		}
		if v := unsetRe.FindStringSubmatch(msg); v != nil {
			msg = fmt.Sprintf("The variable %s is not set, so it is empty. Write $$ for a plain $.", v[1])
		}
		if n := (types.StackNote{Text: msg}); !slices.Contains(notes, n) {
			notes = append(notes, n)
		}
	}
	return notes, strings.Join(rest, "\n")
}

// Check says what a deploy of d would do.
func (s *Service) Check(ctx context.Context, d types.StackDraft) (types.StackCheck, error) {
	c, _, err := s.check(ctx, d)
	return c, err
}

func (s *Service) check(ctx context.Context, d types.StackDraft) (types.StackCheck, draft, error) {
	out := types.StackCheck{Notes: []types.StackNote{}, Services: []types.StackService{}}
	if err := checkName(d.Name); err != nil {
		return out, draft{}, err
	}
	if err := s.readable(ctx); err != nil {
		return out, draft{}, err
	}
	dr, err := s.read(ctx, d)
	var refused composeError
	if errors.As(err, &refused) {
		out.Error, out.Line = refused.text, refused.line
		return out, dr, nil
	}
	if err != nil {
		return out, dr, err
	}
	raw, err := s.d.Client.Containers(ctx)
	if err != nil {
		return out, dr, err
	}
	all := s.Data(ctx).Containers
	out.Notes = append(out.Notes, dr.notes...)
	out.Services = changes(d.Name, dr, raw)
	out.Subvolumes = s.subvolumes(dr.m)
	for _, c := range all {
		gone := func(sv types.StackService) bool {
			return sv.Name == c.Service && (sv.Change == "recreate" || sv.Change == "remove")
		}
		if c.Stack != d.Name || !slices.ContainsFunc(out.Services, gone) {
			continue
		}
		out.Confirm = out.Confirm || c.Protected
		for _, o := range all {
			if o.NetworkOf == c.Name && o.Stack != d.Name {
				out.Notes = append(out.Notes, types.StackNote{Service: c.Service, Text: o.Name + " uses the network of " + c.Name + " and loses it: deploy it again after this."})
			}
		}
	}
	free := func(int, string) bool { return false }
	if d.Replaces != "" {
		i := slices.IndexFunc(all, func(c types.Container) bool { return c.ID == d.Replaces && c.Stack == "" })
		if i < 0 {
			return out, dr, ErrNotFound
		}
		old := all[i]
		// Putting the old one back clears the stack: it must be new.
		if len(ofStack(raw, d.Name)) > 0 {
			out.Notes = append(out.Notes, types.StackNote{Stop: true, Text: "A stack named " + d.Name + " runs already: pick another name."})
		}
		out.Confirm = out.Confirm || old.Protected
		out.Notes = append(out.Notes, types.StackNote{Text: old.Name + " is stopped and kept aside while this starts. It is removed once this runs, and put back if it does not."})
		// Its name and ports come free.
		all = slices.Delete(slices.Clone(all), i, i+1)
		free = func(port int, proto string) bool {
			return slices.ContainsFunc(old.Ports, func(p types.ContainerPort) bool { return p.Host == port && p.Proto == proto })
		}
	}
	out.Notes = append(out.Notes, s.hostNotes(d.Name, dr.m, all, free)...)
	slices.SortStableFunc(out.Notes, func(a, b types.StackNote) int {
		if a.Stop == b.Stop {
			return 0
		}
		if a.Stop {
			return -1
		}
		return 1
	})
	return out, dr, nil
}

// changes compares what Compose would run with what runs.
func changes(stack string, dr draft, raw []docker.Container) []types.StackService {
	now := map[string]string{}
	for _, c := range raw {
		if c.Labels[labelProject] != stack {
			continue
		}
		sv, h := c.Labels[labelService], c.Labels[labelHash]
		switch {
		case h != dr.hash[sv]:
			now[sv] = "recreate"
		case now[sv] != "":
		case c.State == "running" || c.State == "exited" && strings.HasPrefix(c.Status, "Exited (0)"):
			now[sv] = "same"
		default:
			now[sv] = "start"
		}
	}
	out := []types.StackService{}
	for _, n := range slices.Sorted(maps.Keys(dr.m.Services)) {
		sv := types.StackService{Name: n, Image: dr.m.Services[n].Image, Change: now[n]}
		if sv.Change == "" {
			sv.Change = "create"
		}
		// Compose replaces what uses the network of a replaced container.
		if of, ok := strings.CutPrefix(dr.m.Services[n].NetworkMode, "service:"); ok && sv.Change != "create" && now[of] == "recreate" {
			sv.Change = "recreate"
		}
		out = append(out, sv)
	}
	for _, n := range slices.Sorted(maps.Keys(now)) {
		if _, ok := dr.m.Services[n]; !ok {
			out = append(out, types.StackService{Name: n, Change: "remove"})
		}
	}
	return out
}

// hostNotes checks a stack against this machine: what would fail, what would
// land on the wrong disk, and what gives a container control of the server.
func (s *Service) hostNotes(stack string, m model, all []types.Container, free func(port int, proto string) bool) []types.StackNote {
	var out []types.StackNote
	for _, n := range slices.Sorted(maps.Keys(m.Services)) {
		sv := m.Services[n]
		add := func(stop bool, format string, a ...any) {
			note := types.StackNote{Stop: stop, Service: n, Text: fmt.Sprintf(format, a...)}
			if !slices.Contains(out, note) {
				out = append(out, note)
			}
		}
		if len(sv.Build) > 0 && string(sv.Build) != "null" {
			add(true, "builds its image from a folder. Cortex keeps only the Compose file and its variables: name a ready image instead.")
		}
		for _, c := range all {
			if sv.Container != "" && c.Name == sv.Container && (c.Stack != stack || c.Service != n) {
				add(true, "the name %s is taken by another container.", c.Name)
			}
		}
		if sv.Privileged {
			add(false, "runs privileged: it can do anything on this server.")
		}
		if sv.Pid == "host" {
			add(false, "sees and can signal every process of this server.")
		}
		if sv.NetworkMode == "host" {
			add(false, "uses the server's own network: every port it opens is open on the server.")
		}
		for _, v := range sv.Volumes {
			if v.Type == "bind" {
				s.bindNotes(stack, v.Source, v.ReadOnly, add)
			}
		}
		for _, p := range sv.Ports {
			first, last, ok := portRange(p.Published)
			if !ok {
				continue // Docker picks one
			}
			s.portNotes(stack, p.IP, p.Proto, first, last, all, free, add)
		}
	}
	return out
}

func (s *Service) bindNotes(stack, source string, readOnly bool, add func(bool, string, ...any)) {
	source = filepath.Clean(source)
	switch {
	case source == docker.Socket || source == "/run/docker.sock":
		add(false, "gets the Docker socket: it can control every container, and through them the server.")
		return
	case (source == "/" || source == "/etc" || strings.HasPrefix(source, "/etc/")) && !readOnly && source != "/etc/localtime" && source != "/etc/timezone":
		add(false, "can change the server's own files in %s.", source)
		return
	}
	if s.d.Host.Mounts != nil {
		if pool := unmounted(source, s.d.Host.Mounts); pool != "" {
			add(true, "keeps data in %s, which is not mounted: Docker would write to the system disk instead.", pool)
			return
		}
	}
	if source == s.stackDir(stack) || strings.HasPrefix(source, s.stackDir(stack)+"/") {
		add(false, "keeps data beside its Compose file, on the system disk (%s). A folder on a pool is safer.", source)
		return
	}
	if _, err := os.Stat(source); errors.Is(err, fs.ErrNotExist) {
		add(false, "%s does not exist: Docker makes an empty folder there.", source)
	}
}

// unmounted is the /mnt/<name> a path is in when that should hold a disk and
// does not: one /etc/fstab mounts, or one that is missing or empty. A plain
// folder with files in it is the user's choice.
func unmounted(path string, mounts func() (mounted, fstab []string)) string {
	f := strings.Split(path, "/")
	if len(f) < 3 || f[1] != "mnt" || f[2] == "" {
		return ""
	}
	root := "/mnt/" + f[2]
	in := func(list []string) bool {
		return slices.ContainsFunc(list, func(m string) bool {
			return m == root || strings.HasPrefix(path+"/", m+"/") && strings.HasPrefix(m, root+"/")
		})
	}
	mounted, fstab := mounts()
	if in(mounted) {
		return ""
	}
	if list, err := os.ReadDir(root); in(fstab) || errors.Is(err, fs.ErrNotExist) || err == nil && len(list) == 0 {
		return root
	}
	return ""
}

// portRange reads "8080" or "8000-8010".
func portRange(v string) (first, last int, ok bool) {
	a, b, span := strings.Cut(v, "-")
	if !span {
		b = a
	}
	first, err1 := strconv.Atoi(a)
	last, err2 := strconv.Atoi(b)
	return first, last, err1 == nil && err2 == nil && first > 0
}

func (s *Service) portNotes(stack, ip, proto string, first, last int, all []types.Container, free func(int, string) bool, add func(bool, string, ...any)) {
	addr, _ := netip.ParseAddr(ip)
	any := !addr.IsValid() || addr.IsUnspecified()
	if !any && s.d.Host.Addresses != nil && !addr.IsLoopback() && !slices.Contains(s.d.Host.Addresses(), addr) {
		add(false, "publishes on %s, which is not an address of this server.", ip)
	}
	if proto == "" {
		proto = "tcp"
	}
	mine := func(port int) bool {
		return slices.ContainsFunc(all, func(c types.Container) bool {
			return c.Stack == stack && slices.ContainsFunc(c.Ports, func(p types.ContainerPort) bool { return p.Host == port && p.Proto == proto })
		})
	}
	for port := first; port <= last; port++ {
		taken := false
		for _, c := range all {
			if c.Stack == stack {
				continue
			}
			for _, p := range c.Ports {
				other, _ := netip.ParseAddr(p.Address)
				if p.Host == port && p.Proto == proto && (any || p.Address == "" || other == addr) {
					add(false, "port %d/%s is published by %s.", port, proto, c.Name)
					taken = true
				}
			}
		}
		if taken || mine(port) || s.d.Host.Listening == nil {
			continue
		}
		if slices.ContainsFunc(s.d.Host.Listening(), func(l host.Listener) bool {
			return l.Port == port && l.Proto == proto && (any || l.Addr.IsUnspecified() || l.Addr == addr)
		}) && !free(port, proto) {
			add(false, "port %d/%s is in use on this server.", port, proto)
		}
	}
}
