// internal/containers/demo.go - a machine's worth of containers on the fake
// engine, for SYSTEM_MOCK (dev without Docker): two stacks, one of them
// deployed by Portainer, and a standalone container.
package containers

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/docker"
)

type demo struct {
	name, image, stack, dir string
	service                 string // its name when empty
	state, status           string
	exit                    int
	oom                     bool
	netOf                   string // network_mode: container:<name>
	needs                   string // depends_on, as Compose labels it
	host                    bool
	ports                   []docker.Port
	mounts                  []docker.Mount
	env, cmd                []string
	hash                    string
	imageID                 string // the image of that name when empty
}

func demoID(name string) string {
	h := sha256.Sum256([]byte(name))
	return hex.EncodeToString(h[:])
}

// DemoDeps is a running fake engine holding the demo machine; dir keeps the
// settings. other is a second machine, with little on it.
func DemoDeps(dir string, other bool) Deps {
	const media, watch = "/srv/stacks/media", "/data/compose/4"
	both := func(host, port int, proto string) []docker.Port {
		return []docker.Port{{IP: "0.0.0.0", PrivatePort: port, PublicPort: host, Type: proto}, {IP: "::", PrivatePort: port, PublicPort: host, Type: proto}}
	}
	bind := func(src, dst string, rw bool) docker.Mount {
		return docker.Mount{Type: "bind", Source: src, Destination: dst, RW: rw}
	}
	volume := func(name, dst string) docker.Mount {
		return docker.Mount{Type: "volume", Name: name, Source: "/var/lib/docker/volumes/" + name + "/_data", Destination: dst, RW: true}
	}
	f := docker.NewFake("1.57")
	f.NoShell = "cloudflared"
	// The registries have a newer image of these two.
	f.Elsewhere = func(ref string) string {
		if strings.Contains(ref, "missing") {
			return ""
		}
		return "sha256:" + demoID(ref) // what was pulled on another demo machine
	}
	f.Remote = map[string]string{"jellyfin/jellyfin:10.11.4": "sha256:" + demoID("newer jellyfin"), "cloudflare/cloudflared:2026.11.1": "sha256:" + demoID("newer cloudflared")}
	disk := &demoDisk{has: map[string]bool{"/mnt/pool/backup": true}}
	c := &demoCompose{f: f, disk: disk}
	editor, mounts := &demoEditor{dir: filepath.Join(dir, "demo-files")}, map[string][]docker.Mount{}
	editor.behave(f, mounts)
	address := "192.168.1.10"
	if other {
		f.Arch, address = "arm64", "192.168.1.20"
		f.Archs = map[string][]string{"prom/prometheus:v3.8.0": {"amd64"}}
	}
	for _, d := range []demo{
		{name: "gluetun", image: "qmcgaw/gluetun:v3.40", stack: "media", dir: media, state: "running", status: "Up 6 days (healthy)",
			ports: append(both(8085, 8085, "tcp"), both(6881, 6881, "udp")...), mounts: []docker.Mount{bind(media+"/gluetun", "/gluetun", true)},
			env: []string{"TZ=America/Vancouver", "VPN_SERVICE_PROVIDER=protonvpn", "VPN_TYPE=wireguard", "WIREGUARD_PRIVATE_KEY=demo-wireguard-key-0001"}, cmd: []string{"/gluetun-entrypoint"}},
		{name: "jellyfin", image: "jellyfin/jellyfin:10.11.4", stack: "media", dir: media, state: "running", status: "Up 6 days (healthy)", host: true,
			mounts: []docker.Mount{bind(media+"/jellyfin", "/config", true), bind("/mnt/pool/media", "/media", false)},
			env:    []string{"TZ=America/Vancouver"}, cmd: []string{"/jellyfin/jellyfin"}},
		{name: "qbittorrent", image: "lscr.io/linuxserver/qbittorrent:5.1.4", stack: "media", dir: media, state: "running", status: "Up 6 days (unhealthy)", netOf: "gluetun",
			mounts: []docker.Mount{bind(media+"/qbittorrent", "/config", true), bind("/mnt/pool/downloads", "/downloads", true)},
			env:    []string{"PUID=1000", "PGID=1000", "WEBUI_PORT=8085"}, cmd: []string{"/init"}},
		{name: "media-migrate", image: "alpine:3.23", stack: "media", dir: media, state: "exited", status: "Exited (0) 6 days ago", cmd: []string{"sh", "-c", "cp -n /seed/* /config"}},
		{name: "grafana", image: "grafana/grafana:12.4.0", stack: "monitoring", dir: watch, needs: "monitoring-db:service_started:false", state: "running", status: "Up 2 hours", ports: both(3000, 3000, "tcp"),
			mounts: []docker.Mount{volume("monitoring_grafana", "/var/lib/grafana")},
			env:    []string{"GF_SECURITY_ADMIN_PASSWORD=demo-grafana-pass", "GF_DATABASE_URL=postgres://grafana:demo-db-pass@db:5432/grafana"}, cmd: []string{"/run.sh"}},
		{name: "monitoring-db", image: "postgres:17-alpine", stack: "monitoring", dir: watch, state: "running", status: "Up 2 hours (health: starting)",
			ports:  []docker.Port{{IP: "127.0.0.1", PrivatePort: 5432, PublicPort: 5432, Type: "tcp"}},
			mounts: []docker.Mount{volume("monitoring_db", "/var/lib/postgresql/data")},
			env:    []string{"POSTGRES_USER=grafana", "POSTGRES_PASSWORD=demo-db-pass"}, cmd: []string{"docker-entrypoint.sh", "postgres"}},
		{name: "prometheus", image: "prom/prometheus:v3.8.0", stack: "monitoring", dir: watch, state: "exited", status: "Exited (137) 20 minutes ago", exit: 137, oom: true,
			mounts: []docker.Mount{volume("monitoring_prometheus", "/prometheus")}, cmd: []string{"/bin/prometheus", "--config.file=/etc/prometheus/prometheus.yml"}},
		{name: "nginx", image: "nginx:1.29-alpine", state: "running", status: "Up 3 weeks", ports: both(80, 80, "tcp"),
			mounts: []docker.Mount{bind(demoNginx, "/etc/nginx", true), bind("/etc/localtime", "/etc/localtime", false)}, cmd: []string{"nginx", "-g", "daemon off;"}},
		{name: "cloudflared", image: "cloudflare/cloudflared:2026.11.1", state: "running", status: "Up 3 weeks",
			cmd: []string{"cloudflared", "tunnel", "run", "--token", "demo-tunnel-token-0001"}},
	} {
		if other && d.name != "cloudflared" {
			c.f.Publish(d.image, cmp.Or(f.Published(d.image), "sha256:"+demoID(d.image)))
			continue
		}
		c.image(d.image)
		mounts[d.name] = d.mounts
		f.Put(d.entry(), d.record())
		for _, m := range d.mounts {
			disk.fill(m.Source)
		}
		for i, l := range demoLog {
			f.Write(demoID(d.name), demoTime(time.Now().Add(time.Duration(i-len(demoLog))*time.Minute)), fmt.Sprintf(l, d.name))
		}
	}
	c.image("jellyfin/jellyfin:10.10.7")
	f.PutImage(docker.Image{ID: "sha256:" + demoID("untagged"), Size: 730 << 20, Created: time.Now().Add(-900 * time.Hour).Unix()})
	for _, v := range []struct{ name, stack string }{{"monitoring_grafana", "monitoring"}, {"monitoring_db", "monitoring"}, {"monitoring_prometheus", "monitoring"}, {"old_wiki", "wiki"}, {demoID("anonymous"), ""}} {
		if other {
			break
		}
		labels := map[string]string{}
		if v.stack != "" {
			labels[labelProject] = v.stack
		}
		f.PutVolume(docker.Volume{Name: v.name, Driver: "local", Path: "/var/lib/docker/volumes/" + v.name + "/_data", CreatedAt: "2026-09-01T10:00:00Z", Labels: labels})
	}
	for _, n := range []string{"bridge", "host", "none", "media_default", "monitoring_default", "wiki_default"} {
		if other && strings.Contains(n, "_") {
			continue
		}
		v := docker.Network{ID: demoID(n), Name: n, Driver: "bridge", Labels: map[string]string{}}
		if stack, ok := strings.CutSuffix(n, "_default"); ok {
			v.Labels[labelProject] = stack
		}
		if n == "host" || n == "none" {
			v.Driver = strings.Replace(n, "none", "null", 1)
		}
		f.PutNetwork(v)
	}
	go func() {
		for now := range time.Tick(4 * time.Second) {
			f.Write(demoID("gluetun"), demoTime(now), "INFO [healthcheck] healthy!")
			f.Write(demoID("grafana"), demoTime(now.Add(time.Millisecond)), "level=info msg=\"Request Completed\" method=GET status=200")
		}
	}()
	return Deps{Client: docker.New(f.Dial), Dir: dir, Exec: c.exec, Edit: editor.edit, Runner: c, Copier: demoCopier{disk}, Installed: func() bool { return true }, Stopped: func(context.Context) bool { return false }, Host: Host{
		Mounts: func() ([]string, []string) { return []string{"/", "/mnt/pool"}, []string{"/mnt/pool"} },
		Links: func() []types.ServerAddress {
			return []types.ServerAddress{{Address: address, Interface: "eth0"}, {Address: "10.8.0.1", Interface: "wg0", VPN: true}}
		},
		Subvolume: func(p string) (Subvolume, bool) {
			f := strings.Split(p, "/")
			if len(f) < 4 || f[1] != "mnt" {
				return Subvolume{}, false
			}
			return Subvolume{Path: strings.Join(f[:4], "/"), Mount: "/mnt/" + f[2]}, true
		},
	}}
}

