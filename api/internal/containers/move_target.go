// internal/containers/move_target.go - the machine a stack goes to: whether
// it can run there, its files, and starting it.
package containers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"cortex/api/internal/types"
	"cortex/api/lib/docker"
)

// moveID is the id of a move, made by the master.
var moveID = regexp.MustCompile(`^[0-9a-f]{16}$`)

// How a mount is dealt with.
const (
	howCopy  = "copy"
	howPath  = "path"
	howEmpty = "empty"
)

// ownRoots are folders of the system: a copy goes into none of them, nor
// over one of those in mainFolders.
var (
	ownRoots    = []string{"/bin", "/boot", "/dev", "/etc", "/lib", "/lib64", "/proc", "/run", "/sbin", "/sys", "/usr", "/var/lib/docker", "/var/lib/containerd", "/var/run"}
	mainFolders = []string{"/", "/home", "/media", "/mnt", "/opt", "/root", "/srv", "/tmp", "/var", "/var/lib"}
)

// MoveCheck says what a move would do here. Every Stop must be solved first.
func (s *Service) MoveCheck(ctx context.Context, p types.MovePlan) (types.MoveCheck, error) {
	c, _, err := s.moveCheck(ctx, p)
	return c, err
}

func (s *Service) moveCheck(ctx context.Context, p types.MovePlan) (types.MoveCheck, model, error) {
	out := types.MoveCheck{Folders: []types.MoveFolder{}, Ports: []types.MovePort{}, Addresses: []types.ServerAddress{}}
	if s.d.Host.Links != nil {
		out.Addresses = append(out.Addresses, s.d.Host.Links()...)
	}
	var notes []types.StackNote
	note := func(stop bool, service, format string, a ...any) {
		notes = append(notes, types.StackNote{Stop: stop, Service: service, Text: fmt.Sprintf(format, a...)})
	}
	if err := checkName(p.Name); err != nil {
		return out, model{}, err
	}
	if err := s.readable(ctx); err != nil {
		return out, model{}, err
	}
	if why, line := loose(p.Compose); why != "" {
		out.Notes, out.Services, out.Error, out.Line = []types.StackNote{}, []types.StackService{}, why, line
		return out, model{}, nil
	}
	dr, err := s.read(ctx, types.StackDraft{Name: p.Name, Compose: p.Compose, Env: p.Env})
	var refused composeError
	if errors.As(err, &refused) {
		out.Notes, out.Services = []types.StackNote{}, []types.StackService{}
		out.Error, out.Line = refused.text, refused.line
		return out, model{}, nil
	}
	if err != nil {
		return out, model{}, err
	}
	to := map[string]string{}
	for i := range p.Choices {
		c := &p.Choices[i]
		c.Path = filepath.Clean(cmp.Or(c.Path, c.Source))
		if c.Volume == "" && c.Path != c.Source && plainPath.MatchString(c.Path) {
			to[c.Source] = c.Path
		}
	}
	if out.Compose, err = withPaths(p.Compose, dr.m, to); err != nil {
		note(true, "", "%v", err)
		out.Compose = p.Compose
	}
	out.Ports = chosenPorts(dr.m, p.Ports)
	if text, err := withPorts(out.Compose, dr.m, out.Ports); err != nil {
		note(true, "", "%v", err)
	} else {
		out.Compose = text
	}
	c, after, err := s.check(ctx, types.StackDraft{Name: p.Name, Compose: out.Compose, Env: p.Env})
	if err != nil || c.Error != "" {
		out.StackCheck = c
		return out, after.m, err
	}
	how := map[string]string{}
	for _, v := range p.Choices {
		if how[v.Path] != howCopy {
			how[v.Path] = v.How
		}
	}
	for _, n := range c.Notes {
		// A folder that is not there yet is made by the move.
		if p, missing := strings.CutSuffix(n.Text, " does not exist: Docker makes an empty folder there."); missing {
			switch how[p] {
			case howCopy:
				continue
			case howPath:
				n.Text = p + " is not on this machine yet: the move makes it, and it starts empty."
			}
		}
		// portProblems says it of each port.
		if strings.HasPrefix(n.Text, "port ") || strings.HasPrefix(n.Text, "publishes on ") {
			continue
		}
		notes = append(notes, n)
	}
	s.portProblems(ctx, p.Name, out.Ports)
	for _, v := range out.Ports {
		switch {
		case v.Problem == "":
		case v.Taken && v.Wait:
			note(false, v.Service, "%s Free it before the switch: the move waits until it is.", v.Problem)
		default:
			note(true, v.Service, "%s", v.Problem)
		}
	}
	if st := s.Data(ctx).Stacks; slices.ContainsFunc(st, func(o types.ContainerStack) bool { return o.Name == p.Name }) {
		note(true, "", "A stack named %s is on this machine already: pick another name.", p.Name)
	}
	s.imageNotes(ctx, after.m, note)
	s.deviceNotes(ctx, after.m, note)
	if err := s.networkNotes(ctx, after.m, note); err != nil {
		return out, after.m, err
	}
	if err := s.choiceNotes(ctx, p, after.m, &out, note); err != nil {
		return out, after.m, err
	}
	slices.SortStableFunc(notes, func(a, b types.StackNote) int {
		switch {
		case a.Stop == b.Stop:
			return 0
		case a.Stop:
			return -1
		}
		return 1
	})
	c.Notes = append([]types.StackNote{}, notes...)
	out.StackCheck = c
	return out, after.m, nil
}

