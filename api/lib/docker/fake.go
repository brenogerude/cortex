// lib/docker/fake.go - an in-memory engine for tests and SYSTEM_MOCK: the
// real client talks HTTP to it over a pipe, so only the engine is fake.
package docker

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Fake is an engine holding Records (each container's inspect record beside
// its list entry).
type Fake struct {
	API string // its API version
	// Remote is the digest the registries have, by image name.
	Remote map[string]string
	// Elsewhere is the digest of a name Remote does not have; nil: none.
	Elsewhere func(ref string) string
	Archs     map[string][]string // the CPU types of an image there
	Arch      string              // of its machine, amd64 when empty
	NoShell   string              // images with this in their name have no shell
	// Ran answers a command run in a container (not a shell); Dies reports a
	// container that ends as soon as it is started.
	Ran  func(name string, argv []string) (out string, code int)
	Dies func(name string) bool

	mu      sync.Mutex
	list    []Container
	records map[string]any
	watch   map[chan string]bool
	paths   []string
	output  map[string][]string // what each container wrote
	conns   chan net.Conn
	execs   []*fakeExec

	images   []Image
	volumes  []Volume
	networks []Network
}

// NewFake starts an empty engine speaking API version api.
func NewFake(api string) *Fake {
	f := &Fake{API: api, records: map[string]any{}, output: map[string][]string{}, watch: map[chan string]bool{}, conns: make(chan net.Conn)}
	go func() { _ = http.Serve(f, f) }()
	return f
}

// Accept, Close and Addr make the engine its own listener.
func (f *Fake) Accept() (net.Conn, error) {
	c, ok := <-f.conns
	if !ok {
		return nil, net.ErrClosed
	}
	return c, nil
}
func (f *Fake) Close() error   { return nil }
func (f *Fake) Addr() net.Addr { return &net.UnixAddr{Name: "fake", Net: "unix"} }

// Dial opens a connection to it.
func (f *Fake) Dial(ctx context.Context) (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case f.conns <- server:
		return client, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Put adds or replaces a container and its inspect record, and tells the
// watchers.
func (f *Fake) Put(c Container, record any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := 0
	for i < len(f.list) && f.list[i].ID != c.ID {
		i++
	}
	if i == len(f.list) {
		f.list = append(f.list, c)
	} else {
		f.list[i] = c
	}
	f.records[c.ID] = record
	f.emit("start")
}

// Drop takes containers out.
func (f *Fake) Drop(gone func(Container) bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list = slices.DeleteFunc(f.list, gone)
	f.emit("destroy")
}

// fakeID is the id of what is made by name.
func fakeID(name string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(name))) }

// Emit sends one event to the watchers.
func (f *Fake) Emit(action string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.emit(action)
}

func (f *Fake) emit(action string) {
	for ch := range f.watch {
		select {
		case ch <- action:
		default:
		}
	}
}

// Watchers is how many event streams are open.
func (f *Fake) Watchers() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.watch)
}

// Paths are the requests it answered, in order.
func (f *Fake) Paths() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.paths...)
}

func (f *Fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.paths = append(f.paths, r.Method+" "+r.URL.Path)
	f.mu.Unlock()
	answer := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	if r.URL.Path == "/version" {
		answer(http.StatusOK, Version{Version: "29.10.2", API: f.API, Arch: cmp.Or(f.Arch, "amd64")})
		return
	}
	path, ok := strings.CutPrefix(r.URL.Path, "/v")
	ver, path, cut := strings.Cut(path, "/")
	if !ok || !cut || olderAPI(f.API, ver) {
		answer(http.StatusBadRequest, map[string]string{"message": fmt.Sprintf("client version %s is too new. Maximum supported API version is %s", ver, f.API)})
		return
	}
	if f.things(w, r, path, answer) {
		return
	}
	switch {
	case path == "containers/json":
		f.mu.Lock()
		list := append([]Container{}, f.list...)
		f.mu.Unlock()
		answer(http.StatusOK, list)
	case path == "events":
		f.events(w, r)
	case strings.HasPrefix(path, "exec/"), strings.HasSuffix(path, "/exec"):
		f.exec(w, r, path, answer)
	case r.Method != http.MethodGet:
		f.change(w, r, strings.TrimPrefix(path, "containers/"), answer)
	case strings.HasSuffix(path, "/logs"):
		f.logs(w, r, strings.TrimSuffix(strings.TrimPrefix(path, "containers/"), "/logs"))
	case strings.HasSuffix(path, "/stats"):
		answer(http.StatusOK, fakeStats(path[len("containers/")], time.Now()))
	case strings.HasPrefix(path, "containers/") && strings.HasSuffix(path, "/json"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "containers/"), "/json")
		f.mu.Lock()
		rec, found := f.records[id]
		b, _ := json.Marshal(rec) // a change rewrites it in place
		f.mu.Unlock()
		if !found {
			answer(http.StatusNotFound, map[string]string{"message": "No such container: " + id})
			return
		}
		answer(http.StatusOK, json.RawMessage(b))
	default:
		answer(http.StatusNotFound, map[string]string{"message": "page not found"})
	}
}

// Write adds a line to a container's output, with its time.
func (f *Fake) Write(id, at, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.output[id] = append(f.output[id], at+" "+text+"\n")
}

