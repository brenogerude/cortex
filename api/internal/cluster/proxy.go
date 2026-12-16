// internal/cluster/proxy.go - the remote driver: an API request for a
// capability this master does not run goes to the agent serving it.
package cluster

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/capability"
	"cortex/api/pkg/shared/node"
	"cortex/api/pkg/shared/rpc"
)

// maxBody bounds a forwarded request body.
const maxBody = 8 << 20

// Owns reports whether path belongs to a capability this master serves
// through an agent (linked or not).
func (s *Service) Owns(path string) bool {
	c := capability.Owner(path)
	return c != "" && !s.d.Caps.Local(c)
}

// Forward sends the request to the default agent of its capability and
// writes its answer.
func (s *Service) Forward(c *gin.Context) {
	capName := capability.Owner(c.Request.URL.Path)
	cl, agent, ok := s.client(capName)
	if !ok {
		msg := string(capName) + " runs on a remote agent and none is linked"
		if agent != "" {
			msg = string(capName) + " runs on agent " + agent + ", which is offline"
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": msg})
		return
	}
	s.call(c, cl, agent)
}

// Targets reports whether a request naming node must go to an agent: the
// name is an agent's and path is a node-scoped one (core, baseline or a
// capability). The master's own node and master-only paths stay here.
func (s *Service) Targets(name, path string) bool {
	k := capability.KindOf(path)
	return name != "" && name != rpc.LocalNode && k != capability.MasterOnly && k != capability.Internal
}

// ForwardTo sends the request to the named agent, if it serves the path.
func (s *Service) ForwardTo(name string, c *gin.Context) {
	cl, info, online := s.clientFor(name)
	switch {
	case info == nil:
		c.JSON(http.StatusNotFound, gin.H{"error": "no node named " + name})
	case !capability.Serves(info.Capabilities, info.Baseline, c.Request.URL.Path):
		c.JSON(http.StatusNotFound, gin.H{"error": "node " + name + " does not serve " + c.Request.URL.Path})
	case !online:
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "node " + name + " is " + info.State})
	default:
		s.call(c, cl, name)
	}
}

// call runs the request on an agent (Relay).
func (s *Service) call(c *gin.Context, cl *rpc.Client, agent string) { Relay(c, cl, agent) }

// Relay runs a browser request on the daemon behind cl and writes its
// answer; a live stream (a .../stream path, SSE) goes through stream. The
// master uses it for its agents, a node's core for the modules beside it.
func Relay(c *gin.Context, cl *rpc.Client, agent string) {
	if strings.HasSuffix(c.Request.URL.Path, "/stream") {
		stream(c, cl, agent)
		return
	}
	if strings.EqualFold(c.GetHeader("Upgrade"), "websocket") {
		attach(c, cl, agent)
		return
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxBody+1))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "read body: " + err.Error()})
		return
	}
	if int64(len(body)) > int64(maxBody) {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "request body too large"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Minute)
	defer cancel()
	rep, err := cl.Call(ctx, &rpc.CallRequest{Method: c.Request.Method, Path: stripNode(c.Request.URL),
		ContentType: c.GetHeader("Content-Type"), Body: body, From: c.ClientIP()})
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "agent " + agent + ": " + err.Error()})
		return
	}
	ct := rep.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	c.Header("X-Cortex-Agent", agent)
	c.Data(rep.Status, ct, rep.Body)
}

// stream relays a daemon's live stream to the browser, chunk by chunk, until
// either side hangs up: the browser leaving cancels the gRPC stream, which
// ends the daemon's handler.
func stream(c *gin.Context, cl *rpc.Client, agent string) {
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	rs, err := cl.Stream(ctx, &rpc.CallRequest{Method: c.Request.Method, Path: stripNode(c.Request.URL), From: c.ClientIP()})
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "agent " + agent + ": " + err.Error()})
		return
	}
	started := false
	for {
		ch, err := rs.Recv()
		if err != nil {
			if !started {
				c.JSON(http.StatusBadGateway, gin.H{"error": "agent " + agent + ": " + err.Error()})
			}
			return
		}
		if !started {
			started = true
			ct := ch.ContentType
			if ct == "" {
				ct = "text/event-stream"
			}
			c.Header("Content-Type", ct)
			c.Header("Cache-Control", "no-cache")
			c.Header("X-Cortex-Agent", agent)
			st := ch.Status
			if st == 0 {
				st = http.StatusOK
			}
			c.Status(st)
		}
		if len(ch.Data) > 0 {
			if _, err := c.Writer.Write(ch.Data); err != nil {
				return
			}
		}
		c.Writer.Flush()
	}
}

// stripNode is the request URI without the node query parameter.
func stripNode(u *url.URL) string {
	q := u.Query()
	if !q.Has("node") {
		return u.RequestURI()
	}
	q.Del("node")
	v := *u
	v.RawQuery = q.Encode()
	return v.RequestURI()
}

// Get reads path from the default daemon serving c (GET, JSON). ok is false
// when none answers.
func (s *Service) Get(ctx context.Context, c node.Capability, path string) (body []byte, ok bool, err error) {
	cl, agent, online := s.client(c)
	if cl == nil || !online {
		return nil, false, nil
	}
	rep, err := cl.Call(ctx, &rpc.CallRequest{Method: http.MethodGet, Path: path})
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", agent, err)
	}
	if rep.Status != http.StatusOK {
		return nil, false, fmt.Errorf("%s: GET %s: %d", agent, path, rep.Status)
	}
	return rep.Body, true, nil
}
