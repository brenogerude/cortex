// internal/containers/control.go - starting, stopping and removing. An
// action runs to its end even when the page that asked for it is closed, and
// each one is written to the audit log.
package containers

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/docker"
)

// ErrConfirm: a protected container needs its name typed.
var ErrConfirm = errors.New("protected")

const (
	// actTimeout bounds one action; a container may ask for a long grace
	// period before it stops.
	actTimeout = 5 * time.Minute
	// readyTimeout bounds the wait for a container others depend on.
	readyTimeout = 2 * time.Minute
)

// vital is what is protected unless the user says otherwise: the tunnel that
// may be the only way in, and a VPN that others route through.
var vital = regexp.MustCompile(`(^|/)(cloudflared|gluetun)([:@]|$)`)

func protected(marked map[string]bool, c types.Container) bool {
	if on, ok := marked[c.Name]; ok {
		return on
	}
	return vital.MatchString(c.Image)
}

// Protect turns the protection of container id on or off.
func (s *Service) Protect(ctx context.Context, id string, on bool, from string) error {
	c, _, err := s.find(ctx, id)
	if err != nil {
		return err
	}
	err = s.changeSettings(func(v *settings) { v.Protected[c.Name] = on })
	action := "unprotect"
	if on {
		action = "protect"
	}
	s.note(action, c.Name, c.Stack, from, err)
	s.reread()
	return err
}

// find reads container id and the whole list it is in.
func (s *Service) find(ctx context.Context, id string) (types.Container, []types.Container, error) {
	if err := s.readable(ctx); err != nil {
		return types.Container{}, nil, err
	}
	d := s.Data(ctx)
	if d.Engine.Error != "" {
		return types.Container{}, nil, errors.New(d.Engine.Error)
	}
	i := slices.IndexFunc(d.Containers, func(c types.Container) bool { return c.ID == id })
	if i < 0 {
		return types.Container{}, nil, ErrNotFound
	}
	return d.Containers[i], d.Containers, nil
}

// Act runs verb (start, stop, restart, kill, remove) on container id.
// Starting a container whose network others use gives it a new one, so those
// that run are restarted after it: they would stay on the old, dead one.
func (s *Service) Act(ctx context.Context, id, verb, confirm, from string) error {
	c, all, err := s.find(ctx, id)
	if err != nil {
		return err
	}
	if c.Protected && verb != "start" && confirm != c.Name {
		return fmt.Errorf("%w: type %s to %s it", ErrConfirm, c.Name, verb)
	}
	if err := s.atRest(c.Stack, c.ID, verb); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), actTimeout)
	defer cancel()
	if err := s.do(ctx, c, verb, from); err != nil {
		return err
	}
	if verb != "start" && verb != "restart" {
		return nil
	}
	return s.renew(ctx, c, all, from)
}

// renew restarts those of all that run on the network of c.
func (s *Service) renew(ctx context.Context, c types.Container, all []types.Container, from string) error {
	return each(all, func(o types.Container) error {
		if o.NetworkOf != c.Name || o.State != "running" {
			return nil
		}
		return s.do(ctx, o, "restart", from)
	})
}

// idRe is a container id in the engine's own sentences.
var idRe = regexp.MustCompile(` "?[0-9a-f]{64}"?`)

// do runs one verb on one container and notes it.
func (s *Service) do(ctx context.Context, c types.Container, verb, from string) error {
	var err error
	if verb == "remove" {
		err = s.d.Client.Remove(ctx, c.ID)
	} else {
		err = s.d.Client.Act(ctx, c.ID, verb)
	}
	if err != nil {
		err = fmt.Errorf("%s: %s", c.Name, idRe.ReplaceAllString(endpointRe.ReplaceAllString(err.Error(), ""), ""))
	}
	s.note(verb, c.Name, c.Stack, from, err)
	return err
}

// each runs f on every container at once and joins what failed.
func each(list []types.Container, f func(types.Container) error) error {
	errs := make([]error, len(list))
	var wg sync.WaitGroup
	for i, c := range list {
		wg.Go(func() { errs[i] = f(c) })
	}
	wg.Wait()
	return errors.Join(errs...)
}

// ActStack runs verb (start, stop, restart) on every container of a stack,
// in the order Compose uses: what others depend on starts first and stops
// last. It needs no Compose file, so it works on a stack another tool
// deployed. Restart leaves alone what was not running.
func (s *Service) ActStack(ctx context.Context, stack, verb, confirm, from string) error {
	if err := s.readable(ctx); err != nil {
		return err
	}
	raw, err := s.d.Client.Containers(ctx)
	if err != nil {
		return err
	}
	var list []types.Container
	for _, c := range s.Data(ctx).Containers {
		if c.Stack != stack {
			continue
		}
		if c.Protected && verb != "start" && confirm != stack {
			return fmt.Errorf("%w: %s is protected, type %s to %s the stack", ErrConfirm, c.Name, stack, verb)
		}
		list = append(list, c)
	}
	if len(list) == 0 {
		return ErrNotFound
	}
	if err := s.atRest(stack, "", verb); err != nil {
		return err
	}
	return s.inOrder(ctx, list, raw, verb, from)
}