// change runs a lifecycle verb the way the engine does: the state and its
// sentence follow, a container that runs is not removed.
func (f *Fake) change(w http.ResponseWriter, r *http.Request, path string, answer func(int, any)) {
	id, verb, _ := strings.Cut(path, "/")
	method := r.Method
	f.mu.Lock()
	defer f.mu.Unlock()
	var update struct{ RestartPolicy map[string]any }
	if verb == "update" {
		_ = json.NewDecoder(r.Body).Decode(&update)
	}
	i := slices.IndexFunc(f.list, func(c Container) bool { return c.ID == id })
	if i < 0 {
		answer(http.StatusNotFound, map[string]string{"message": "No such container: " + id})
		return
	}
	c := &f.list[i]
	runs := c.State == "running"
	switch {
	case verb == "update":
		if rec, ok := f.records[id].(map[string]any); ok {
			h, _ := rec["HostConfig"].(map[string]any)
			if h == nil {
				h = map[string]any{}
				rec["HostConfig"] = h
			}
			h["RestartPolicy"] = update.RestartPolicy
		}
		answer(http.StatusOK, map[string]any{"Warnings": nil})
		return
	case method == http.MethodDelete && runs:
		answer(http.StatusConflict, map[string]string{"message": "cannot remove container: container is running: stop the container before removing or force remove"})
		return
	case method == http.MethodDelete:
		f.list = slices.Delete(f.list, i, i+1)
		delete(f.records, id)
	case verb == "kill" && !runs:
		answer(http.StatusConflict, map[string]string{"message": "cannot kill container: " + id + " is not running"})
		return
	case verb == "start" && runs, verb == "stop" && !runs:
		w.WriteHeader(http.StatusNotModified)
		return
	case verb == "start" || verb == "restart":
		c.State, c.Status = "running", "Up 1 second"
		if f.Dies != nil && f.Dies(strings.TrimPrefix(c.Names[0], "/")) {
			c.State, c.Status = "exited", "Exited (1) 1 second ago"
		}
	case verb == "kill":
		c.State, c.Status = "exited", "Exited (137) 1 second ago"
	default:
		c.State, c.Status = "exited", "Exited (0) 1 second ago"
	}
	if rec, ok := f.records[id].(map[string]any); ok && method != http.MethodDelete {
		if st, ok := rec["State"].(map[string]any); ok {
			st["Running"], st["OOMKilled"] = c.State == "running", false
		}
	}
	f.emit(verb)
	w.WriteHeader(http.StatusNoContent)
}

// logs sends a container's output in the engine's frames, then what is
// written while it runs.
func (f *Fake) logs(w http.ResponseWriter, r *http.Request, id string) {
	sent := 0
	w.WriteHeader(http.StatusOK)
	for first := true; r.Context().Err() == nil; first = false {
		f.mu.Lock()
		out := f.output[id]
		if tail, err := strconv.Atoi(r.URL.Query().Get("tail")); first && err == nil && tail < len(out) {
			sent = len(out) - tail
		}
		if first && r.URL.Query().Has("since") {
			sent = len(out)
		}
		out = out[sent:]
		runs := slices.ContainsFunc(f.list, func(c Container) bool { return c.ID == id && c.State == "running" })
		f.mu.Unlock()
		for _, l := range out {
			head := [8]byte{0: 1}
			binary.BigEndian.PutUint32(head[4:], uint32(len(l)))
			_, _ = w.Write(append(head[:], l...))
		}
		sent += len(out)
		w.(http.Flusher).Flush()
		if !runs {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// fakeStats are counters that grow with the clock, so the figures move; seed
// makes each container its own.
func fakeStats(seed byte, now time.Time) map[string]any {
	k := int64(seed%7) + 1
	ms := now.UnixMilli() % (1 << 32)
	busy := ms*k*10_000 + int64(math.Sin(float64(ms)/9000+float64(k))*float64(k)*4e7)
	return map[string]any{
		"read":         now.UTC(),
		"cpu_stats":    map[string]any{"cpu_usage": map[string]any{"total_usage": busy}, "system_cpu_usage": ms * 4_000_000, "online_cpus": 4},
		"memory_stats": map[string]any{"usage": k*90<<20 + 10<<20, "limit": int64(8) << 30, "stats": map[string]any{"inactive_file": 10 << 20}},
		"networks":     map[string]any{"eth0": map[string]any{"rx_bytes": ms * k * 2, "tx_bytes": ms * k}},
		"blkio_stats":  map[string]any{"io_service_bytes_recursive": []any{map[string]any{"op": "read", "value": ms}, map[string]any{"op": "write", "value": ms * k}}},
		"pids_stats":   map[string]any{"current": 3 * k},
	}
}

func (f *Fake) events(w http.ResponseWriter, r *http.Request) {
	ch := make(chan string, 64)
	f.mu.Lock()
	f.watch[ch] = true
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		delete(f.watch, ch)
		f.mu.Unlock()
	}()
	w.WriteHeader(http.StatusOK)
	fl, _ := w.(http.Flusher)
	fl.Flush()
	for {
		select {
		case a := <-ch:
			_ = json.NewEncoder(w).Encode(map[string]string{"Type": "container", "Action": a})
			fl.Flush()
		case <-r.Context().Done():
			return
		}
	}
}