// demoLog is what every demo container wrote; %s is its name.
var demoLog = []string{"starting %s", "\x1b[32mINFO\x1b[0m %s: configuration read", "WARN %s: no update check", "%s: ready"}

func demoTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000000000Z") }

func (d demo) mode() string {
	switch {
	case d.host:
		return "host"
	case d.netOf != "":
		return "container:" + demoID(d.netOf)
	case d.stack != "":
		return d.stack + "_default"
	}
	return "bridge"
}

func (d demo) entry() docker.Container {
	c := docker.Container{ID: demoID(d.name), Names: []string{"/" + d.name}, Image: d.image, ImageID: cmp.Or(d.imageID, "sha256:"+demoID(d.image)), State: d.state, Status: d.status, Ports: d.ports, Mounts: d.mounts, Labels: map[string]string{}}
	c.HostConfig.NetworkMode = d.mode()
	c.NetworkSettings.Networks = map[string]docker.Endpoint{}
	if d.netOf == "" {
		e := docker.Endpoint{}
		if !d.host && d.state == "running" {
			e.IPAddress = fmt.Sprintf("172.20.0.%d", demoID(d.name)[0])
		}
		c.NetworkSettings.Networks[d.mode()] = e
	}
	if d.hash != "" {
		c.Labels[labelHash] = d.hash
	}
	if d.stack != "" {
		c.Labels[labelProject], c.Labels[labelService], c.Labels[labelDir] = d.stack, cmp.Or(d.service, d.name), d.dir
		c.Labels[labelDepends] = d.needs
	}
	return c
}

