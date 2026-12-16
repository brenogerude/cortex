// internal/containers/adopt.go - bringing what another tool deployed under
// Cortex. A proposal holds a stack's files, read from Portainer or from this
// server, or rebuilt from what runs. Taking one writes files and nothing
// else: no container is touched until the user deploys.
package containers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"

	"cortex/api/internal/types"
	"cortex/api/lib/docker"
	"cortex/api/lib/portainer"
)

const labelFiles = "com.docker.compose.project.config_files"

// ErrOwned: the stack's files are here already.
var ErrOwned = errors.New("Cortex already has this stack's files")

// Portainer reads every stack of a Portainer server. The token is used for
// this and forgotten.
func (s *Service) Portainer(ctx context.Context, l types.PortainerLogin) (types.StackProposals, error) {
	out := types.StackProposals{Stacks: []types.StackProposal{}}
	if err := s.readable(ctx); err != nil {
		return out, err
	}
	list, err := portainer.Stacks(ctx, l.URL, l.Token, l.Insecure)
	if err != nil {
		return out, err
	}
	raw, err := s.d.Client.Containers(ctx)
	if err != nil {
		return out, err
	}
	for _, st := range list {
		p := types.StackProposal{Name: projectName(st.Name), From: "portainer", Compose: st.Compose, Env: envText(st.Env), Notes: []types.StackNote{}}
		p.Owned = s.managed(p.Name)
		mine := ofStack(raw, p.Name)
		p.Here = len(mine) > 0
		switch {
		case st.Other:
			p.Notes = append(p.Notes, types.StackNote{Stop: true, Text: "Not a Compose stack: Cortex cannot run it."})
		case stackName.MatchString(p.Name):
			p.Compose, p.Notes = absolute(p.Compose, st.Dir, mine)
		default:
			p.Notes = append(p.Notes, types.StackNote{Stop: true, Text: "Compose does not take this name."})
		}
		out.Stacks = append(out.Stacks, p)
	}
	slices.SortFunc(out.Stacks, func(a, b types.StackProposal) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// projectName is the project Portainer makes of a stack's name.
func projectName(n string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return -1
	}, strings.ToLower(n))
}

func ofStack(raw []docker.Container, stack string) []docker.Container {
	return slices.DeleteFunc(slices.Clone(raw), func(c docker.Container) bool { return c.Labels[labelProject] != stack })
}

// envText writes variables as a .env file that reads back the same.
func envText(vars []portainer.Variable) string {
	var b strings.Builder
	for _, v := range vars {
		fmt.Fprintf(&b, "%s=%s\n", v.Name, envValue(v.Value))
	}
	return b.String()
}

var plainValue = regexp.MustCompile(`^[A-Za-z0-9_./:@%+,=-]*$`)

func envValue(v string) string {
	switch {
	case plainValue.MatchString(v):
		return v
	case !strings.ContainsAny(v, "'\n"):
		return "'" + v + "'"
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, "\n", `\n`).Replace(v) + `"`
}

// Adopt writes a proposal's files as the stack's own. Nothing is deployed.
func (s *Service) Adopt(ctx context.Context, d types.StackDraft, from string) error {
	if err := checkName(d.Name); err != nil {
		return err
	}
	if s.managed(d.Name) {
		return ErrOwned
	}
	if err := writeFiles(s.stackDir(d.Name), types.StackFiles{Compose: d.Compose, Env: d.Env}); err != nil {
		return err
	}
	s.note("adopt", "", d.Name, from, nil)
	s.reread()
	return nil
}

// Propose is the files a stack another tool deployed could have: the ones it
// came from when Cortex can read them, else rebuilt from its containers.
func (s *Service) Propose(ctx context.Context, stack string) (types.StackProposal, error) {
	if err := s.readable(ctx); err != nil {
		return types.StackProposal{}, err
	}
	raw, err := s.d.Client.Containers(ctx)
	if err != nil {
		return types.StackProposal{}, err
	}
	mine := ofStack(raw, stack)
	if len(mine) == 0 {
		return types.StackProposal{}, ErrNotFound
	}
	if p, ok := fromDisk(stack, mine); ok {
		return p, nil
	}
	return s.rebuild(ctx, stack, mine)
}

