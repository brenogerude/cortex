// internal/containers/demo_files.go - the files of the demo machine: real
// ones, under its data folder, so the editor does what it does elsewhere.
// Its nginx counts braces, and a container with the word "broken" in one of
// its files does not stay up.
package containers

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"cortex/api/internal/hostfile"
	"cortex/api/lib/docker"
)

const demoNginx = "/srv/stacks/proxy/nginx"

// demoFiles are by server path.
var demoFiles = map[string]string{
	demoNginx + "/nginx.conf": `user nginx;
worker_processes auto;

events {
    worker_connections 1024;
}

http {
    include /etc/nginx/mime.types;
    sendfile on;
    include /etc/nginx/conf.d/*.conf;
}
`,
	demoNginx + "/mime.types":                                    "types {\n    text/html html htm;\n    text/css css;\n}\n",
	demoNginx + "/conf.d/default.conf":                           "server {\n    listen 80;\n    server_name photos.home.example;\n\n    location / {\n        proxy_pass http://192.168.1.10:2283;\n    }\n}\n",
	demoNginx + "/ssl/home.example.key":                          "-----BEGIN " + "PRIVATE KEY-----\ndemo\n",
	demoNginx + "/cache/index.db":                                "SQLite\x00demo",
	"/srv/stacks/media/gluetun/auth.toml":                        "[[roles]]\nname = \"qbittorrent\"\nroutes = [\"GET /v1/publicip/ip\"]\nauth = \"none\"\n",
	"/srv/stacks/media/jellyfin/config/system.xml":               "<?xml version=\"1.0\"?>\n<ServerConfiguration>\n  <LogFileRetentionDays>3</LogFileRetentionDays>\n</ServerConfiguration>\n",
	"/srv/stacks/media/qbittorrent/qBittorrent/qBittorrent.conf": "[Preferences]\nWebUI\\Port=8085\n",
	"/mnt/pool/media/Films/readme.txt":                           "Films go here.\n",
	"/mnt/pool/downloads/readme.txt":                             "Downloads land here.\n",
}

type demoEditor struct {
	dir  string
	once sync.Once
	err  error
}

func (d *demoEditor) at(host string) string { return filepath.Join(d.dir, host) }

// seed writes the files the first time they are asked for.
func (d *demoEditor) seed() {
	if _, err := os.Stat(d.dir); err == nil {
		return
	}
	for p, text := range demoFiles {
		if d.err = os.MkdirAll(filepath.Dir(d.at(p)), 0o755); d.err != nil {
			return
		}
		if d.err = os.WriteFile(d.at(p), []byte(text), 0o644); d.err != nil {
			return
		}
	}
}

func (d *demoEditor) edit(_ context.Context, q hostfile.Request) (hostfile.Answer, error) {
	if d.once.Do(d.seed); d.err != nil {
		return hostfile.Answer{}, d.err
	}
	if err := hostfile.Allowed(q.Root, q.Own); err != nil {
		return hostfile.Answer{Code: hostfile.Refused, Error: err.Error()}, nil
	}
	dir, err := filepath.Abs(d.at(q.Root))
	if err != nil {
		return hostfile.Answer{}, err
	}
	q.Root, q.Own = dir, nil
	return hostfile.Do(q), nil
}

// texts is every file under host as one text.
func (d *demoEditor) texts(host string) string {
	var out strings.Builder
	_ = filepath.WalkDir(d.at(host), func(p string, e fs.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() {
			b, _ := os.ReadFile(p)
			out.Write(b)
		}
		return nil
	})
	return out.String()
}

// behave makes the fake engine's containers mind their files.
func (d *demoEditor) behave(f *docker.Fake, mounts map[string][]docker.Mount) {
	f.Ran = func(string, []string) (string, int) {
		text := d.texts(demoNginx)
		if strings.Count(text, "{") != strings.Count(text, "}") {
			return "nginx: [emerg] unexpected end of file, expecting \"}\" in /etc/nginx/nginx.conf:13\nnginx: configuration file /etc/nginx/nginx.conf test failed\n", 1
		}
		return "nginx: configuration file /etc/nginx/nginx.conf test is successful\n", 0
	}
	f.Dies = func(name string) bool {
		for _, m := range mounts[name] {
			if m.Type == "bind" && strings.Contains(d.texts(m.Source), "broken") {
				return true
			}
		}
		return false
	}
}
