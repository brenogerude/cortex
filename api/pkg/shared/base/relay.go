// pkg/shared/base/relay.go - how a joined node's core reaches its modules.
// The master talks to a joined node's core only: the core relays a call
// naming one of its modules to that module on the module's unix socket,
// whose file mode is the only gate (no certificate on this hop).
package base

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"cortex/api/internal/cluster"
	"cortex/api/pkg/shared/rpc"
)

// daemonRPC is the server options of daemon b named d.name, and the core's
// relay to its modules (nil for any other daemon: a module serves its core
// on a unix socket, where the file mode lets it in).
func daemonRPC(b Binary, d daemonFlags) ([]rpc.ServerOption, *relay) {
	if b.Unit != Core.Unit {
		return nil, nil
	}
	r := newRelay(d.name, d.root)
	return []rpc.ServerOption{rpc.Relay(r.client)}, r
}

// relay keeps one unix-socket connection per module of this node.
type relay struct {
	node string
	// root is the core's own directory (its setup.toml's); each module's is
	// a sibling, <dir>/<node>-<module>.
	root string

	mu      sync.Mutex
	clients map[string]*rpc.Client
}

func newRelay(nodeName, root string) *relay {
	return &relay{node: nodeName, root: root, clients: map[string]*rpc.Client{}}
}

// socket is where module part of this node serves its core: the socket
// under the module's own directory (cluster.LocalSocket); false when part
// is not one of this node's modules.
func (r *relay) socket(part string) (string, bool) {
	mod, ok := strings.CutPrefix(part, r.node+"-")
	if !ok {
		return "", false
	}
	for _, m := range cluster.Modules {
		if m == mod {
			return cluster.LocalSocket(filepath.Join(filepath.Dir(r.root), part), part), true
		}
	}
	return "", false
}

func (r *relay) client(part string) (*rpc.Client, error) {
	sock, ok := r.socket(part)
	if !ok {
		return nil, fmt.Errorf("not a module of node %s", r.node)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if cl := r.clients[part]; cl != nil {
		return cl, nil
	}
	cl, err := rpc.DialLocal(sock)
	if err != nil {
		return nil, err
	}
	r.clients[part] = cl
	return cl, nil
}
