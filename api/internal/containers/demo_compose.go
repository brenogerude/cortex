// internal/containers/demo_compose.go - a stand-in for Docker Compose on the
// demo machine: enough of it to check, deploy and remove a stack without
// Docker. It reads the short forms of ports and volumes.
package containers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/goccy/go-yaml"

	"cortex/api/lib/docker"
)

type demoCompose struct {
	f    *docker.Fake
	disk *demoDisk
}

// demoArgs takes the command line apart: the project, the file, the verb.
func demoArgs(argv []string) (stack, file string, verb []string) {
	i := slices.Index(argv, "-p")
	stack, verb = argv[i+1], argv[i+2:]
	if verb[0] == "--project-directory" {
		file, verb = verb[3], verb[4:]
	}
	return stack, file, verb
}

func (c *demoCompose) exec(_ context.Context, argv []string) (string, string, error) {
	if out, ok := c.disk.answer(argv); ok {
		return out, "", nil
	}
	stack, file, verb := demoArgs(argv)
	m, err := demoModel(file, stack)
	if err != nil {
		return "", err.Error(), errors.New("exit status 1")
	}
	if slices.Contains(verb, "--hash") {
		var out strings.Builder
		for n, sv := range m["services"].(map[string]any) {
			fmt.Fprintf(&out, "%s %s\n", n, demoHash(sv))
		}
		return out.String(), "", nil
	}
	b, err := json.Marshal(m)
	return string(b), "", err
}