// chosenPorts is every port of m with what want makes of it.
func chosenPorts(m model, want []types.MovePort) []types.MovePort {
	out := m.ports()
	for i, v := range out {
		j := slices.IndexFunc(want, func(o types.MovePort) bool { return samePort(o, v) })
		if j < 0 {
			continue
		}
		w := want[j]
		out[i].Off, out[i].Wait = w.Off, w.Wait
		first, last, ok := portRange(w.To)
		if _, err := netip.ParseAddr(w.ToAddress); !ok || last < first || last > 65535 || w.ToAddress != "" && err != nil {
			out[i].Problem = fmt.Sprintf("%q is not a port from 1 to 65535.", w.To)
			continue
		}
		out[i].To, out[i].ToAddress = w.To, w.ToAddress
	}
	return out
}

// portProblems fills in what keeps each port from opening here.
func (s *Service) portProblems(ctx context.Context, stack string, list []types.MovePort) {
	all := s.Data(ctx).Containers
	for i := range list {
		v := &list[i]
		if v.Off || v.Problem != "" {
			continue
		}
		first, last, _ := portRange(v.To)
		s.portNotes(stack, v.ToAddress, v.Proto, first, last, all, func(int, string) bool { return false }, func(_ bool, format string, a ...any) {
			if v.Problem == "" {
				v.Problem = fmt.Sprintf(format, a...)
				v.Taken = strings.HasPrefix(v.Problem, "port ")
			}
		})
		for _, o := range list[:i] {
			a, b, _ := portRange(o.To)
			if !o.Off && o.Proto == v.Proto && a <= last && first <= b && (o.ToAddress == v.ToAddress || o.ToAddress == "" || v.ToAddress == "") {
				v.Problem, v.Taken = fmt.Sprintf("port %s/%s is given to two ports of this stack.", v.To, v.Proto), false
			}
		}
	}
}

// Ports says which port of a move's stack cannot open now, "" for none.
func (s *Service) Ports(ctx context.Context, id string) (types.MoveHealth, error) {
	var out types.MoveHealth
	in, ok := s.moves().In[id]
	if !ok {
		return out, errors.New("this machine does not know the move")
	}
	f, err := s.Files(in.Name)
	if err != nil {
		return out, err
	}
	dr, err := s.read(ctx, types.StackDraft{Name: in.Name, Compose: f.Compose, Env: f.Env})
	if err != nil {
		return out, err
	}
	list := dr.m.ports()
	s.portProblems(ctx, in.Name, list)
	for _, v := range list {
		if v.Problem != "" {
			out.Waits = strings.TrimSpace(v.Service + ": " + v.Problem)
			break
		}
	}
	return out, nil
}

type noter func(stop bool, service, format string, a ...any)