// ProposeOne is a stack for a container that is in none.
func (s *Service) ProposeOne(ctx context.Context, id string) (types.StackProposal, error) {
	if err := s.readable(ctx); err != nil {
		return types.StackProposal{}, err
	}
	raw, err := s.d.Client.Containers(ctx)
	if err != nil {
		return types.StackProposal{}, err
	}
	i := slices.IndexFunc(raw, func(c docker.Container) bool { return c.ID == id })
	if i < 0 {
		return types.StackProposal{}, ErrNotFound
	}
	return s.rebuild(ctx, strings.TrimLeft(projectName(name(raw[i])), "-_"), raw[i:i+1])
}

func fromDisk(stack string, mine []docker.Container) (types.StackProposal, bool) {
	file, dir := mine[0].Labels[labelFiles], mine[0].Labels[labelDir]
	if file == "" || dir == "" || strings.Contains(file, ",") {
		return types.StackProposal{}, false
	}
	if st, err := os.Stat(file); err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return types.StackProposal{}, false
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return types.StackProposal{}, false
	}
	env, _ := os.ReadFile(filepath.Join(dir, envFile))
	p := types.StackProposal{Name: stack, From: "files", Path: file, Env: string(env), Here: true}
	p.Compose, p.Notes = absolute(string(b), dir, mine)
	return p, true
}

// ---- relative folders --------------------------------------------------

// absolute writes the real folder in place of each one a Compose file names
// relative to itself: the one the running container has, else the one
// beside the file in dir. Only those words change.
func absolute(text, dir string, mine []docker.Container) (string, []types.StackNote) {
	notes := []types.StackNote{}
	f, err := parser.ParseBytes([]byte(text), 0)
	if err != nil || len(f.Docs) == 0 {
		return text, notes // the check says what is wrong, with its line
	}
	lines := strings.Split(text, "\n")
	note := func(service, format string, a ...any) {
		notes = append(notes, types.StackNote{Service: service, Text: fmt.Sprintf(format, a...)})
	}
	mounted := func(service, target string) string {
		for _, c := range mine {
			for _, m := range c.Mounts {
				if c.Labels[labelService] == service && m.Type == "bind" && filepath.Clean(m.Destination) == filepath.Clean(target) {
					return m.Source
				}
			}
		}
		return ""
	}
	relative := func(p string) bool {
		return p == "." || p == ".." || p == "~" || strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../") || strings.HasPrefix(p, "~/")
	}
	replace := func(service string, at ast.Node, source, target string) {
		to, why := mounted(service, target), "the folder it uses today"
		if to == "" && strings.HasPrefix(source, ".") && dir != "" {
			to, why = filepath.Join(dir, source), "where the old file would put it"
		}
		pos := at.GetToken().Position
		if to == "" || pos == nil || pos.Line > len(lines) {
			note(service, "%s is beside the old file: write its full path.", source)
			return
		}
		head, tail := "", lines[pos.Line-1]
		if pos.Column-1 < len(tail) {
			head, tail = tail[:pos.Column-1], tail[pos.Column-1:]
		}
		lines[pos.Line-1] = head + strings.Replace(tail, source, to, 1)
		note(service, "%s is now %s, %s.", source, to, why)
	}
	for n, sv := range fields(child(f.Docs[0].Body, "services")) {
		for _, v := range items(child(sv, "volumes")) {
			if str, ok := v.(*ast.StringNode); ok {
				if p := strings.SplitN(str.Value, ":", 3); len(p) > 1 && relative(p[0]) {
					replace(n, v, p[0], p[1])
				}
				continue
			}
			if src, ok := child(v, "source").(*ast.StringNode); ok && relative(src.Value) {
				target, _ := child(v, "target").(*ast.StringNode)
				if target != nil {
					replace(n, src, src.Value, target.Value)
				}
			}
		}
		list := items(child(sv, "env_file"))
		if one := child(sv, "env_file"); list == nil && one != nil {
			list = []ast.Node{one}
		}
		for _, e := range list {
			if str, ok := e.(*ast.StringNode); ok && !slices.Contains([]string{envFile, envAlias}, filepath.Clean(str.Value)) && !filepath.IsAbs(str.Value) {
				note(n, "reads its variables from %s, which stays behind: add them to .env and write env_file: .env.", str.Value)
			}
		}
	}
	for _, kind := range []string{"configs", "secrets"} {
		for n, c := range fields(child(f.Docs[0].Body, kind)) {
			if str, ok := child(c, "file").(*ast.StringNode); ok && relative(str.Value) && dir != "" {
				replace("", str, str.Value, n)
			}
		}
	}
	return strings.Join(lines, "\n"), notes
}

