// internal/containers/updates.go - newer images: once a day each image in
// use is compared with what its registry has under the same tag. A stack is
// updated with the old images kept beside the new ones, so it can go back.
// A newer version tag (10.1 -> 10.2) is not looked for: which one to run is
// written in the Compose file.
package containers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/docker"
)

const (
	updatesFile = "updates.json"
	// updatesEvery is how long an answer of the registries is good for.
	updatesEvery = 24 * time.Hour
	// updatesRetry is the pause between two looks at whether it still is.
	updatesRetry   = 30 * time.Minute
	updatesAtOnce  = 4
	updatesTimeout = 30 * time.Second
	// keptRepo names the images an update replaced: cortex-before:<stack>.<service>.
	keptRepo = "cortex-before:"
)

// found is what the registries answered last.
type found struct {
	At      string            `json:"at"`
	Digests map[string]string `json:"digests"` // by image name
	Failed  []string          `json:"failed,omitempty"`
}

func keptTag(stack, service string) string { return keptRepo + stack + "." + service }

// byDigest: an image pinned to one content, which never has a newer one.
func byDigest(ref string) bool {
	return strings.Contains(ref, "@") || strings.HasPrefix(ref, "sha256:")
}

// registryOf is the registry of an image name, as a login is kept for it.
func registryOf(ref string) string {
	first, _, ok := strings.Cut(ref, "/")
	if !ok || !strings.ContainsAny(first, ".:") && first != "localhost" {
		return hubServer
	}
	if first == hub || first == "index.docker.io" {
		return hubServer
	}
	return first
}

// registryAuth is the login for ref as the engine takes it, "" when none.
func (v registryConfig) auth(ref string) string {
	server := registryOf(ref)
	l, ok := v.Auths[server]
	if !ok {
		return ""
	}
	b, _ := base64.StdEncoding.DecodeString(l.Auth)
	user, pass, _ := strings.Cut(string(b), ":")
	say := map[string]string{"username": user, "password": pass, "serveraddress": server}
	if l.Token != "" {
		say = map[string]string{"identitytoken": l.Token, "serveraddress": server}
	}
	out, _ := json.Marshal(say)
	return base64.URLEncoding.EncodeToString(out)
}

