// internal/containers/demo.go - a machine's worth of containers on the fake
// engine, for SYSTEM_MOCK (dev without Docker): two stacks, one of them
// deployed by Portainer, and a standalone container.
package containers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"cortex/api/lib/docker"
)

type demo struct {
	name, image, stack, dir string
	state, status           string
	exit                    int
	oom                     bool
	netOf                   string // network_mode: container:<name>
	host                    bool
	ports                   []docker.Port
	mounts                  []docker.Mount
	env, cmd                []string
}

func demoID(name string) string {
	h := sha256.Sum256([]byte(name))
	return hex.EncodeToString(h[:])
}

// DemoDeps is a running fake engine holding the demo machine.
func DemoDeps() Deps {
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
		{name: "grafana", image: "grafana/grafana:12.4.0", stack: "monitoring", dir: watch, state: "running", status: "Up 2 hours", ports: both(3000, 3000, "tcp"),
			mounts: []docker.Mount{volume("monitoring_grafana", "/var/lib/grafana")},
			env:    []string{"GF_SECURITY_ADMIN_PASSWORD=demo-grafana-pass", "GF_DATABASE_URL=postgres://grafana:demo-db-pass@db:5432/grafana"}, cmd: []string{"/run.sh"}},
		{name: "monitoring-db", image: "postgres:17-alpine", stack: "monitoring", dir: watch, state: "running", status: "Up 2 hours (health: starting)",
			ports:  []docker.Port{{IP: "127.0.0.1", PrivatePort: 5432, PublicPort: 5432, Type: "tcp"}},
			mounts: []docker.Mount{volume("monitoring_db", "/var/lib/postgresql/data")},
			env:    []string{"POSTGRES_USER=grafana", "POSTGRES_PASSWORD=demo-db-pass"}, cmd: []string{"docker-entrypoint.sh", "postgres"}},
		{name: "prometheus", image: "prom/prometheus:v3.8.0", stack: "monitoring", dir: watch, state: "exited", status: "Exited (137) 20 minutes ago", exit: 137, oom: true,
			mounts: []docker.Mount{volume("monitoring_prometheus", "/prometheus")}, cmd: []string{"/bin/prometheus", "--config.file=/etc/prometheus/prometheus.yml"}},
		{name: "cloudflared", image: "cloudflare/cloudflared:2026.11.1", state: "running", status: "Up 3 weeks",
			cmd: []string{"cloudflared", "tunnel", "run", "--token", "demo-tunnel-token-0001"}},
	} {
		f.Put(d.entry(), d.record())
	}
	return Deps{Client: docker.New(f.Dial), Installed: func() bool { return true }, Stopped: func(context.Context) bool { return false }}
}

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
	c := docker.Container{ID: demoID(d.name), Names: []string{"/" + d.name}, Image: d.image, State: d.state, Status: d.status, Ports: d.ports, Mounts: d.mounts, Labels: map[string]string{}}
	c.HostConfig.NetworkMode = d.mode()
	c.NetworkSettings.Networks = map[string]docker.Endpoint{}
	if d.netOf == "" {
		e := docker.Endpoint{}
		if !d.host && d.state == "running" {
			e.IPAddress = fmt.Sprintf("172.20.0.%d", demoID(d.name)[0])
		}
		c.NetworkSettings.Networks[d.mode()] = e
	}
	if d.stack != "" {
		c.Labels[labelProject], c.Labels[labelService], c.Labels[labelDir] = d.stack, d.name, d.dir
	}
	return c
}

func (d demo) record() map[string]any {
	now := time.Now().UTC()
	state := map[string]any{"Status": d.state, "ExitCode": d.exit, "OOMKilled": d.oom, "StartedAt": now.Add(-demoUp(d.status)).Format(time.RFC3339Nano), "FinishedAt": "0001-01-01T00:00:00Z"}
	if d.state != "running" {
		state["FinishedAt"] = now.Add(-demoUp(d.status) + time.Minute).Format(time.RFC3339Nano)
	}
	return map[string]any{
		"Id": demoID(d.name), "Name": "/" + d.name, "Path": d.cmd[0], "Args": d.cmd[1:], "State": state,
		"Config":     map[string]any{"Image": d.image, "Env": d.env, "Cmd": d.cmd, "Labels": d.entry().Labels},
		"HostConfig": map[string]any{"NetworkMode": d.mode(), "Privileged": false, "RestartPolicy": map[string]any{"Name": "unless-stopped", "MaximumRetryCount": 0}},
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