// fields walks a mapping's string keys.
func fields(n ast.Node) func(yield func(string, ast.Node) bool) {
	return func(yield func(string, ast.Node) bool) {
		var list []*ast.MappingValueNode
		switch m := n.(type) {
		case *ast.MappingNode:
			list = m.Values
		case *ast.MappingValueNode:
			list = []*ast.MappingValueNode{m}
		}
		for _, v := range list {
			val := v.Value
			if a, ok := val.(*ast.AnchorNode); ok {
				val = a.Value
			}
			if !yield(strings.Trim(v.Key.String(), `"'`), val) {
				return
			}
		}
	}
}

func child(n ast.Node, key string) ast.Node {
	for k, v := range fields(n) {
		if k == key {
			return v
		}
	}
	return nil
}

func items(n ast.Node) []ast.Node {
	if s, ok := n.(*ast.SequenceNode); ok {
		return s.Values
	}
	return nil
}

// ---- a file rebuilt from what runs --------------------------------------

// made is what of a container's record says how it was made.
type made struct {
	Name   string
	Image  string // its id
	Config struct {
		Image, User, WorkingDir string
		Env, Cmd, Entrypoint    []string
		Labels                  map[string]string
		Tty, OpenStdin          bool
		Healthcheck             *healthcheck
		StopSignal              string
	}
	HostConfig struct {
		NetworkMode, PidMode, IpcMode, Runtime string
		Privileged, ReadonlyRootfs             bool
		Init                                   *bool
		CapAdd, CapDrop, SecurityOpt, GroupAdd []string
		Dns, ExtraHosts                        []string
		Sysctls, Tmpfs                         map[string]string
		Memory, NanoCpus, ShmSize, PidsLimit   int64
		RestartPolicy                          struct {
			Name              string
			MaximumRetryCount int
		}
		Devices        []struct{ PathOnHost, PathInContainer, CgroupPermissions string }
		PortBindings   map[string][]struct{ HostIp, HostPort string }
		DeviceRequests []json.RawMessage
	}
	Mounts          []docker.Mount
	NetworkSettings struct {
		Networks map[string]struct {
			IPAMConfig *struct{ IPv4Address string }
		}
	}
}

type healthcheck struct {
	Test                           []string
	Interval, Timeout, StartPeriod time.Duration
	Retries                        int
}

var (
	anonymous = regexp.MustCompile(`^[0-9a-f]{64}$`)
	notInName = regexp.MustCompile(`[^A-Z0-9]+`)
)