// RunUpdates asks the registries once a day, for as long as Cortex runs.
func (s *Service) RunUpdates(ctx context.Context) {
	for {
		at, err := time.Parse(time.RFC3339, s.newest().At)
		if (err != nil || time.Since(at) > updatesEvery) && s.readable(ctx) == nil {
			if err := s.CheckUpdates(ctx); err != nil {
				log.Printf("containers: updates: %v", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(updatesRetry):
		}
	}
}

// newest is the last answer, read from disk once.
func (s *Service) newest() found {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.found == nil {
		s.found = &found{}
		if b, err := os.ReadFile(filepath.Join(s.d.Dir, updatesFile)); err == nil {
			if err := json.Unmarshal(b, s.found); err != nil {
				log.Printf("containers: %s: %v", updatesFile, err)
			}
		}
	}
	return *s.found
}

// CheckUpdates asks every registry about the images in use, now.
func (s *Service) CheckUpdates(ctx context.Context) error {
	raw, err := s.things(ctx)
	if err != nil {
		return err
	}
	if !s.asking.TryLock() {
		return errors.New("already asking the registries")
	}
	defer s.asking.Unlock()
	s.files.Lock()
	logins, _ := s.readRegistries()
	s.files.Unlock()
	local, err := s.d.Client.Images(ctx)
	if err != nil {
		return err
	}
	var refs []string
	for _, c := range raw {
		ref := s.imageName(ctx, c)
		// One built here has no registry to ask.
		pulled := slices.ContainsFunc(local, func(i docker.Image) bool { return i.ID == c.ImageID && len(i.Digests) > 0 })
		if pulled && !byDigest(ref) && !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
	}
	slices.Sort(refs)
	out := found{At: time.Now().UTC().Format(time.RFC3339), Digests: map[string]string{}}
	old := s.newest()
	var mu sync.Mutex
	var wg sync.WaitGroup
	gate := make(chan struct{}, updatesAtOnce)
	for _, ref := range refs {
		gate <- struct{}{}
		wg.Go(func() {
			defer func() { <-gate }()
			one, cancel := context.WithTimeout(ctx, updatesTimeout)
			defer cancel()
			d, err := s.d.Client.RemoteDigest(one, ref, logins.auth(ref))
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				out.Failed = append(out.Failed, ref+": "+err.Error())
				d = old.Digests[ref]
			}
			if d != "" {
				out.Digests[ref] = d
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	slices.Sort(out.Failed)
	s.mu.Lock()
	s.found = &out
	s.mu.Unlock()
	b, _ := json.Marshal(out)
	err = writeFile(filepath.Join(s.d.Dir, updatesFile), b)
	s.reread()
	return err
}

// imageName is the name a container's image was asked for by. The engine
// lists the id instead once another image has that name.
func (s *Service) imageName(ctx context.Context, c docker.Container) string {
	if c.ImageID == "" || !strings.HasPrefix(c.Image, "sha256:") && !strings.HasPrefix(strings.TrimPrefix(c.ImageID, "sha256:"), c.Image) {
		return c.Image
	}
	if r, _, err := s.record(ctx, c.ID); err == nil && r.Config.Image != "" {
		return r.Config.Image
	}
	return c.Image
}

// newer says which containers run an older image than their registry, or
// this machine, has under the same name, and which services have the image
// an update replaced.
func (s *Service) newer(ctx context.Context, raw []docker.Container) (update map[string]bool, back map[string][]string) {
	f := s.newest()
	update, back = map[string]bool{}, map[string][]string{}
	list, err := s.d.Client.Images(ctx)
	if err != nil {
		return update, back
	}
	byID, byTag := map[string]docker.Image{}, map[string]string{}
	for _, i := range list {
		byID[i.ID] = i
		for _, t := range i.Tags {
			byTag[t] = i.ID
		}
	}
	for _, c := range raw {
		ref := s.imageName(ctx, c)
		if want := f.Digests[ref]; want != "" {
			has := slices.ContainsFunc(byID[c.ImageID].Digests, func(d string) bool { return strings.HasSuffix(d, "@"+want) })
			update[c.ID] = !has && len(byID[c.ImageID].Digests) > 0
		}
		stack, sv := c.Labels[labelProject], c.Labels[labelService]
		if id := byTag[keptTag(stack, sv)]; id != "" && id != c.ImageID && !slices.Contains(back[stack], sv) {
			back[stack] = append(back[stack], sv)
		}
	}
	for _, l := range back {
		slices.Sort(l)
	}
	return update, back
}

// updateScript names the running images so they stay, gets the newer ones
// and starts what changed. Arguments: how many pairs of image and name, the
// pairs, the services, the Compose call.
const updateScript = `n=$1; shift
while [ "$n" -gt 0 ]; do docker tag "$1" "$2" || exit 1; shift 2; n=$((n-1)); done
services=$1; shift
"$@" pull $services && "$@" up -d --remove-orphans`

// backScript gives each kept image its old name again and starts it. The
// kept name goes once that worked.
const backScript = `n=$1; shift; kept=
while [ "$n" -gt 0 ]; do docker tag "$1" "$2" || exit 1; kept="$kept $1"; shift 2; n=$((n-1)); done
"$@" up -d --remove-orphans --pull never && docker rmi $kept >/dev/null`

// scripted runs script inside the bare environment of a Compose call, which
// it gets as its last arguments.
func scripted(argv []string, script string, args ...string) []string {
	i := slices.Index(argv, "docker")
	out := append(slices.Clone(argv[:i]), "sh", "-c", script, "sh")
	return append(append(out, args...), argv[i:]...)
}

// updatable is a stack an update may work on: Cortex deployed what runs. It
// gives its containers and Compose's reading of its files.
func (s *Service) updatable(ctx context.Context, stack, confirm string, services []string) ([]docker.Container, types.StackFiles, draft, error) {
	var none draft
	if err := s.atRest(stack, "", "update"); err != nil {
		return nil, types.StackFiles{}, none, err
	}
	if !s.managed(stack) {
		return nil, types.StackFiles{}, none, ErrNotFound
	}
	for _, st := range s.Data(ctx).Stacks {
		if st.Name == stack && (st.Outside || st.Portainer) {
			return nil, types.StackFiles{}, none, errors.New("another tool deployed what runs: deploy it from here first")
		}
	}
	f, err := s.Files(stack)
	if err != nil {
		return nil, f, none, err
	}
	raw, err := s.things(ctx)
	if err != nil {
		return nil, f, none, err
	}
	mine := ofStack(raw, stack)
	dr, err := s.read(ctx, types.StackDraft{Name: stack, Compose: f.Compose, Env: f.Env})
	if err != nil {
		return nil, f, none, err
	}
	for _, sv := range services {
		if _, ok := dr.m.Services[sv]; !ok {
			return nil, f, none, fmt.Errorf("%s is not a service of %s", sv, stack)
		}
	}
	marked := s.settings().Protected
	for _, c := range mine {
		if slices.Contains(services, c.Labels[labelService]) && protected(marked, view(c, nil)) && confirm != stack {
			return nil, f, none, fmt.Errorf("%w: type %s to replace a protected container", ErrConfirm, stack)
		}
	}
	return mine, f, dr, nil
}

// UpdateStack gets newer images of some services and replaces their
// containers.
func (s *Service) UpdateStack(ctx context.Context, stack string, u types.StackUpdate, from string) (types.StackJob, error) {
	if len(u.Services) == 0 {
		return types.StackJob{}, errors.New("pick what to update")
	}
	mine, f, dr, err := s.updatable(ctx, stack, u.Confirm, u.Services)
	if err != nil {
		return types.StackJob{}, err
	}
	first, err := s.snapshotArgs(stack, dr.m, u.Snapshots)
	if err != nil {
		return types.StackJob{}, err
	}
	var pairs []string
	for _, c := range mine {
		sv := c.Labels[labelService]
		if t := keptTag(stack, sv); slices.Contains(u.Services, sv) && !slices.Contains(pairs, t) {
			pairs = append(pairs, c.ImageID, t)
		}
	}
	args := append([]string{fmt.Sprint(len(pairs) / 2)}, pairs...)
	args = append(args, strings.Join(u.Services, " "))
	return s.start(stack, "update", from, f, dr, func(call []string) []string {
		return append(first, scripted(call, updateScript, args...)...)
	})
}

// GoBack runs the images an update replaced again. What the newer ones
// changed in their data stays changed.
func (s *Service) GoBack(ctx context.Context, stack, confirm, from string) (types.StackJob, error) {
	var services []string
	for _, st := range s.Data(ctx).Stacks {
		if st.Name == stack {
			services = st.Back
		}
	}
	if len(services) == 0 {
		return types.StackJob{}, errors.New("no image from before an update is kept")
	}
	_, f, dr, err := s.updatable(ctx, stack, confirm, services)
	if err != nil {
		return types.StackJob{}, err
	}
	args := []string{fmt.Sprint(len(services))}
	for _, sv := range services {
		args = append(args, keptTag(stack, sv), dr.m.Services[sv].Image)
	}
	return s.start(stack, "back", from, f, dr, func(call []string) []string { return scripted(call, backScript, args...) })
}

// start keeps a version of the files a stack already has and runs a job on
// it. wrap gets the Compose call without a verb.
func (s *Service) start(stack, action, from string, f types.StackFiles, dr draft, wrap func([]string) []string) (types.StackJob, error) {
	j, err := s.begin(stack, action, from)
	if err != nil {
		return types.StackJob{}, err
	}
	if err := s.save(stack, j.v.ID, f); err != nil {
		s.end(j, err, nil)
		return types.StackJob{}, err
	}
	s.writeJob(j.v)
	dir := s.stackDir(stack)
	go s.run(j, wrap(s.compose(stack, dir, filepath.Join(dir, composeFile))), secretValues(parseEnv(f.Env), dr.m.env()), nil)
	s.reread()
	return j.view(), nil
}