func (d demo) record() map[string]any {
	now := time.Now().UTC()
	state := map[string]any{"Status": d.state, "ExitCode": d.exit, "OOMKilled": d.oom, "StartedAt": now.Add(-demoUp(d.status)).Format(time.RFC3339Nano), "FinishedAt": "0001-01-01T00:00:00Z"}
	if d.state != "running" {
		state["FinishedAt"] = now.Add(-demoUp(d.status) + time.Minute).Format(time.RFC3339Nano)
	}
	bindings := map[string][]map[string]string{}
	for _, p := range d.ports {
		k := fmt.Sprintf("%d/%s", p.PrivatePort, p.Type)
		bindings[k] = append(bindings[k], map[string]string{"HostIp": p.IP, "HostPort": fmt.Sprint(p.PublicPort)})
	}
	return map[string]any{
		"Id": demoID(d.name), "Name": "/" + d.name, "Path": d.cmd[0], "Args": d.cmd[1:], "State": state,
		"Config":     map[string]any{"Image": d.image, "Env": d.env, "Cmd": d.cmd, "Labels": d.entry().Labels},
		"HostConfig": map[string]any{"PortBindings": bindings, "NetworkMode": d.mode(), "Privileged": false, "RestartPolicy": map[string]any{"Name": "unless-stopped", "MaximumRetryCount": 0}},
		"Mounts":     d.mounts,
	}
}

// demoUp is how long ago a demo container started, so the dates of its record
// agree with its status text.
func demoUp(status string) time.Duration {
	const day = 24 * time.Hour
	switch {
	case strings.Contains(status, "weeks"):
		return 21 * day
	case strings.Contains(status, "days"):
		return 6 * day
	case strings.Contains(status, "minutes"):
		return 21 * time.Minute
	}
	return 2 * time.Hour
}