// imageNotes asks whether each image is made for this machine's CPU and can
// be downloaded here.
func (s *Service) imageNotes(ctx context.Context, m model, note noter) {
	v, err := s.d.Client.Version(ctx)
	if err != nil {
		return
	}
	here := "linux/" + v.Arch
	logins, _ := s.readRegistries()
	have, _ := s.d.Client.Images(ctx)
	for _, n := range slices.Sorted(maps.Keys(m.Services)) {
		ref := m.Services[n].Image
		r, err := s.d.Client.Remote(ctx, ref, logins.auth(ref))
		switch {
		case err != nil && slices.ContainsFunc(have, func(i docker.Image) bool { return slices.Contains(i.Tags, ref) }):
		case err != nil:
			note(true, n, "the image %s cannot be downloaded here: %v. A private registry needs its login on this machine too.", ref, err)
		case len(r.Platforms) > 0 && !slices.Contains(r.Platforms, here):
			note(true, n, "the image %s is not made for this machine's CPU (%s), only for %s.", ref, v.Arch, strings.ReplaceAll(strings.Join(r.Platforms, ", "), "linux/", ""))
		}
	}
}

func (s *Service) deviceNotes(ctx context.Context, m model, note noter) {
	for _, n := range slices.Sorted(maps.Keys(m.Services)) {
		sv := m.Services[n]
		for _, d := range sv.Devices {
			var long struct {
				Source string `json:"source"`
			}
			var short string
			if json.Unmarshal(d, &long) != nil && json.Unmarshal(d, &short) == nil {
				long.Source, _, _ = strings.Cut(short, ":")
			}
			if !strings.HasPrefix(long.Source, "/") {
				continue
			}
			if got, err := s.look(ctx, []string{long.Source}); err == nil && got[long.Source].kind == "none" {
				note(true, n, "needs the device %s, which is not on this machine.", long.Source)
			}
		}
		if g := string(sv.Gpus); g != "" && g != "null" && g != "[]" || sv.Runtime == "nvidia" {
			note(false, n, "asks for a graphics card: this machine needs one and its container toolkit.")
		}
	}
}

func (s *Service) networkNotes(ctx context.Context, m model, note noter) error {
	nets, err := s.d.Client.Networks(ctx)
	if err != nil {
		return err
	}
	for _, n := range slices.Sorted(maps.Keys(m.Networks)) {
		v := m.Networks[n]
		if v.External && !slices.ContainsFunc(nets, func(o docker.Network) bool { return o.Name == v.Name }) {
			note(false, "", "The network %s is not on this machine: an empty one is made.", v.Name)
		}
	}
	return nil
}

