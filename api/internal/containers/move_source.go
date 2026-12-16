// internal/containers/move_source.go - the machine a stack leaves: what it
// is made of, stopping it, and then removing it or starting it again.
package containers

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/docker"
)

// moving finds the containers what names, with the raw list.
func (s *Service) moving(ctx context.Context, w types.MoveWhat) ([]types.Container, []types.Container, []docker.Container, error) {
	if err := s.readable(ctx); err != nil {
		return nil, nil, nil, err
	}
	raw, err := s.d.Client.Containers(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	all := s.Data(ctx).Containers
	mine := slices.DeleteFunc(slices.Clone(all), func(c types.Container) bool {
		if w.Container != "" {
			return c.ID != w.Container || c.Stack != ""
		}
		return w.Stack == "" || c.Stack != w.Stack || w.Service != "" && c.Service != w.Service
	})
	if len(mine) == 0 {
		return nil, all, raw, ErrNotFound
	}
	return mine, all, raw, nil
}

// systemPath is a part of the server a container looks at: it is there on
// every machine and nothing of it is the container's own.
func systemPath(p string) bool {
	if slices.Contains([]string{"/", "/etc/localtime", "/etc/timezone", "/etc/machine-id", "/etc/os-release", "/etc/passwd", "/etc/group", "/var/run", "/var/lib/docker"}, p) {
		return true
	}
	return slices.ContainsFunc([]string{"/proc", "/sys", "/dev", "/run", "/var/run", "/lib/modules", "/usr/lib/modules"}, func(r string) bool { return within(p, r) })
}

// within reports whether p is dir or in it.
func within(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// filesFor is the Compose file and variables that make what w names again,
// with full paths and only what moves in it.
func (s *Service) filesFor(ctx context.Context, w types.MoveWhat) (types.StackProposal, error) {
	var p types.StackProposal
	var err error
	switch {
	case w.Container != "":
		return s.ProposeOne(ctx, w.Container)
	case s.managed(w.Stack):
		f, ferr := s.Files(w.Stack)
		p, err = types.StackProposal{Name: w.Stack, From: "cortex", Compose: f.Compose, Env: f.Env}, ferr
	default:
		p, err = s.Propose(ctx, w.Stack)
	}
	if err != nil || w.Service == "" {
		return p, err
	}
	text, notes, err := onlyService(p.Compose, w.Service)
	p.Compose, p.Notes = text, append(p.Notes, notes...)
	return p, err
}

// Look says what a move of w would take along.
func (s *Service) Look(ctx context.Context, w types.MoveWhat) (types.MoveSource, error) {
	out := types.MoveSource{Containers: []string{}, Mounts: []types.MoveMount{}, Ports: []types.MovePort{}, Addresses: []types.ServerAddress{}, Images: []types.MoveImage{}, Names: []string{}, Notes: []types.StackNote{}}
	mine, all, raw, err := s.moving(ctx, w)
	if err != nil {
		return out, err
	}
	p, err := s.filesFor(ctx, w)
	if err != nil {
		return out, err
	}
	dr, err := s.read(ctx, types.StackDraft{Name: p.Name, Compose: p.Compose, Env: p.Env})
	if err != nil {
		return out, fmt.Errorf("its Compose file: %w", err)
	}
	out.Name, out.From, out.Env = p.Name, p.From, p.Env
	out.Notes = append(out.Notes, p.Notes...)
	// A folder named relative to the file has its full path from here on:
	// the file goes to another place.
	beside := map[string]string{}
	for _, v := range dr.m.binds() {
		if within(v, s.stackDir(p.Name)) {
			beside[v] = v
		}
	}
	if out.Compose, err = withPaths(p.Compose, dr.m, beside); err != nil {
		return out, err
	}
	out.Hostname, _ = os.Hostname()
	if s.d.Host.Links != nil {
		out.Addresses = append(out.Addresses, s.d.Host.Links()...)
	}
	out.CanCopy = s.canCopy()
	add := func(stop bool, service, format string, a ...any) {
		out.Notes = append(out.Notes, types.StackNote{Stop: stop, Service: service, Text: fmt.Sprintf(format, a...)})
	}
	ids := map[string]bool{}
	for _, c := range mine {
		ids[c.ID] = true
	}
	digests := s.digests(ctx)
	for _, c := range mine {
		// It would be stopped here and started nowhere.
		if _, there := dr.m.Services[c.Service]; !there && w.Container == "" {
			add(true, c.Service, "runs here, and the stack's Compose file does not have it. Deploy that file here first, or put the service in it.")
		}
		out.Containers = append(out.Containers, c.Name)
		out.Names = append(out.Names, c.Name)
		out.Confirm = out.Confirm || c.Protected
		out.HostNetwork = out.HostNetwork || c.HostNetwork
		if c.State == "running" && c.Health == "unhealthy" || c.State != "running" && !(c.State == "exited" && c.ExitCode == 0) {
			out.Sick = append(out.Sick, cmp.Or(c.Service, slices.Sorted(maps.Keys(dr.m.Services))[0]))
		}
		if i := slices.IndexFunc(raw, func(r docker.Container) bool { return r.ID == c.ID }); i >= 0 {
			img := types.MoveImage{Ref: c.Image, Digest: digests[raw[i].ImageID]}
			if !slices.Contains(out.Images, img) {
				out.Images = append(out.Images, img)
			}
		}
		for _, o := range all {
			if o.NetworkOf == c.Name && !ids[o.ID] {
				add(true, "", "%s uses the network of %s: it would lose it. Move them together.", o.Name, c.Name)
			}
		}
		if c.NetworkOf != "" && !slices.ContainsFunc(mine, func(o types.Container) bool { return o.Name == c.NetworkOf }) {
			add(true, c.Service, "uses the network of %s, which does not move.", c.NetworkOf)
		}
		for _, m := range c.Mounts {
			if m.Kind == "volume" && !dr.m.mounts(c.Service, m.Target) {
				add(false, c.Service, "keeps %s in a volume without a name. It is not copied: name a volume for it in the Compose file first if it matters.", m.Target)
			}
		}
	}
	for _, n := range slices.Sorted(maps.Keys(dr.m.Networks)) {
		net := dr.m.Networks[n]
		for _, o := range all {
			if net.External && !ids[o.ID] && slices.ContainsFunc(o.Networks, func(e types.ContainerNetwork) bool { return e.Name == net.Name }) {
				add(false, "", "%s is on the network %s with it. They reach each other by name no longer: use the new machine's address.", o.Name, net.Name)
			}
		}
	}
	out.Ports = dr.m.ports()
	out.Mounts, err = s.mountsOf(ctx, dr.m, all, ids)
	return out, err
}

// digests is what the registry calls each image here, by image id.
func (s *Service) digests(ctx context.Context) map[string]string {
	out := map[string]string{}
	list, _ := s.d.Client.Images(ctx)
	for _, i := range list {
		for _, d := range i.Digests {
			if _, sum, ok := strings.Cut(d, "@"); ok {
				out[i.ID] = sum
			}
		}
	}
	return out
}

// binds lists every folder and file of the server the file names.
func (m model) binds() []string {
	var out []string
	for _, sv := range m.Services {
		for _, v := range sv.Volumes {
			if v.Type == "bind" {
				out = append(out, filepath.Clean(v.Source))
			}
		}
	}
	for _, list := range []map[string]named{m.Configs, m.Secrets} {
		for _, f := range list {
			if f.File != "" {
				out = append(out, filepath.Clean(f.File))
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// mounts reports whether the file says what is at target in service, or in
// its only service.
func (m model) mounts(service, target string) bool {
	for n, sv := range m.Services {
		if n != service && service != "" {
			continue
		}
		for _, v := range sv.Volumes {
			if filepath.Clean(v.Target) == filepath.Clean(target) && v.Source != "" {
				return true
			}
		}
	}
	return false
}

// ports lists the ports the file opens on the server, set to stay as they
// are. One Docker picks at random is not a choice.
func (m model) ports() []types.MovePort {
	out := []types.MovePort{}
	for _, n := range slices.Sorted(maps.Keys(m.Services)) {
		for _, p := range m.Services[n].Ports {
			if v := p.move(n); v.Published != "" && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
	}
	return out
}

func (p port) move(service string) types.MovePort {
	at := everywhere(p.IP)
	return types.MovePort{Service: service, Published: p.Published, Address: at, Target: p.Target, Proto: cmp.Or(p.Proto, "tcp"), To: p.Published, ToAddress: at}
}

// samePort reports whether a and b are the same line of a Compose file.
func samePort(a, b types.MovePort) bool {
	return a.Service == b.Service && a.Published == b.Published && a.Address == b.Address && a.Target == b.Target && a.Proto == b.Proto
}

// mountsOf lists each folder, file and volume of a file once.
func (s *Service) mountsOf(ctx context.Context, m model, all []types.Container, mine map[string]bool) ([]types.MoveMount, error) {
	byPath := map[string]*types.MoveMount{}
	at := func(path, service, target string, readOnly bool) *types.MoveMount {
		v := byPath[path]
		if v == nil {
			v = &types.MoveMount{Source: path, Services: []string{}, Targets: []string{}, ReadOnly: true}
			byPath[path] = v
		}
		if service != "" && !slices.Contains(v.Services, service) {
			v.Services = append(v.Services, service)
		}
		if target != "" && !slices.Contains(v.Targets, target) {
			v.Targets = append(v.Targets, target)
		}
		v.ReadOnly = v.ReadOnly && readOnly
		return v
	}
	volumes, err := s.d.Client.Volumes(ctx)
	if err != nil {
		return nil, err
	}
	for _, n := range slices.Sorted(maps.Keys(m.Services)) {
		for _, v := range m.Services[n].Volumes {
			switch {
			case v.Type == "bind":
				p := filepath.Clean(v.Source)
				at(p, n, v.Target, v.ReadOnly).System = systemPath(p)
			case v.Type == "volume" && v.Source != "":
				full := cmp.Or(m.Volumes[v.Source].Name, v.Source)
				i := slices.IndexFunc(volumes, func(o docker.Volume) bool { return o.Name == full })
				if i < 0 {
					o := at("volume:"+v.Source, n, v.Target, v.ReadOnly)
					o.Volume, o.Missing = v.Source, true
					continue
				}
				o := at(volumes[i].Path, n, v.Target, v.ReadOnly)
				o.Volume = v.Source
				if volumes[i].Driver != "local" || len(volumes[i].Options) > 0 {
					o.NoCopy = "The files are somewhere else (" + cmp.Or(volumes[i].Options["device"], volumes[i].Driver) + "): the new machine opens them from there."
				}
				o.Shared = sharing(all, mine, "volume", full)
			}
		}
	}
	for kind, list := range map[string]map[string]named{"config": m.Configs, "secret": m.Secrets} {
		for n, f := range list {
			if f.File != "" {
				at(filepath.Clean(f.File), "", kind+" "+n, true).File = true
			}
		}
	}
	out := []types.MoveMount{}
	for _, p := range slices.Sorted(maps.Keys(byPath)) {
		v := byPath[p]
		if v.Volume == "" && !v.System {
			got, err := s.look(ctx, []string{p})
			if err != nil {
				return nil, err
			}
			v.File, v.Missing = got[p].kind == "file", got[p].kind == "none"
			v.Shared = sharing(all, mine, "bind", p)
		}
		out = append(out, *v)
	}
	return out, nil
}

// sharing names the containers that stay and use the same folder or volume.
func sharing(all []types.Container, mine map[string]bool, kind, source string) []string {
	var out []string
	for _, c := range all {
		if !mine[c.ID] && slices.ContainsFunc(c.Mounts, func(m types.ContainerMount) bool {
			return m.Kind == kind && (m.Source == source || kind == "bind" && m.Source != "/" && (within(m.Source, source) || within(source, m.Source)))
		}) {
			out = append(out, c.Name)
		}
	}
	return out
}

// Pointers lists the containers here whose settings name one of the hosts
// with one of the ports.
func (s *Service) Pointers(ctx context.Context, l types.MoveLookup) (types.MovePointers, error) {
	out := types.MovePointers{Pointers: []types.MovePointer{}}
	raw, err := s.things(ctx)
	if err != nil {
		return out, err
	}
	var hosts, ports []string
	for _, h := range l.Hosts {
		if h != "" {
			hosts = append(hosts, regexp.QuoteMeta(h))
		}
	}
	for _, p := range l.Ports {
		ports = append(ports, fmt.Sprint(p))
	}
	if len(hosts) == 0 || len(ports) == 0 {
		return out, nil
	}
	names := regexp.MustCompile(`(?i)(^|[^A-Za-z0-9.-])(` + strings.Join(hosts, "|") + `):(` + strings.Join(ports, "|") + `)([^0-9]|$)`)
	host := regexp.MustCompile(`(?i)^(` + strings.Join(hosts, "|") + `)$`)
	for _, c := range raw {
		r, _, err := s.record(ctx, c.ID)
		if err != nil {
			continue
		}
		hit := func(where string) {
			v := types.MovePointer{Container: name(c), Where: where}
			if !slices.Contains(out.Pointers, v) {
				out.Pointers = append(out.Pointers, v)
			}
		}
		for _, e := range r.Config.Env {
			k, v, _ := strings.Cut(e, "=")
			if names.MatchString(v) || host.MatchString(v) {
				hit(k)
			}
		}
		if names.MatchString(strings.Join(append(append([]string{r.Path}, r.Args...), r.Config.Cmd...), " ")) {
			hit("command")
		}
	}
	return out, nil
}

// ---- leaving -------------------------------------------------------------

// Leave stops what moves and sees that a reboot does not start it again. It
// can be asked again when the answer was lost.
func (s *Service) Leave(ctx context.Context, m types.MoveStop, from string) error {
	if !moveID.MatchString(m.ID) {
		return errors.New("not a move")
	}
	mine, _, raw, err := s.moving(ctx, m.What)
	if err != nil {
		return err
	}
	old, again := s.moves().Out[m.ID]
	if !again {
		old = moveOut{What: m.What, To: m.To, Kept: map[string]keptOut{}, Clean: m.Clean}
		for _, c := range mine {
			if c.Protected && !m.Confirm {
				return fmt.Errorf("%w: %s is protected", ErrConfirm, c.Name)
			}
			r, _, err := s.record(ctx, c.ID)
			if err != nil {
				return err
			}
			p := r.HostConfig.RestartPolicy
			old.Kept[c.ID] = keptOut{Restart: cmp.Or(p.Name, "no"), Tries: p.MaximumRetryCount, Ran: c.State == "running" || c.State == "restarting" || c.State == "paused"}
		}
		if err := s.changeMoves(func(v *moves) { v.Out[m.ID] = old }); err != nil {
			return err
		}
	}
	ctx = context.WithoutCancel(ctx)
	for id := range old.Kept {
		if err := s.d.Client.SetRestart(ctx, id, "no", 0); err != nil {
			return err
		}
	}
	err = s.inOrder(ctx, mine, raw, "stop", from)
	s.reread()
	return err
}

// Return starts what Leave stopped, as it was. Nothing to do is no error.
func (s *Service) Return(ctx context.Context, id, from string) error {
	old, ok := s.moves().Out[id]
	if !ok {
		return nil
	}
	if old.Done {
		return errors.New("it runs on the other machine and the old containers are gone")
	}
	ctx = context.WithoutCancel(ctx)
	mine, _, raw, err := s.moving(ctx, old.What)
	if err != nil {
		return err
	}
	mine = slices.DeleteFunc(mine, func(c types.Container) bool { _, kept := old.Kept[c.ID]; return !kept })
	for _, c := range mine {
		k := old.Kept[c.ID]
		if err := s.d.Client.SetRestart(ctx, c.ID, k.Restart, k.Tries); err != nil {
			return err
		}
	}
	mine = slices.DeleteFunc(mine, func(c types.Container) bool { return !old.Kept[c.ID].Ran })
	if len(mine) > 0 {
		if err := s.inOrder(ctx, mine, raw, "start", from); err != nil {
			return err
		}
	}
	err = s.changeMoves(func(v *moves) { delete(v.Out, id) })
	s.reread()
	return err
}

// Forget removes what Leave stopped: the containers and, for a whole stack,
// its networks and Compose files. Of its folders and volumes only those go
// that Leave was told, and what could not go is in the answer.
func (s *Service) Forget(ctx context.Context, id, from string) (types.MoveLeft, error) {
	out := types.MoveLeft{Left: []string{}}
	old, ok := s.moves().Out[id]
	if !ok {
		return out, nil
	}
	ctx = context.WithoutCancel(ctx)
	if err := s.forget(ctx, id, old, from); err != nil {
		return out, err
	}
	for _, p := range old.Clean {
		if err := s.clean(ctx, p); err != nil {
			out.Left = append(out.Left, p+": "+err.Error())
		}
	}
	err := s.changeMoves(func(v *moves) { delete(v.Out, id) })
	s.reread()
	return out, err
}

// clean deletes a folder, file or volume that was copied to the other
// machine, unless something here still needs it.
func (s *Service) clean(ctx context.Context, p string) error {
	if err := s.readable(ctx); err != nil {
		return err
	}
	all := s.Data(ctx).Containers
	volumes, err := s.d.Client.Volumes(ctx)
	if err != nil {
		return err
	}
	used := func(kind, source string) error {
		if by := sharing(all, nil, kind, source); len(by) > 0 {
			return errors.New(strings.Join(by, ", ") + " uses it")
		}
		return nil
	}
	if i := slices.IndexFunc(volumes, func(v docker.Volume) bool { return v.Path == p }); i >= 0 {
		if err := used("volume", volumes[i].Name); err != nil {
			return err
		}
		return s.d.Client.RemoveVolume(ctx, volumes[i].Name)
	}
	if !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return errors.New("it is not a full path")
	}
	if systemPath(p) || slices.Contains(mainFolders, p) || slices.ContainsFunc(ownRoots, func(o string) bool { return within(p, o) }) ||
		slices.Contains([]string{"/home", "/media", "/mnt"}, filepath.Dir(p)) || within(p, s.d.Dir) || within(s.d.Dir, p) {
		return errors.New("it is a main folder of the server")
	}
	if err := used("bind", p); err != nil {
		return err
	}
	got, err := s.look(ctx, []string{p})
	if err != nil {
		return err
	}
	var mounted []string
	if s.d.Host.Mounts != nil {
		mounted, _ = s.d.Host.Mounts()
	}
	switch {
	case got[p].kind == "none":
		return nil
	case got[p].real != p && got[p].kind == "dir":
		return errors.New("it is a link to " + got[p].real)
	case slices.ContainsFunc(mounted, func(m string) bool { return within(m, p) }):
		return errors.New("a disk is mounted in it")
	}
	_, err = s.root(ctx, "rm", "-rf", "--one-file-system", "--", p)
	return err
}

func (s *Service) forget(ctx context.Context, id string, old moveOut, from string) error {
	if err := s.changeMoves(func(v *moves) { old.Done = true; v.Out[id] = old }); err != nil {
		return err
	}
	if w := old.What; w.Stack != "" && w.Service == "" {
		_, err := s.removeStack(ctx, w.Stack, types.StackRemoval{Files: true, Confirm: w.Stack}, from)
		if err == nil {
			err = s.settled(ctx, w.Stack)
		}
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
	} else {
		mine, _, _, err := s.moving(ctx, w)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if err := each(mine, func(c types.Container) error {
			if _, kept := old.Kept[c.ID]; !kept {
				return nil
			}
			return s.do(ctx, c, "remove", from)
		}); err != nil {
			return err
		}
		if f, err := s.Files(w.Stack); w.Service != "" && err == nil {
			if f.Compose, err = withoutService(f.Compose, w.Service); err != nil {
				return fmt.Errorf("%s is gone, but not its part of the Compose file: %w", w.Service, err)
			}
			if err := writeFiles(s.stackDir(w.Stack), f); err != nil {
				return err
			}
		}
	}
	return nil
}

// settled waits for a stack's job to end.
func (s *Service) settled(ctx context.Context, stack string) error {
	ctx, cancel := context.WithTimeout(ctx, actTimeout)
	defer cancel()
	for {
		j := s.jobOf(stack)
		if j == nil || j.State == "done" {
			return nil
		}
		if j.State == "failed" {
			return errors.New(j.Error)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}