// inOrder runs verb on containers of one stack.
func (s *Service) inOrder(ctx context.Context, list []types.Container, raw []docker.Container, verb, from string) error {
	stack := list[0].Stack
	needs := map[string]map[string]string{} // service -> needed service -> condition
	for _, c := range raw {
		if c.Labels[labelProject] == stack {
			needs[c.Labels[labelService]] = depends(c.Labels[labelDepends])
		}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), actTimeout)
	defer cancel()
	steps := levels(list, needs)
	if verb == "stop" {
		slices.Reverse(steps)
	}
	for _, step := range steps {
		err := each(step, func(c types.Container) error {
			if (c.State == "running" || c.State == "restarting" || c.State == "paused") == (verb == "start") {
				return nil
			}
			if verb == "start" {
				if err := s.ready(ctx, stack, needs[c.Service]); err != nil {
					err = fmt.Errorf("%s was not started: %w", c.Name, err)
					s.note(verb, c.Name, c.Stack, from, err)
					return err
				}
			}
			return s.do(ctx, c, verb, from)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// depends reads Compose's depends_on label: "db:service_healthy:false,...".
func depends(label string) map[string]string {
	out := map[string]string{}
	for _, d := range strings.Split(label, ",") {
		if f := strings.Split(d, ":"); f[0] != "" {
			out[f[0]] = ""
			if len(f) > 1 {
				out[f[0]] = f[1]
			}
		}
	}
	return out
}

// levels splits a stack into steps: each holds what depends only on earlier
// ones. A circle, which Compose refuses, ends in one last step.
func levels(list []types.Container, needs map[string]map[string]string) [][]types.Container {
	left := slices.Clone(list)
	var out [][]types.Container
	for len(left) > 0 {
		var now, later []types.Container
		for _, c := range left {
			waits := slices.ContainsFunc(left, func(o types.Container) bool {
				if o.ID == c.ID {
					return false
				}
				_, dep := needs[c.Service][o.Service]
				return dep || c.NetworkOf == o.Name
			})
			if waits {
				later = append(later, c)
			} else {
				now = append(now, c)
			}
		}
		if len(now) == 0 {
			return append(out, later)
		}
		out, left = append(out, now), later
	}
	return out
}

// ready waits until the services a container needs are as far as it asked:
// healthy, or ended well.
func (s *Service) ready(ctx context.Context, stack string, needs map[string]string) error {
	maps.DeleteFunc(needs, func(_, cond string) bool {
		return cond != "service_healthy" && cond != "service_completed_successfully"
	})
	if len(needs) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	for {
		waiting := ""
		for _, c := range s.Data(ctx).Containers {
			cond, dep := needs[c.Service]
			switch {
			case !dep || c.Stack != stack:
			case c.State == "exited" && c.ExitCode != 0, cond == "service_healthy" && c.State == "exited", c.Health == "unhealthy":
				return fmt.Errorf("%s, which it needs, failed", c.Name)
			case cond == "service_healthy" && c.Health != "healthy", cond != "service_healthy" && c.State != "exited":
				waiting = c.Name
			}
		}
		if waiting == "" {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s, which it needs, was not ready in %s", waiting, readyTimeout)
		case <-time.After(time.Second):
		}
	}
}

// sized is a measured container and when it was.
type sized struct {
	at time.Time
	v  types.ContainerSize
}

// sizeFor is how long a measured size is good for: measuring walks files.
const sizeFor = 5 * time.Minute

// Size is the disk container id takes, measured at most every sizeFor.
func (s *Service) Size(ctx context.Context, id string) (types.ContainerSize, error) {
	s.mu.Lock()
	old, ok := s.sizes[id]
	maps.DeleteFunc(s.sizes, func(_ string, v sized) bool { return time.Since(v.at) > sizeFor })
	s.mu.Unlock()
	if ok && time.Since(old.at) < sizeFor {
		return old.v, nil
	}
	if err := s.readable(ctx); err != nil {
		return types.ContainerSize{}, err
	}
	v, err := s.d.Client.Size(ctx, id)
	if errors.Is(err, docker.ErrNotFound) {
		err = ErrNotFound
	}
	if err != nil {
		return types.ContainerSize{}, err
	}
	out := types.ContainerSize{Written: v.Written, Total: v.Total}
	s.mu.Lock()
	s.sizes[id] = sized{time.Now(), out}
	s.mu.Unlock()
	return out, nil
}