// choiceNotes checks what was chosen for each mount against what is here.
func (s *Service) choiceNotes(ctx context.Context, p types.MovePlan, m model, out *types.MoveCheck, note noter) error {
	volumes, err := s.d.Client.Volumes(ctx)
	if err != nil {
		return err
	}
	all := s.Data(ctx).Containers
	need, free := map[string]int64{}, map[string]int64{}
	known, copies := map[string]bool{}, false
	for i, c := range p.Choices {
		copies = copies || c.How == howCopy
		if c.Volume != "" {
			switch {
			case c.How == "":
				note(true, "", "Choose what happens to the volume %s.", c.Volume)
				continue
			case c.How != howCopy && c.How != howEmpty:
				return errors.New("a volume is copied or starts empty")
			}
			full := cmp.Or(m.Volumes[c.Volume].Name, c.Volume)
			if i := slices.IndexFunc(volumes, func(v docker.Volume) bool { return v.Name == full }); i >= 0 {
				got, err := s.look(ctx, []string{volumes[i].Path})
				if err != nil {
					return err
				}
				f := got[volumes[i].Path]
				out.Folders = append(out.Folders, types.MoveFolder{Source: c.Source, Path: full, Exists: true, Entries: f.entries, Free: f.free})
				if f.entries > 0 && c.How == howCopy && !c.Replace {
					note(true, "", "A volume named %s is on this machine and has files. Allow the copy to replace them, or pick another stack name.", full)
				} else if f.entries > 0 && c.How == howEmpty {
					note(false, "", "A volume named %s is on this machine and has files: it is used as it is.", full)
				}
			}
			continue
		}
		known[c.Path] = true
		switch {
		case c.How == "":
			note(true, "", "Choose what happens to %s.", c.Source)
			continue
		case c.How != howCopy && c.How != howPath:
			return errors.New("a folder is copied or only changes its path")
		case !filepath.IsAbs(c.Path):
			note(true, "", "%s is not a full path.", c.Path)
			continue
		case c.Path != c.Source && !plainPath.MatchString(c.Path):
			note(true, "", "%s has a sign that means something in a Compose file (a quote, #, : or $): pick another folder.", c.Path)
			continue
		}
		got, err := s.look(ctx, []string{c.Path})
		if err != nil {
			return err
		}
		f := got[c.Path]
		out.Folders = append(out.Folders, types.MoveFolder{Source: c.Source, Path: c.Path, Exists: f.kind != "none", Entries: f.entries, Free: f.free})
		if c.How == howPath {
			// The check of the Compose file says it of a folder.
			if f.kind == "none" && c.File {
				note(true, "", "The file %s is not on this machine: copy it.", c.Path)
			}
			continue
		}
		in := func(dir string) bool { return within(c.Path, dir) || within(f.real, dir) }
		switch {
		case slices.ContainsFunc(ownRoots, in) || slices.ContainsFunc(mainFolders, func(d string) bool { return c.Path == d || f.real == d }) || in(s.d.Dir) && !in(s.stackDir(p.Name)):
			note(true, "", "%s is a folder of the system: copy to another one.", c.Path)
		case f.kind == "file" && !c.File, f.kind == "dir" && c.File:
			note(true, "", "%s is a %s here: copy to another path.", c.Path, map[string]string{"file": "file", "dir": "folder"}[f.kind])
		case f.entries > 0 && !c.Replace:
			note(true, "", "%s has files already. Allow the copy to replace them, or pick another folder.", c.Path)
		case f.entries > 0:
			if used := sharing(all, nil, "bind", c.Path); len(used) > 0 {
				note(true, "", "%s is used by %s here: copy to another folder.", c.Path, strings.Join(used, ", "))
			}
		}
		need[f.mount] += c.Bytes
		free[f.mount] = f.free
		for _, o := range p.Choices[:i] {
			if o.Volume == "" && overlaps(o, c) {
				note(true, "", "%s and %s would be mixed in %s: pick folders apart.", o.Source, c.Source, c.Path)
			}
		}
		for _, o := range p.Choices[:i] {
			if o.Volume == "" && o.How == howPath && within(o.Path, c.Path) {
				note(true, "", "The copy to %s would change %s, which is only used.", c.Path, o.Path)
			}
		}
	}
	for mount, n := range need {
		if n > free[mount] {
			note(true, "", "The files need %s and %s has %s free.", human(n), mount, human(free[mount]))
		}
	}
	for _, b := range m.binds() {
		if !known[b] && !systemPath(b) {
			note(true, "", "%s is not in the list of folders: look at the stack again.", b)
		}
	}
	if copies && !s.canCopy() {
		note(true, "", "This machine has no rsync, which copies the files. Install it in Dependencies.")
	}
	return nil
}

// overlaps reports whether two copies would write over each other: their
// folders are one in the other here, and not the same way on the source.
func overlaps(a, b types.MoveChoice) bool {
	if a.How != howCopy || b.How != howCopy || !within(a.Path, b.Path) && !within(b.Path, a.Path) {
		return false
	}
	ra, _ := filepath.Rel(a.Path, b.Path)
	rb, _ := filepath.Rel(a.Source, b.Source)
	return ra != rb
}

func human(n int64) string {
	const unit = 1000
	if n < unit*unit {
		return fmt.Sprintf("%d KB", (n+unit-1)/unit)
	}
	v, i := float64(n)/(unit*unit), 0
	for v >= unit && i < 2 {
		v, i = v/unit, i+1
	}
	return fmt.Sprintf("%.1f %s", v, []string{"MB", "GB", "TB"}[i])
}

// ---- arriving ------------------------------------------------------------