// rebuild writes the Compose file that makes these containers again: what
// differs from their images, with secrets moved to .env.
func (s *Service) rebuild(ctx context.Context, stack string, list []docker.Container) (types.StackProposal, error) {
	p := types.StackProposal{Name: stack, From: "containers", Here: true, Notes: []types.StackNote{}}
	vars := map[string]string{}
	services, networks, volumes := yaml.MapSlice{}, map[string]any{}, map[string]any{}
	slices.SortFunc(list, func(a, b docker.Container) int {
		return strings.Compare(a.Labels[labelService]+name(a), b.Labels[labelService]+name(b))
	})
	for _, c := range list {
		n := cmp.Or(c.Labels[labelService], strings.TrimLeft(projectName(name(c)), "-_"), "app")
		if slices.ContainsFunc(services, func(i yaml.MapItem) bool { return i.Key == n }) {
			continue // another copy of the same service
		}
		raw, err := s.d.Client.Inspect(ctx, c.ID)
		if err != nil {
			return p, err
		}
		var m, image made
		if err := json.Unmarshal(raw, &m); err != nil {
			return p, err
		}
		if b, err := s.d.Client.Image(ctx, m.Image); err == nil {
			_ = json.Unmarshal(b, &image)
		} else {
			p.Notes = append(p.Notes, types.StackNote{Service: n, Text: "Its image's own settings could not be read, so they are written out too."})
		}
		var r record
		_ = json.Unmarshal(raw, &r)
		services = append(services, yaml.MapItem{Key: n, Value: s.service(service{stack: stack, name: n, c: c, m: m, image: image, secrets: secretsOf(r)}, vars, networks, volumes)})
	}
	doc := yaml.MapSlice{{Key: "services", Value: services}}
	for _, part := range []struct {
		key string
		v   map[string]any
	}{{"networks", networks}, {"volumes", volumes}} {
		if len(part.v) > 0 {
			doc = append(doc, yaml.MapItem{Key: part.key, Value: part.v})
		}
	}
	b, err := yaml.MarshalWithOptions(doc, yaml.IndentSequence(true))
	if err != nil {
		return p, err
	}
	p.Compose = string(b)
	for _, k := range slices.Sorted(maps.Keys(vars)) {
		p.Env += k + "=" + envValue(vars[k]) + "\n"
	}
	return p, nil
}

type service struct {
	stack, name string
	c           docker.Container
	m, image    made
	secrets     []string
}

