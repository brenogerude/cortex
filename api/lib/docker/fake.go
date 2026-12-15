// lib/docker/fake.go - an in-memory engine for tests and SYSTEM_MOCK: the
// real client talks HTTP to it over a pipe, so only the engine is fake.
package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
)

// Fake is an engine holding Records (each container's inspect record beside
// its list entry).
type Fake struct {
	API string // its API version

	mu      sync.Mutex
	list    []Container
	records map[string]any
	watch   map[chan string]bool
	paths   []string
	conns   chan net.Conn
}

// NewFake starts an empty engine speaking API version api.
func NewFake(api string) *Fake {
	f := &Fake{API: api, records: map[string]any{}, watch: map[chan string]bool{}, conns: make(chan net.Conn)}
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
		answer(http.StatusOK, Version{Version: "29.10.2", API: f.API})
		return
	}
	path, ok := strings.CutPrefix(r.URL.Path, "/v")
	ver, path, cut := strings.Cut(path, "/")
	if !ok || !cut || olderAPI(f.API, ver) {
		answer(http.StatusBadRequest, map[string]string{"message": fmt.Sprintf("client version %s is too new. Maximum supported API version is %s", ver, f.API)})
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
	case strings.HasPrefix(path, "containers/") && strings.HasSuffix(path, "/json"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "containers/"), "/json")
		f.mu.Lock()
		rec, found := f.records[id]
		f.mu.Unlock()
		if !found {
			answer(http.StatusNotFound, map[string]string{"message": "No such container: " + id})
			return
		}
		answer(http.StatusOK, rec)
	default:
		answer(http.StatusNotFound, map[string]string{"message": "page not found"})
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
