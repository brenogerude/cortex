// pkg/shared/base/modproxy.go - a joined node's core is the master of its own
// machine: in its own web UI it serves the modules installed beside it. It
// links each one into its capability registry (so GET /api/node lists it and
// the UI shows its sections), relays the module's API requests to it on its
// unix socket (relay.go), and gives mirrorCards a GET on it.
package base

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/capability"
	"cortex/api/internal/cluster"
	"cortex/api/pkg/shared/node"
	"cortex/api/pkg/shared/rpc"
)

// moduleWatchEvery is how often the core re-checks that its modules answer.
const moduleWatchEvery = 15 * time.Second

// moduleProxy relays to the modules of core node (httpapi.LocalModules).
type moduleProxy struct {
	node   string
	caps   *capability.Registry
	mods   map[node.Capability]bool
	client func(part string) (*rpc.Client, error)
}

func newModuleProxy(nodeName string, caps *capability.Registry, mods []string, client func(part string) (*rpc.Client, error)) *moduleProxy {
	p := &moduleProxy{node: nodeName, caps: caps, mods: map[node.Capability]bool{}, client: client}
	for _, m := range mods {
		p.mods[node.Capability(m)] = true
	}
	return p
}

// part is the daemon name of this node's module serving c.
func (p *moduleProxy) part(c node.Capability) string { return p.node + "-" + string(c) }

// Owns reports whether path belongs to a module installed beside this core.
func (p *moduleProxy) Owns(path string) bool {
	c := capability.Owner(path)
	return c != "" && !p.caps.Local(c) && p.mods[c]
}

// Forward sends the request to the module serving its path.
func (p *moduleProxy) Forward(c *gin.Context) {
	part := p.part(capability.Owner(c.Request.URL.Path))
	cl, err := p.client(part)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": part + " does not answer: " + err.Error()})
		return
	}
	cluster.Relay(c, cl, part)
}

// localModuleOnline reports whether a module serving c, linked by this
// node's core (moduleProxy.refresh), answers: the core's gateway loop yields
// to a running network module as the master's yields to its own networkd.
func localModuleOnline(caps *capability.Registry, c node.Capability) bool {
	_, online := caps.Remote(c)
	return online
}

// getter is a GET on the module serving c, for mirrorCards: !ok (no error)
// while the module does not answer, so the last copy stays.
func (p *moduleProxy) getter(c node.Capability) func(ctx context.Context, path string) ([]byte, bool, error) {
	return func(ctx context.Context, path string) ([]byte, bool, error) {
		part := p.part(c)
		cl, err := p.client(part)
		if err != nil {
			return nil, false, nil
		}
		rep, err := cl.Call(ctx, &rpc.CallRequest{Method: http.MethodGet, Path: path})
		if err != nil {
			return nil, false, fmt.Errorf("%s: %w", part, err)
		}
		if rep.Status != http.StatusOK {
			return nil, false, fmt.Errorf("%s: GET %s: %d", part, path, rep.Status)
		}
		return rep.Body, true, nil
	}
}

// refresh links every module with whether it answers now.
func (p *moduleProxy) refresh(ctx context.Context, status statusFn) {
	for c := range p.mods {
		cctx, cancel := context.WithTimeout(ctx, probeTimeout)
		_, err := status(cctx, p.part(c))
		cancel()
		p.caps.Link(c, p.part(c), err == nil)
	}
}

// watch refreshes the links until ctx ends.
func (p *moduleProxy) watch(ctx context.Context, status statusFn, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		p.refresh(ctx, status)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
