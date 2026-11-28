// internal/cluster/update.go - updating a joined instance in place: the
// master tells the node's core, over the mutual-TLS channel it already has,
// which programs to install (with their sha256) and which of its units to
// restart; the node downloads them with a one-time token. No unlink, no new
// certificates, no lost data.
package cluster

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/types"
	"cortex/api/pkg/shared/rpc"
)

// UpdatePath is the route of a joined node's core that installs an update
// (types.NodeUpdateRequest). Served only on its mutual-TLS engine.
const UpdatePath = "/api/node/update"

// updateTimeout bounds the node's whole download and check of the programs.
const updateTimeout = 5 * time.Minute

// programOf is the program a joined daemon runs: the node's core runs
// cortex-core, a module daemon (<node>-<module>) its module's program.
func programOf(a Agent) string {
	node := nodeOf(a)
	if a.Name == node {
		return unitOf[CoreModule]
	}
	return unitOf[strings.TrimPrefix(a.Name, node+"-")]
}

// RestartOrder puts a node's core unit last. The core restarts its node's
// units itself, and systemctl asks systemd for one unit at a time: once the
// core's own restart starts, systemd stops the core and the systemctl it
// runs, so a unit listed after it would never be asked to restart.
func RestartOrder(node string, units []string) []string {
	own := UnitPrefix + node
	out := make([]string, 0, len(units))
	last := false
	for _, u := range units {
		if u == own {
			last = true
			continue
		}
		out = append(out, u)
	}
	if last {
		out = append(out, own)
	}
	return out
}

// goArch reads the CPU a node reported (uname -m) as a GOARCH name; "" when
// it reported none Cortex is built for.
func goArch(sp *types.HostSpecs) string {
	if sp == nil {
		return ""
	}
	switch sp.Arch {
	case "aarch64", "arm64":
		return "arm64"
	case "x86_64", "amd64":
		return "amd64"
	}
	return ""
}

// sums caches the sha256 of each node program by path, size and mtime: the
// Nodes page asks every few seconds, a deploy replaces the files.
var sums = struct {
	sync.Mutex
	m map[string]sumEntry
}{m: map[string]sumEntry{}}

type sumEntry struct {
	size int64
	mod  time.Time
	sum  string
}

// fileSum is the hex sha256 of the file at path.
func fileSum(path string) (string, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	sums.Lock()
	e, ok := sums.m[path]
	sums.Unlock()
	if ok && e.size == fi.Size() && e.mod.Equal(fi.ModTime()) {
		return e.sum, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	sums.Lock()
	sums.m[path] = sumEntry{size: fi.Size(), mod: fi.ModTime(), sum: sum}
	sums.Unlock()
	return sum, nil
}

// updateAvailable reports whether this master holds a different build of
// program for the node's CPU than the one it runs (build). Unknown builds
// (an old node) and unknown CPUs report false.
func (s *Service) updateAvailable(program string, sp *types.HostSpecs, build string) bool {
	arch := goArch(sp)
	if build == "" || arch == "" || s.d.NodeBinary == nil {
		return false
	}
	path, err := s.d.NodeBinary(program, arch)
	if err != nil {
		return false
	}
	sum, err := fileSum(path)
	return err == nil && sum != build
}

// UpdateNode updates a joined instance in place: every program it runs is
// replaced by this master's build for its CPU, then its units restart. base
// is this master's URL as the browser reached it, where the node downloads
// from (like a join); pin, when set, is the key it must find there. It
// returns once the node holds the checked programs;
// the restart follows, so the instance blinks offline for a few seconds.
func (s *Service) UpdateNode(ctx context.Context, node, base, pin string) (types.NodeUpdate, error) {
	bad := func(f string, args ...any) (types.NodeUpdate, error) {
		return types.NodeUpdate{}, fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(f, args...))
	}
	if !baseRe.MatchString(base) {
		return bad("unusable master address %q", base)
	}
	if s.d.NodeBinary == nil {
		return bad("this master has no node programs")
	}
	s.mu.Lock()
	var parts []Agent
	for _, a := range s.st.Agents {
		if nodeOf(a) == node {
			parts = append(parts, a)
		}
	}
	s.mu.Unlock()
	if len(parts) == 0 {
		return types.NodeUpdate{}, ErrNotFound
	}
	core := ""
	for _, a := range parts {
		if !a.Joined {
			return bad("%s did not join by itself; only a joined instance updates itself", node)
		}
		if a.Name == node {
			core = a.Name
		}
	}
	if core == "" {
		return bad("%s has no core to install the update", node)
	}
	cl, info, ok := s.clientFor(core)
	if !ok {
		return bad("%s is not online", node)
	}
	if info.Build == "" {
		return bad("%s runs a Cortex too old to update itself: unlink it and join it again once", node)
	}
	arch := goArch(info.Specs)
	if arch == "" {
		return bad("%s did not report a CPU Cortex is built for", node)
	}
	out := types.NodeUpdate{Node: node, Programs: []types.NodeProgram{}, Units: []string{}}
	seen := map[string]bool{}
	for _, a := range parts {
		out.Units = append(out.Units, UnitPrefix+a.Name)
		p := programOf(a)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		path, err := s.d.NodeBinary(p, arch)
		if err != nil {
			return types.NodeUpdate{}, err
		}
		sum, err := fileSum(path)
		if err != nil {
			return types.NodeUpdate{}, fmt.Errorf("read %s: %w", path, err)
		}
		out.Programs = append(out.Programs, types.NodeProgram{Unit: p, SHA256: sum})
	}

	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return types.NodeUpdate{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	s.mu.Lock()
	if s.joins == nil {
		s.joins = map[string]*joinTicket{}
	}
	s.joins[token] = &joinTicket{node: node, expires: s.d.Now().Add(JoinTTL), update: true}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.joins, token)
		s.mu.Unlock()
	}()

	out.Units = RestartOrder(node, out.Units)
	body, _ := json.Marshal(types.NodeUpdateRequest{Master: base, Pin: pin, Token: token, Arch: arch, Programs: out.Programs, Units: out.Units})
	cctx, cancel := context.WithTimeout(ctx, updateTimeout)
	defer cancel()
	rep, err := cl.Call(cctx, &rpc.CallRequest{Method: http.MethodPost, Path: UpdatePath, ContentType: "application/json", Body: body})
	if err != nil {
		return types.NodeUpdate{}, callErr("update "+node, err)
	}
	if rep.Status != http.StatusAccepted {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(rep.Body, &e)
		if e.Error == "" {
			e.Error = fmt.Sprintf("it answered %d (a Cortex too old to update itself answers 404: join it again once)", rep.Status)
		}
		return bad("update %s: %s", node, e.Error)
	}
	log.Printf("cluster: updated node %s (%d programs for %s), restarting %s", node, len(out.Programs), arch, strings.Join(out.Units, ", "))
	return out, nil
}
