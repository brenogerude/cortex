package docker

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
)

// Publish has the registries hold digest under ref, unless they have one.
func (f *Fake) Publish(ref, digest string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Remote == nil {
		f.Remote = map[string]string{}
	}
	if f.Remote[ref] == "" {
		f.Remote[ref] = digest
	}
}

// Published is what they have under ref.
func (f *Fake) Published(ref string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Remote[ref]
}

// FindImage is the image that has a name or id, nil when none.
func (f *Fake) FindImage(ref string) *Image {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, i := range f.images {
		if i.ID == ref || slices.Contains(i.Tags, ref) {
			return &i
		}
	}
	return nil
}

// PutImage, PutVolume and PutNetwork add to what the engine holds.
func (f *Fake) PutImage(v Image) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.images = slices.DeleteFunc(f.images, func(o Image) bool { return o.ID == v.ID })
	// A name belongs to one image at a time.
	for i := range f.images {
		f.images[i].Tags = slices.DeleteFunc(slices.Clone(f.images[i].Tags), func(t string) bool { return slices.Contains(v.Tags, t) })
	}
	f.images = append(f.images, v)
}

func (f *Fake) PutVolume(v Volume) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.ContainsFunc(f.volumes, func(o Volume) bool { return o.Name == v.Name }) {
		f.volumes = append(f.volumes, v)
	}
}

func (f *Fake) PutNetwork(v Network) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.ContainsFunc(f.networks, func(o Network) bool { return o.Name == v.Name }) {
		f.networks = append(f.networks, v)
	}
}

// things answers about images, volumes, networks and logins; false: not one
// of them.
func (f *Fake) things(w http.ResponseWriter, r *http.Request, path string, answer func(int, any)) bool {
	kind, rest, _ := strings.Cut(path, "/")
	var body struct {
		Name, Username, Password string
		Internal                 bool
	}
	if r.Method == http.MethodPost && kind != "containers" && kind != "exec" {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	if kind == "auth" {
		if body.Password != "demo" {
			answer(http.StatusUnauthorized, map[string]string{"message": "unauthorized: incorrect username or password"})
		} else {
			answer(http.StatusOK, map[string]string{"Status": "Login Succeeded"})
		}
		return true
	}
	if kind == "distribution" {
		ref := strings.TrimSuffix(rest, "/json")
		f.mu.Lock()
		d := f.Remote[ref]
		f.mu.Unlock()
		if d == "" && f.Elsewhere != nil {
			d = f.Elsewhere(ref)
		}
		if d == "" {
			answer(http.StatusForbidden, map[string]string{"message": "no such image: " + ref})
		} else {
			platforms := []map[string]string{}
			for _, a := range f.Archs[ref] {
				platforms = append(platforms, map[string]string{"os": "linux", "architecture": a})
			}
			answer(http.StatusOK, map[string]any{"Descriptor": map[string]string{"digest": d}, "Platforms": platforms})
		}
		return true
	}
	if rest == "create" && kind == "volumes" {
		f.PutVolume(Volume{Name: body.Name, Driver: "local"})
		answer(http.StatusCreated, map[string]string{"Name": body.Name})
		return true
	}
	if rest == "create" && kind == "networks" {
		f.PutNetwork(Network{ID: fakeID(body.Name), Name: body.Name, Driver: "bridge", Internal: body.Internal})
		answer(http.StatusCreated, map[string]string{"Id": fakeID(body.Name)})
		return true
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	gone := func(found, used bool) {
		switch {
		case !found:
			answer(http.StatusNotFound, map[string]string{"message": "no such object: " + rest})
		case used:
			answer(http.StatusConflict, map[string]string{"message": rest + " is in use"})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
	used := func(by func(Container) bool) bool { return slices.ContainsFunc(f.list, by) }
	switch {
	case path == "images/json":
		answer(http.StatusOK, append([]Image{}, f.images...))
	case path == "volumes":
		answer(http.StatusOK, map[string]any{"Volumes": append([]Volume{}, f.volumes...)})
	case path == "system/df":
		out := []Volume{}
		for i, v := range f.volumes {
			v.Usage = &VolumeUsage{Size: int64(i+1) * 314572800}
			out = append(out, v)
		}
		answer(http.StatusOK, map[string]any{"Volumes": out})
	case path == "networks":
		answer(http.StatusOK, append([]Network{}, f.networks...))
	case kind == "images" && r.Method == http.MethodDelete:
		i := slices.IndexFunc(f.images, func(v Image) bool { return v.ID == rest || slices.Contains(v.Tags, rest) })
		if i < 0 {
			gone(false, false)
			return true
		}
		inUse := used(func(c Container) bool { return c.ImageID == f.images[i].ID })
		if !inUse {
			v := &f.images[i]
			v.Tags = slices.DeleteFunc(slices.Clone(v.Tags), func(t string) bool { return t == rest || v.ID == rest })
			if len(v.Tags) == 0 {
				f.images = slices.Delete(f.images, i, i+1)
			}
		}
		gone(true, inUse)
	case kind == "volumes" && r.Method == http.MethodDelete:
		n := len(f.volumes)
		inUse := used(func(c Container) bool {
			return slices.ContainsFunc(c.Mounts, func(m Mount) bool { return m.Type == "volume" && m.Name == rest })
		})
		if !inUse {
			f.volumes = slices.DeleteFunc(f.volumes, func(v Volume) bool { return v.Name == rest })
		}
		gone(inUse || len(f.volumes) < n, inUse)
	case kind == "networks" && r.Method == http.MethodDelete:
		n := len(f.networks)
		f.networks = slices.DeleteFunc(f.networks, func(v Network) bool { return v.ID == rest })
		gone(len(f.networks) < n, false)
	default:
		return false
	}
	return true
}
