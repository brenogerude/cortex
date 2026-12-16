// internal/containers/things.go - the images, volumes and networks of the
// machine: who uses each, and removing what nobody does. Each is removed by
// name, one at a time, so nothing goes that the page did not list.
package containers

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/docker"
)

var (
	// imageRef is what can be pulled: registry/name:tag or name@digest.
	imageRef  = regexp.MustCompile(`^[a-z0-9][a-z0-9._:/-]*(:[\w][\w.-]{0,127})?(@sha256:[0-9a-f]{64})?$`)
	imageID   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	thingName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,254}$`)
	networkID = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// DeleteWord is typed before a volume's data is deleted.
const DeleteWord = "delete"

// things reads the containers, for who uses what.
func (s *Service) things(ctx context.Context) ([]docker.Container, error) {
	if err := s.readable(ctx); err != nil {
		return nil, err
	}
	return s.d.Client.Containers(ctx)
}

func users(raw []docker.Container, uses func(docker.Container) bool) []string {
	out := []string{}
	for _, c := range raw {
		if uses(c) {
			out = append(out, name(c))
		}
	}
	slices.Sort(out)
	return out
}

// Images lists every image, largest first.
func (s *Service) Images(ctx context.Context) (types.ContainerImages, error) {
	out := types.ContainerImages{Images: []types.ContainerImage{}}
	raw, err := s.things(ctx)
	if err != nil {
		return out, err
	}
	list, err := s.d.Client.Images(ctx)
	for _, i := range list {
		out.Images = append(out.Images, types.ContainerImage{
			ID: i.ID, Tags: slices.DeleteFunc(append([]string{}, i.Tags...), func(t string) bool { return strings.HasPrefix(t, "<none>") }),
			Size: i.Size, Created: time.Unix(i.Created, 0).UTC().Format(time.RFC3339),
			UsedBy: users(raw, func(c docker.Container) bool { return c.ImageID == i.ID }),
		})
	}
	slices.SortFunc(out.Images, func(a, b types.ContainerImage) int { return int(b.Size/1024 - a.Size/1024) })
	return out, err
}

// RemoveImage takes an image away with all its names.
func (s *Service) RemoveImage(ctx context.Context, id, from string) error {
	if !imageID.MatchString(id) {
		return ErrNotFound
	}
	v, err := s.Images(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(v.Images, func(i types.ContainerImage) bool { return i.ID == id })
	if i < 0 {
		return ErrNotFound
	}
	img := v.Images[i]
	if len(img.UsedBy) > 0 {
		return fmt.Errorf("%s uses it", strings.Join(img.UsedBy, ", "))
	}
	ctx = context.WithoutCancel(ctx)
	// By name, not forced by id: the engine then still refuses one a
	// container took meanwhile.
	for _, ref := range img.Tags {
		err = errors.Join(err, s.d.Client.RemoveImage(ctx, ref))
	}
	if len(img.Tags) == 0 {
		err = s.d.Client.RemoveImage(ctx, id)
	}
	s.note("remove image", strings.Join(append(img.Tags, id[7:19]), " "), "", from, err)
	return err
}

// Volumes lists every volume by name. Sizes are read apart (VolumeSizes).
func (s *Service) Volumes(ctx context.Context) (types.ContainerVolumes, error) {
	out := types.ContainerVolumes{Volumes: []types.ContainerVolume{}}
	raw, err := s.things(ctx)
	if err != nil {
		return out, err
	}
	list, err := s.d.Client.Volumes(ctx)
	for _, v := range list {
		out.Volumes = append(out.Volumes, types.ContainerVolume{
			Name: v.Name, Anonymous: anonymous.MatchString(v.Name), Driver: v.Driver, Path: v.Path, Created: v.CreatedAt, Stack: v.Labels[labelProject],
			UsedBy: users(raw, func(c docker.Container) bool {
				return slices.ContainsFunc(c.Mounts, func(m docker.Mount) bool { return m.Type == "volume" && m.Name == v.Name })
			}),
		})
	}
	slices.SortFunc(out.Volumes, func(a, b types.ContainerVolume) int { return strings.Compare(a.Name, b.Name) })
	return out, err
}

// VolumeSizes measures every volume; the engine walks their files.
func (s *Service) VolumeSizes(ctx context.Context) (types.ContainerVolumeSizes, error) {
	if err := s.readable(ctx); err != nil {
		return types.ContainerVolumeSizes{}, err
	}
	v, err := s.d.Client.VolumeSizes(ctx)
	return types.ContainerVolumeSizes{Sizes: v}, err
}

func (s *Service) CreateVolume(ctx context.Context, n, from string) error {
	if !thingName.MatchString(n) {
		return errors.New("a name has letters, digits, dots, dashes and underscores")
	}
	v, err := s.Volumes(ctx)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(v.Volumes, func(o types.ContainerVolume) bool { return o.Name == n }) {
		return fmt.Errorf("a volume named %s exists", n)
	}
	err = s.d.Client.CreateVolume(ctx, n)
	s.note("create volume", n, "", from, err)
	return err
}

// RemoveVolume deletes a volume with its data.
func (s *Service) RemoveVolume(ctx context.Context, n, confirm, from string) error {
	v, err := s.Volumes(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(v.Volumes, func(o types.ContainerVolume) bool { return o.Name == n })
	switch {
	case i < 0:
		return ErrNotFound
	case len(v.Volumes[i].UsedBy) > 0:
		return fmt.Errorf("%s uses it", strings.Join(v.Volumes[i].UsedBy, ", "))
	case confirm != DeleteWord:
		return fmt.Errorf("%w: type %s to delete its data", ErrConfirm, DeleteWord)
	}
	err = s.d.Client.RemoveVolume(context.WithoutCancel(ctx), n)
	s.note("remove volume", n, v.Volumes[i].Stack, from, err)
	return err
}

// Networks lists every network by name.
func (s *Service) Networks(ctx context.Context) (types.ContainerNetworks, error) {
	out := types.ContainerNetworks{Networks: []types.ContainerNetworkInfo{}}
	raw, err := s.things(ctx)
	if err != nil {
		return out, err
	}
	list, err := s.d.Client.Networks(ctx)
	for _, n := range list {
		v := types.ContainerNetworkInfo{
			ID: n.ID, Name: n.Name, Driver: n.Driver, Internal: n.Internal, Stack: n.Labels[labelProject],
			Builtin: slices.Contains([]string{"bridge", "host", "none"}, n.Name),
			UsedBy: users(raw, func(c docker.Container) bool {
				_, on := c.NetworkSettings.Networks[n.Name]
				return on
			}),
		}
		for _, c := range n.IPAM.Config {
			v.Subnets = append(v.Subnets, c.Subnet)
		}
		out.Networks = append(out.Networks, v)
	}
	slices.SortFunc(out.Networks, func(a, b types.ContainerNetworkInfo) int { return strings.Compare(a.Name, b.Name) })
	return out, err
}

func (s *Service) CreateNetwork(ctx context.Context, d types.ContainerNetworkDraft, from string) error {
	if !thingName.MatchString(d.Name) {
		return errors.New("a name has letters, digits, dots, dashes and underscores")
	}
	var want netip.Prefix
	if d.Subnet != "" {
		p, err := netip.ParsePrefix(d.Subnet)
		if err != nil || p.Masked() != p {
			return errors.New("a subnet is like 172.30.0.0/24")
		}
		want = p
	}
	v, err := s.Networks(ctx)
	if err != nil {
		return err
	}
	for _, o := range v.Networks {
		if o.Name == d.Name {
			return fmt.Errorf("a network named %s exists", d.Name)
		}
	}
	// A network over the server's own would cut the server off from it.
	if want.IsValid() && s.d.Host.Addresses != nil {
		for _, a := range s.d.Host.Addresses() {
			if want.Contains(a) {
				return fmt.Errorf("%s is where this server is (%s): pick another subnet", want, a)
			}
		}
	}
	err = s.d.Client.CreateNetwork(ctx, d.Name, d.Subnet, d.Internal)
	s.note("create network", d.Name, "", from, err)
	return err
}

func (s *Service) RemoveNetwork(ctx context.Context, id, from string) error {
	if !networkID.MatchString(id) {
		return ErrNotFound
	}
	v, err := s.Networks(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(v.Networks, func(o types.ContainerNetworkInfo) bool { return o.ID == id })
	switch {
	case i < 0:
		return ErrNotFound
	case v.Networks[i].Builtin:
		return errors.New("Docker needs this network")
	case len(v.Networks[i].UsedBy) > 0:
		return fmt.Errorf("%s uses it", strings.Join(v.Networks[i].UsedBy, ", "))
	}
	err = s.d.Client.RemoveNetwork(ctx, id)
	s.note("remove network", v.Networks[i].Name, v.Networks[i].Stack, from, err)
	return err
}

// Pull gets an image. It is followed like a deploy, under the image's name,
// which always has a tag so it is never a stack's.
func (s *Service) Pull(ctx context.Context, ref, from string) (types.StackJob, error) {
	ref = strings.TrimSpace(ref)
	if !imageRef.MatchString(ref) {
		return types.StackJob{}, errors.New("an image is named like nginx:1.29 or ghcr.io/owner/app:2.1")
	}
	if !strings.Contains(ref[strings.LastIndex(ref, "/")+1:], ":") {
		ref += ":latest"
	}
	if err := s.readable(ctx); err != nil {
		return types.StackJob{}, err
	}
	j, err := s.begin(ref, "pull", from)
	if err != nil {
		return types.StackJob{}, err
	}
	go s.run(j, s.docker("pull", ref), nil, nil)
	return j.view(), nil
}

// FollowPull follows a Pull by the name its job has.
func (s *Service) FollowPull(ctx context.Context, ref string, emit func(types.StackJobFrame)) error {
	if !strings.Contains(ref, ":") {
		return ErrNotFound
	}
	return s.FollowJob(ctx, ref, emit)
}
