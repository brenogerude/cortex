// internal/containers/demo_move.go - the demo machine's folders, and copies
// between two of them: the questions a move asks a real machine's shell,
// answered from what the demo containers mount.
package containers

import (
	"context"
	"fmt"
	"hash/fnv"
	"maps"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"cortex/api/lib/docker"
)

// demoDisk is the folders of a demo machine.
type demoDisk struct {
	mu  sync.Mutex
	has map[string]bool // folders that were made; true: with files in them
}

// folders lists every folder there is, with what they are in.
func (d *demoDisk) folders() map[string]bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := map[string]bool{"/": true, "/mnt": true, "/mnt/pool": true, "/mnt/pool/apps": true, "/srv": true, "/dev/dri": true}
	for p := range d.has {
		for ; p != "/"; p = path.Dir(p) {
			out[p] = true
		}
	}
	return out
}

func (d *demoDisk) fill(p string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.has[strings.TrimSuffix(p, "/")] = true
}

// answer is what a command of folders.go prints; false: it is
// not one.
func (d *demoDisk) answer(argv []string) (string, bool) {
	last := argv[len(argv)-1]
	switch {
	case slices.Contains(argv, lookScript):
		kind, n := "none", 0
		for p := range d.folders() {
			if p == last {
				kind = "dir"
			} else if path.Dir(p) == last {
				n++
			}
		}
		d.mu.Lock()
		if d.has[last] {
			n += 12
		}
		d.mu.Unlock()
		mount, free := "/", 60<<20
		if within(last, "/mnt/pool") {
			mount, free = "/mnt/pool", 3<<30
		}
		return fmt.Sprintf("%s\t%d\t%d\t%s\t%s\n", kind, n, free, mount, last), true
	case argv[0] == "mkdir":
		d.mu.Lock()
		d.has[last] = d.has[last]
		d.mu.Unlock()
		return "", true
	case argv[0] == "rm":
		d.mu.Lock()
		maps.DeleteFunc(d.has, func(p string, _ bool) bool { return within(p, last) })
		d.mu.Unlock()
		return "", true
	case argv[0] == "du":
		h := fnv.New32a()
		_, _ = h.Write([]byte(last))
		return fmt.Sprintf("%d\t%s\n", 90<<10+h.Sum32()%(6<<20), last), true
	case argv[0] == "find":
		var out []string
		for p := range d.folders() {
			if p != "/" && path.Dir(p) == argv[2] {
				out = append(out, p)
			}
		}
		return strings.Join(out, "\n"), true
	}
	return "", false
}

// demoCopier copies nothing, at a pace that can be watched.
type demoCopier struct{ d *demoDisk }

func (c demoCopier) Send(ctx context.Context, _ string, _ bool, w Wire) error {
	const steps, size = 12, int64(2400 << 20)
	if err := w.Send(nil, &CopyNote{Args: []string{"demo"}}); err != nil {
		return err
	}
	for i := 1; i <= steps; i++ {
		if err := w.Send(nil, &CopyNote{At: &CopyProgress{Bytes: size * int64(i) / steps, Pct: 100 * i / steps, Rate: "112.40MB/s", Left: fmt.Sprintf("0:00:%02d", steps-i)}}); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(DemoPace / 2):
		}
	}
	if err := w.Send(nil, &CopyNote{End: true}); err != nil {
		return err
	}
	_, _, err := w.Recv()
	return err
}

func (c demoCopier) Receive(_ context.Context, dst string, _ bool, w Wire) error {
	for {
		_, note, err := w.Recv()
		if err != nil {
			return err
		}
		if note != nil && note.End {
			c.d.fill(dst)
			code := 0
			return w.Send(nil, &CopyNote{Code: &code})
		}
	}
}

// demoVolumes makes the volumes a stack names.
func (c *demoCompose) demoVolumes(m map[string]any, stack string) {
	list, _ := m["volumes"].(map[string]any)
	for _, v := range list {
		n := fmt.Sprint(v.(map[string]any)["name"])
		c.f.PutVolume(docker.Volume{Name: n, Driver: "local", Path: "/var/lib/docker/volumes/" + n + "/_data", CreatedAt: time.Now().UTC().Format(time.RFC3339), Labels: map[string]string{labelProject: stack}})
	}
}