// Receive takes a stack's files for move b.ID. Nothing runs yet.
func (s *Service) Receive(ctx context.Context, b types.MoveBegin, from string) error {
	if !moveID.MatchString(b.ID) {
		return errors.New("not a move")
	}
	if _, again := s.moves().In[b.ID]; again {
		return nil
	}
	c, m, err := s.moveCheck(ctx, b.Plan)
	if err != nil {
		return err
	}
	if c.Error != "" {
		return errors.New(c.Error)
	}
	for _, n := range c.Notes {
		if n.Stop {
			return errors.New(strings.TrimSpace(n.Service + " " + n.Text))
		}
	}
	if err := writeFiles(s.stackDir(b.Plan.Name), types.StackFiles{Compose: c.Compose, Env: b.Plan.Env}); err != nil {
		return err
	}
	// Docker makes a missing folder only for some ways to write a volume. A
	// copy makes its own.
	for _, v := range c.Folders {
		if i := slices.IndexFunc(b.Plan.Choices, func(o types.MoveChoice) bool { return o.Source == v.Source }); !v.Exists && i >= 0 && b.Plan.Choices[i].How == howPath {
			if _, err := s.root(ctx, "mkdir", "-p", "--", v.Path); err != nil {
				return fmt.Errorf("could not make %s: %w", v.Path, err)
			}
		}
	}
	nets, err := s.d.Client.Networks(ctx)
	if err != nil {
		return err
	}
	for _, v := range m.Networks {
		if v.External && !slices.ContainsFunc(nets, func(o docker.Network) bool { return o.Name == v.Name }) {
			if err := s.CreateNetwork(ctx, types.ContainerNetworkDraft{Name: v.Name}, from); err != nil {
				return err
			}
		}
	}
	volumes, err := s.d.Client.Volumes(ctx)
	if err != nil {
		return err
	}
	for _, v := range m.Volumes {
		if v.External && !slices.ContainsFunc(volumes, func(o docker.Volume) bool { return o.Name == v.Name }) {
			if err := s.d.Client.CreateVolume(ctx, v.Name); err != nil {
				return err
			}
		}
	}
	in := moveIn{Name: b.Plan.Name, From: b.Plan.From, Images: b.Images, Sick: b.Plan.Sick}
	for _, c := range b.Plan.Choices {
		if c.Volume == "" {
			c.Path = filepath.Clean(cmp.Or(c.Path, c.Source))
		}
		in.Choices = append(in.Choices, c)
	}
	if err := s.changeMoves(func(v *moves) { v.In[b.ID] = in }); err != nil {
		return err
	}
	s.note("move here", "", b.Plan.Name, from, nil)
	s.reread()
	return nil
}

// pullScript downloads the very versions the source runs, under the names
// the file uses, then whatever is still missing.
const pullScript = `n=$1; shift
while [ "$n" -gt 0 ]; do
  if docker pull -q "$1" >/dev/null 2>&1 && docker tag "$1" "$2"; then echo "Image $2 is the version that runs now"
  else echo "Image $2: the registry no longer has that version, so the newest is used"; fi
  shift 2; n=$((n-1))
done
"$@"`

// Prepare runs a part of a move here: "pull" downloads the images, "create"
// makes the containers, networks and volumes without starting them, "start"
// starts them.
func (s *Service) Prepare(ctx context.Context, st types.MoveStep, from string) (types.StackJob, error) {
	in, ok := s.moves().In[st.ID]
	if !ok {
		return types.StackJob{}, errors.New("this machine does not know the move")
	}
	f, err := s.Files(in.Name)
	if err != nil {
		return types.StackJob{}, err
	}
	dir := s.stackDir(in.Name)
	file := filepath.Join(dir, composeFile)
	var argv []string
	switch st.Part {
	case "pull":
		argv = s.compose(in.Name, dir, file, "pull", "--policy", "missing")
		pairs := []string{}
		for _, i := range in.Images {
			if i.Digest != "" && imageRef.MatchString(i.Ref) && !byDigest(i.Ref) {
				repo := i.Ref
				if at := strings.LastIndex(repo, ":"); at > strings.LastIndex(repo, "/") {
					repo = repo[:at]
				}
				pairs = append(pairs, repo+"@"+i.Digest, i.Ref)
			}
		}
		argv = scripted(argv, pullScript, append([]string{fmt.Sprint(len(pairs) / 2)}, pairs...)...)
	case "create":
		argv = s.compose(in.Name, dir, file, "up", "--no-start", "--remove-orphans")
	case "start":
		job, err := s.deploy(ctx, types.StackDraft{Name: in.Name, Compose: f.Compose, Env: f.Env, Confirm: in.Name}, from)
		if err != nil {
			return job, err
		}
		in.Up = true
		return job, s.changeMoves(func(v *moves) { v.In[st.ID] = in })
	default:
		return types.StackJob{}, errors.New("no such step")
	}
	j, err := s.begin(in.Name, "prepare", from)
	if err != nil {
		return types.StackJob{}, err
	}
	go s.run(j, argv, secretValues(parseEnv(f.Env)), nil)
	s.reread()
	return j.view(), nil
}