func (s *Service) service(sv service, vars map[string]string, networks, volumes map[string]any) yaml.MapSlice {
	out := yaml.MapSlice{}
	add := func(key string, v any) { out = append(out, yaml.MapItem{Key: key, Value: v}) }
	list := func(key string, v []string) {
		if len(v) > 0 {
			add(key, v)
		}
	}
	// A plain $ starts a variable in a Compose file.
	plain := func(v string) string { return strings.ReplaceAll(v, "$", "$$") }
	prefix := strings.Trim(notInName.ReplaceAllString(strings.ToUpper(sv.name), "_"), "_")
	keep := func(want, v string) string {
		if old, ok := vars[want]; ok && old != v {
			want = prefix + "_" + want
		}
		vars[want] = v
		return "${" + want + "}"
	}
	m, h, img := sv.m, sv.m.HostConfig, sv.image.Config

	add("image", m.Config.Image)
	if own := name(sv.c); sv.c.Labels[labelProject] == "" || !strings.HasPrefix(own, sv.stack+"-"+sv.name+"-") {
		add("container_name", own)
	}
	args := func(key string, v, def []string) {
		if len(v) == 0 || slices.Equal(v, def) {
			return
		}
		hidden := slices.Clone(v)
		for i := range hidden {
			hidden[i] = plain(hidden[i])
			for n, secret := range sv.secrets {
				if strings.Contains(v[i], secret) {
					want := prefix + "_SECRET"
					if n > 0 {
						want += strconv.Itoa(n + 1)
					}
					a, b, _ := strings.Cut(v[i], secret)
					hidden[i] = plain(a) + keep(want, secret) + plain(b)
					break
				}
			}
		}
		add(key, hidden)
	}
	args("entrypoint", m.Config.Entrypoint, img.Entrypoint)
	if !slices.Equal(m.Config.Cmd, img.Cmd) || !slices.Equal(m.Config.Entrypoint, img.Entrypoint) {
		args("command", m.Config.Cmd, nil)
	}
	if m.Config.User != img.User {
		add("user", m.Config.User)
	}
	if m.Config.WorkingDir != img.WorkingDir {
		add("working_dir", m.Config.WorkingDir)
	}
	env := yaml.MapSlice{}
	for _, e := range m.Config.Env {
		k, v, _ := strings.Cut(e, "=")
		switch {
		case slices.Contains(img.Env, e):
		case isSecret(k, v):
			env = append(env, yaml.MapItem{Key: k, Value: keep(k, v)})
		default:
			env = append(env, yaml.MapItem{Key: k, Value: plain(v)})
		}
	}
	if len(env) > 0 {
		add("environment", env)
	}
	if v := h.RestartPolicy; v.Name == "on-failure" && v.MaximumRetryCount > 0 {
		add("restart", fmt.Sprintf("on-failure:%d", v.MaximumRetryCount))
	} else if v.Name != "" && v.Name != "no" {
		add("restart", v.Name)
	}

	switch mode, of, _ := strings.Cut(h.NetworkMode, ":"); mode {
	case "host", "none":
		add("network_mode", mode)
	case "container":
		add("network_mode", s.networkOf(sv, of))
	default:
		nets := map[string]any{}
		for n, e := range m.NetworkSettings.Networks {
			key := strings.TrimPrefix(n, sv.stack+"_")
			switch {
			case n == "bridge" || n == sv.stack+"_default":
				key = "default"
			case key != n && sv.c.Labels[labelProject] != "":
				networks[key] = map[string]any{}
			default:
				networks[key] = map[string]any{"external": true}
			}
			nets[key] = map[string]any{}
			if e.IPAMConfig != nil && e.IPAMConfig.IPv4Address != "" {
				nets[key] = map[string]any{"ipv4_address": e.IPAMConfig.IPv4Address}
			}
		}
		if _, only := nets["default"]; len(nets) > 1 || len(nets) == 1 && !only {
			add("networks", nets)
		}
	}
	ports := []string{}
	for _, port := range slices.Sorted(maps.Keys(h.PortBindings)) {
		in, proto, _ := strings.Cut(port, "/")
		if proto != "" && proto != "tcp" {
			in += "/" + proto
		}
		for _, b := range h.PortBindings[port] {
			at := b.HostPort + ":" + in
			if b.HostPort == "" {
				at = in
			}
			if b.HostIp != "" && b.HostIp != "0.0.0.0" && b.HostIp != "::" {
				ip := b.HostIp
				if strings.Contains(ip, ":") {
					ip = "[" + ip + "]"
				}
				at = ip + ":" + cmp.Or(b.HostPort, "") + ":" + in
			}
			if !slices.Contains(ports, at) {
				ports = append(ports, at)
			}
		}
	}
	list("ports", ports)

	var mounts []any
	for _, v := range slices.SortedFunc(slices.Values(m.Mounts), func(a, b docker.Mount) int { return strings.Compare(a.Destination, b.Destination) }) {
		source := v.Source
		switch v.Type {
		case "bind":
		case "volume":
			source = strings.TrimPrefix(v.Name, sv.stack+"_")
			switch {
			case anonymous.MatchString(v.Name):
				source = fmt.Sprintf("%s_data%d", sv.name, len(volumes)+1)
				volumes[source] = map[string]any{"external": true, "name": v.Name}
			case source != v.Name && sv.c.Labels[labelProject] != "":
				volumes[source] = map[string]any{}
			default:
				source = v.Name
				volumes[source] = map[string]any{"external": true}
			}
		default:
			continue
		}
		at := plain(source) + ":" + plain(v.Destination)
		if !v.RW {
			at += ":ro"
		}
		mounts = append(mounts, at)
	}
	if len(mounts) > 0 {
		add("volumes", mounts)
	}
	tmpfs := []string{}
	for _, k := range slices.Sorted(maps.Keys(h.Tmpfs)) {
		tmpfs = append(tmpfs, strings.TrimSuffix(k+":"+h.Tmpfs[k], ":"))
	}
	list("tmpfs", tmpfs)
	devices := []string{}
	for _, d := range h.Devices {
		devices = append(devices, strings.TrimSuffix(d.PathOnHost+":"+d.PathInContainer+":"+d.CgroupPermissions, ":rwm"))
	}
	list("devices", devices)
	if len(h.DeviceRequests) > 0 {
		add("gpus", "all")
	}
	if h.Privileged {
		add("privileged", true)
	}
	list("cap_add", h.CapAdd)
	list("cap_drop", h.CapDrop)
	list("security_opt", h.SecurityOpt)
	list("group_add", h.GroupAdd)
	list("dns", h.Dns)
	list("extra_hosts", h.ExtraHosts)
	if len(h.Sysctls) > 0 {
		add("sysctls", h.Sysctls)
	}
	if h.PidMode == "host" {
		add("pid", "host")
	}
	if h.IpcMode == "host" {
		add("ipc", "host")
	}
	if h.ReadonlyRootfs {
		add("read_only", true)
	}
	if h.Init != nil && *h.Init {
		add("init", true)
	}
	if h.Runtime != "" && h.Runtime != "runc" {
		add("runtime", h.Runtime)
	}
	if h.Memory > 0 {
		add("mem_limit", h.Memory)
	}
	if h.NanoCpus > 0 {
		add("cpus", float64(h.NanoCpus)/1e9)
	}
	if h.PidsLimit > 0 {
		add("pids_limit", h.PidsLimit)
	}
	if h.ShmSize > 0 && h.ShmSize != 64<<20 {
		add("shm_size", h.ShmSize)
	}
	if m.Config.Tty {
		add("tty", true)
	}
	if m.Config.OpenStdin {
		add("stdin_open", true)
	}
	if m.Config.StopSignal != img.StopSignal && m.Config.StopSignal != "" {
		add("stop_signal", m.Config.StopSignal)
	}
	if v := m.Config.Healthcheck; v != nil && !sameCheck(v, img.Healthcheck) && len(v.Test) > 0 {
		test := make([]string, len(v.Test))
		for i := range v.Test {
			test[i] = plain(v.Test[i])
		}
		hc := yaml.MapSlice{{Key: "test", Value: test}}
		for _, d := range []struct {
			k string
			v time.Duration
		}{{"interval", v.Interval}, {"timeout", v.Timeout}, {"start_period", v.StartPeriod}} {
			if d.v > 0 {
				hc = append(hc, yaml.MapItem{Key: d.k, Value: d.v.String()})
			}
		}
		if v.Retries > 0 {
			hc = append(hc, yaml.MapItem{Key: "retries", Value: v.Retries})
		}
		add("healthcheck", hc)
	}
	labels := map[string]string{}
	for k, v := range m.Config.Labels {
		if img.Labels[k] != v && !strings.HasPrefix(k, "com.docker.compose.") && !strings.HasPrefix(k, "io.portainer.") {
			labels[k] = plain(v)
		}
	}
	if len(labels) > 0 {
		add("labels", labels)
	}
	if needs := depends(sv.c.Labels[labelDepends]); len(needs) > 0 {
		on := map[string]any{}
		for k, cond := range needs {
			on[k] = map[string]any{"condition": cmp.Or(cond, "service_started")}
		}
		add("depends_on", on)
	}
	return out
}

// networkOf names the container whose network is shared: a service of the
// same stack, or the container itself.
func (s *Service) networkOf(sv service, id string) string {
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	raw, _ := s.d.Client.Containers(ctx)
	for _, c := range raw {
		if c.ID != id {
			continue
		}
		if n := c.Labels[labelService]; n != "" && c.Labels[labelProject] == sv.stack {
			return "service:" + n
		}
		return "container:" + name(c)
	}
	return "container:" + id
}

func sameCheck(a, b *healthcheck) bool {
	return a != nil && b != nil && slices.Equal(a.Test, b.Test) && a.Interval == b.Interval && a.Timeout == b.Timeout && a.StartPeriod == b.StartPeriod && a.Retries == b.Retries
}