func demoHash(sv any) string {
	b, _ := json.Marshal(sv)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// demoModel reads a Compose file the way `config --format json` answers.
func demoModel(file, stack string) (map[string]any, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(file, ".json") {
		var m map[string]any
		return m, json.Unmarshal(b, &m)
	}
	dir := filepath.Dir(file)
	env, _ := os.ReadFile(filepath.Join(dir, envFile))
	vars := parseEnv(string(env))
	var in struct {
		Services map[string]map[string]any `yaml:"services"`
		Volumes  map[string]map[string]any `yaml:"volumes"`
	}
	text := os.Expand(string(b), func(k string) string {
		k, def, _ := strings.Cut(k, ":-")
		if v := vars[k]; v != "" {
			return v
		}
		return def
	})
	if err := yaml.Unmarshal([]byte(text), &in); err != nil {
		line, rest, _ := strings.Cut(strings.TrimPrefix(err.Error(), "["), ":")
		_, rest, _ = strings.Cut(rest, "] ")
		rest, _, _ = strings.Cut(rest, "\n")
		return nil, fmt.Errorf("line %s: %s", line, rest)
	}
	services := map[string]any{}
	for n, sv := range in.Services {
		if len(demoList(sv["profiles"])) > 0 {
			continue // switched off
		}
		if sv["image"] == nil {
			return nil, fmt.Errorf("service %q has neither an image nor a build context specified", n)
		}
		out := map[string]any{"image": sv["image"], "environment": demoEnv(sv, vars)}
		for _, k := range []string{"container_name", "privileged", "network_mode", "pid", "command", "mem_limit", "cpus"} {
			if sv[k] != nil {
				out[k] = sv[k]
			}
		}
		var ports, volumes []any
		list, _ := sv["ports"].([]any)
		for _, p := range list {
			at, proto, _ := strings.Cut(fmt.Sprint(p), "/")
			f := strings.Split(at, ":")
			target, _ := strconv.Atoi(f[len(f)-1])
			v := map[string]any{"target": target, "protocol": "tcp"}
			if proto != "" {
				v["protocol"] = proto
			}
			if len(f) > 1 {
				v["published"] = f[len(f)-2]
			}
			if len(f) > 2 {
				v["host_ip"] = f[0]
			}
			ports = append(ports, v)
		}
		list, _ = sv["volumes"].([]any)
		for _, p := range list {
			f := strings.Split(fmt.Sprint(p), ":")
			v := map[string]any{"type": "volume", "source": f[0], "target": f[min(1, len(f)-1)], "read_only": len(f) > 2 && f[2] == "ro"}
			if strings.HasPrefix(f[0], ".") {
				f[0] = filepath.Join(dir, f[0])
			}
			if strings.HasPrefix(f[0], "/") {
				v["type"], v["source"] = "bind", f[0]
			}
			volumes = append(volumes, v)
		}
		out["ports"], out["volumes"] = ports, volumes
		services[n] = out
	}
	volumes := map[string]any{}
	for n, v := range in.Volumes {
		out := map[string]any{"name": stack + "_" + n}
		for k, set := range v {
			out[k] = set
		}
		if v["external"] == true && v["name"] == nil {
			out["name"] = n
		}
		volumes[n] = out
	}
	return map[string]any{"services": services, "volumes": volumes}, nil
}

func demoEnv(sv map[string]any, vars map[string]string) map[string]any {
	out := map[string]any{}
	if sv["env_file"] != nil {
		for k, v := range vars {
			out[k] = v
		}
	}
	switch e := sv["environment"].(type) {
	case map[string]any:
		for k, v := range e {
			out[k] = fmt.Sprint(v)
		}
	case []any:
		for _, l := range e {
			k, v, _ := strings.Cut(fmt.Sprint(l), "=")
			out[k] = v
		}
	}
	return out
}

func demoList(v any) []any {
	l, _ := v.([]any)
	return l
}

func (*demoCompose) Has(string) bool { return false }
func (*demoCompose) Forget(string)   {}

// image has the engine hold an image by this name, and says its id.
func (c *demoCompose) image(ref string) string {
	if i := c.f.FindImage(ref); i != nil {
		return i.ID
	}
	return c.put(ref, demoID(ref))
}

func (c *demoCompose) put(ref, digest string) string {
	repo, _, _ := strings.Cut(ref, ":")
	id := "sha256:" + digest
	c.f.Publish(ref, id)
	c.f.PutImage(docker.Image{ID: id, Tags: []string{ref}, Digests: []string{repo + "@" + id}, Size: 40<<20 + int64(len(ref))*9<<20, Created: time.Now().Add(-240 * time.Hour).Unix()})
	return id
}

// retag moves a name to the image from, an id or another name.
func (c *demoCompose) retag(from, to string) {
	i := c.f.FindImage(from)
	if i == nil {
		i = &docker.Image{ID: from, Size: 400 << 20, Created: time.Now().Add(-480 * time.Hour).Unix()}
	}
	i.Tags = append(slices.Clone(i.Tags), to)
	c.f.PutImage(*i)
}

// Stream runs `up` and `down` at a pace that can be watched.
func (c *demoCompose) Stream(_ context.Context, _ string, argv []string, line func(string), _ func(int)) error {
	say := func(format string, a ...any) {
		line(fmt.Sprintf(format, a...))
		time.Sleep(DemoPace)
	}
	if i := slices.Index(argv, "pull"); i > 0 && argv[i-1] == "docker" {
		ref := argv[i+1]
		say("Pulling %s", ref)
		if strings.HasPrefix(ref, "missing") {
			say("Error response from daemon: pull access denied for %s, repository does not exist or may require 'docker login'", ref)
			return errors.New("exit status 1")
		}
		c.image(ref)
		say("Status: Downloaded newer image for %s", ref)
		return nil
	}
	if i := slices.Index(argv, snapshotScript); i > 0 {
		say("Snapshot of %s", argv[i+4])
	}
	pairs := func(i int) []string { // of updateScript and backScript
		n, _ := strconv.Atoi(argv[i+2])
		return argv[i+3 : i+3+2*n]
	}
	update, back := slices.Index(argv, updateScript), slices.Index(argv, backScript)
	if update > 0 || back > 0 {
		argv = append(slices.Clone(argv), "up")
	}
	stack, file, verb := demoArgs(argv)
	if verb[0] == "down" {
		say("Network %s_default Removing", stack)
		c.f.Drop(func(d docker.Container) bool { return d.Labels[labelProject] == stack })
		say("Network %s_default Removed", stack)
		return nil
	}
	m, err := demoModel(file, stack)
	if err != nil {
		return err
	}
	if slices.Contains(argv, "pull") {
		for _, sv := range m["services"].(map[string]any) {
			ref := fmt.Sprint(sv.(map[string]any)["image"])
			say("Image %s Pulling", ref)
			c.image(ref)
			say("Image %s Pulled", ref)
		}
		return nil
	}
	c.demoVolumes(m, stack)
	made := slices.Contains(verb, "--no-start")
	if i := slices.Index(argv, takeOverScript); i > 0 {
		old := argv[i+3]
		say("Stopping %s", old)
		c.f.Drop(func(d docker.Container) bool { return name(d) == old })
	}
	services := m["services"].(map[string]any)
	if update > 0 {
		p := pairs(update)
		for i := 0; i < len(p); i += 2 {
			_, sv, _ := strings.Cut(p[i+1], ".")
			ref := fmt.Sprint(services[sv].(map[string]any)["image"])
			say("Image %s Pulling", ref)
			c.put(ref, strings.TrimPrefix(c.f.Published(ref), "sha256:"))
			c.retag(p[i], p[i+1])
		}
	}
	if back > 0 {
		p := pairs(back)
		for i := 0; i < len(p); i += 2 {
			c.retag(p[i], p[i+1])
		}
	}
	ids := map[string]string{} // Drop holds the engine: look these up first
	for _, sv := range services {
		ref := fmt.Sprint(sv.(map[string]any)["image"])
		ids[ref] = c.image(ref)
	}
	c.f.Drop(func(d docker.Container) bool {
		sv, ok := services[d.Labels[labelService]]
		return d.Labels[labelProject] == stack && (!ok || demoHash(sv) != d.Labels[labelHash] || ids[d.Image] != d.ImageID)
	})
	for n, v := range services {
		sv := v.(map[string]any)
		name := stack + "-" + n + "-1"
		if s, ok := sv["container_name"].(string); ok {
			name = s
		}
		say("Image %v Pulling", sv["image"])
		say("Image %v Pulled", sv["image"])
		d := demo{name: name, service: n, image: fmt.Sprint(sv["image"]), stack: stack, dir: filepath.Dir(file), hash: demoHash(sv), state: "running", status: "Up 1 second", cmd: []string{"run"}}
		for k, v := range sv["environment"].(map[string]any) {
			d.env = append(d.env, fmt.Sprintf("%s=%v", k, v))
		}
		slices.Sort(d.env)
		for _, p := range demoList(sv["ports"]) {
			p := p.(map[string]any)
			host, _ := strconv.Atoi(fmt.Sprint(p["published"]))
			port, _ := strconv.Atoi(fmt.Sprint(p["target"]))
			d.ports = append(d.ports, docker.Port{IP: "0.0.0.0", PrivatePort: port, PublicPort: host, Type: fmt.Sprint(p["protocol"])})
		}
		for _, p := range demoList(sv["volumes"]) {
			p := p.(map[string]any)
			src := fmt.Sprint(p["source"])
			d.mounts = append(d.mounts, docker.Mount{Type: fmt.Sprint(p["type"]), Name: src, Source: src, Destination: fmt.Sprint(p["target"]), RW: p["read_only"] != true})
		}
		d.imageID = c.image(d.image)
		for i, v := range d.mounts {
			if v.Type == "volume" {
				d.mounts[i].Name = demoVolumeName(m, v.Name)
			} else if !made {
				c.disk.fill(v.Source)
			}
		}
		if made {
			d.state, d.status = "created", "Created"
			c.f.Put(d.entry(), d.record())
			say("Container %s Created", name)
			continue
		}
		c.f.Put(d.entry(), d.record())
		c.f.Write(demoID(name), demoTime(time.Now()), "starting "+name)
		say("Container %s Started", name)
	}
	return nil
}

func demoVolumeName(m map[string]any, key string) string {
	if v, ok := m["volumes"].(map[string]any)[key].(map[string]any); ok {
		return fmt.Sprint(v["name"])
	}
	return key
}

// DemoPace is the pause between two lines of a demo deploy.
var DemoPace = 400 * time.Millisecond