// Health says how far the stack of move id is.
func (s *Service) Health(ctx context.Context, id string) (types.MoveHealth, error) {
	var out types.MoveHealth
	in, ok := s.moves().In[id]
	if !ok {
		return out, errors.New("this machine does not know the move")
	}
	found := false
	for _, c := range s.Data(ctx).Containers {
		if c.Stack != in.Name {
			continue
		}
		found = true
		switch {
		case slices.Contains(in.Sick, c.Service):
		case c.State == "running" && (c.Health == "" || c.Health == "healthy"), c.State == "exited" && c.ExitCode == 0:
		case c.State == "exited" || c.State == "dead":
			out.Broken = c.Name + ": " + cmp.Or(c.Attention, "it ended")
		default:
			out.Waits = c.Name + " is " + cmp.Or(c.Health, c.State)
		}
	}
	if !found {
		out.Waits = "no container is there yet"
	}
	return out, nil
}

// Arrived ends a move here: what came is an ordinary stack.
func (s *Service) Arrived(id string) error {
	err := s.changeMoves(func(v *moves) { delete(v.In, id) })
	s.reread()
	return err
}

// Drop takes a move's stack down again. What was copied stays.
func (s *Service) Drop(ctx context.Context, id, from string) error {
	in, ok := s.moves().In[id]
	if !ok {
		return nil
	}
	ctx = context.WithoutCancel(ctx)
	_, err := s.removeStack(ctx, in.Name, types.StackRemoval{Files: true, Confirm: in.Name}, from)
	if err == nil {
		err = s.settled(ctx, in.Name)
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	return s.Arrived(id)
}

// receiving is the folder or file a copy of move id writes, as root.
func (s *Service) receiving(ctx context.Context, id, source string) (path string, file bool, err error) {
	in, ok := s.moves().In[id]
	if !ok || in.Up {
		return "", false, errors.New("this machine does not expect a copy")
	}
	i := slices.IndexFunc(in.Choices, func(c types.MoveChoice) bool { return c.Source == source && c.How == howCopy })
	if i < 0 {
		return "", false, errors.New(source + " is not copied in this move")
	}
	c := in.Choices[i]
	if c.Volume == "" {
		return c.Path, c.File, nil
	}
	f, err := s.Files(in.Name)
	if err != nil {
		return "", false, err
	}
	dr, err := s.read(ctx, types.StackDraft{Name: in.Name, Compose: f.Compose, Env: f.Env})
	if err != nil {
		return "", false, err
	}
	volumes, err := s.d.Client.Volumes(ctx)
	if err != nil {
		return "", false, err
	}
	full := cmp.Or(dr.m.Volumes[c.Volume].Name, c.Volume)
	for _, v := range volumes {
		if v.Name == full && filepath.IsAbs(v.Path) {
			return v.Path, false, nil
		}
	}
	return "", false, errors.New("the volume " + full + " is not there")
}

// canCopy reports whether rsync is on this machine.
func (s *Service) canCopy() bool { return s.d.CanCopy == nil || s.d.CanCopy() }

// sending checks a folder or file before it is read for a copy.
func (s *Service) sending(ctx context.Context, source string) (file bool, err error) {
	if !filepath.IsAbs(source) || filepath.Clean(source) != source || systemPath(source) {
		return false, errors.New(source + " cannot be copied")
	}
	got, err := s.look(ctx, []string{source})
	if err != nil {
		return false, err
	}
	if got[source].kind == "none" {
		return false, errors.New(source + " is no longer there")
	}
	return got[source].kind == "file", nil
}
