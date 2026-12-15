// internal/httpapi/agents.go - the master's agents: list, link, unlink, and
// the remote driver hook that forwards a remote capability's requests.
package httpapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/capability"
	"cortex/api/internal/cluster"
	"cortex/api/internal/types"
	"cortex/api/internal/webserver"
)

// ClusterService is the master's cluster (cluster.Service).
type ClusterService interface {
	List() types.AgentsData
	Link(ctx context.Context, req types.AgentLinkRequest) (types.AgentsData, error)
	Unlink(ctx context.Context, name string) (types.AgentsData, error)
	UnlinkNode(ctx context.Context, node string) (types.AgentsData, error)
	UpdateNode(ctx context.Context, node, base, pin string) (types.NodeUpdate, error)
	RemoveService(ctx context.Context, node, name string) (types.AgentsData, error)
	AddService(ctx context.Context, node, module, base, pin string) (types.AgentsData, error)
	RenameNode(ctx context.Context, node, hostname string) (types.AgentsData, error)
	RefreshSpecs(ctx context.Context, node string) (types.AgentsData, error)
	PowerNode(ctx context.Context, node, action string) error
	// Owns reports whether an API path belongs to a capability served by an
	// agent; Forward sends such a request to it.
	Owns(path string) bool
	Forward(c *gin.Context)
	// Nodes lists the master's node and every agent; Targets reports whether
	// a request naming a node goes to that agent, and ForwardTo sends it.
	Nodes() types.NodesData
	Targets(name, path string) bool
	ForwardTo(name string, c *gin.Context)
	// SyncStatus is each daemon's state against the master's copy; Restore
	// sends the copy of one dataset back to a daemon.
	SyncStatus() types.SyncStatus
	Restore(ctx context.Context, name, dataset string) (types.NodeSync, error)
}

// LocalModules is a joined node's core relaying to the modules installed on
// its own machine (a master uses ClusterService instead): Owns reports
// whether an API path belongs to one of them, Forward sends it there.
type LocalModules interface {
	Owns(path string) bool
	Forward(c *gin.Context)
}

// WithLocalModules lets a node's core serve its modules' pages in its own
// web UI.
func WithLocalModules(m LocalModules) Option { return func(h *handlers) { h.localMods = m } }

// NodeHeader names the node a request is for (the UI's node selector); the
// node query parameter does the same for an EventSource, which cannot set
// headers. Absent, or "local", means this master.
const NodeHeader = "X-Cortex-Node"

// LocalNode names the master's own node in NodeHeader (rpc.LocalNode).
const LocalNode = "local"

// nodeTarget runs after the session gate: a request naming an agent node is
// forwarded to it before any local route sees it.
func (h *handlers) nodeTarget(c *gin.Context) {
	if h.cluster == nil {
		return
	}
	name := c.GetHeader(NodeHeader)
	if name == "" {
		name = c.Query("node")
	}
	if !h.cluster.Targets(name, c.Request.URL.Path) {
		return
	}
	h.cluster.ForwardTo(name, c)
	c.Abort()
}

// clusterJoin adds machines that join by themselves (cluster/join.go).
// Optional, so a cluster without it serves no join routes.
type clusterJoin interface {
	CreateJoin(req types.JoinRequest, base, pin string) (types.JoinTicket, error)
	JoinScript(token, base string) (string, error)
	JoinBinary(token, unit, arch string) (string, error)
	JoinSums(token string) (map[string]string, error)
	ClaimJoin(ctx context.Context, token, ip string, claim types.JoinClaim) (types.JoinBundle, error)
}

// WithCertPin gives join commands the pin of the public key this master
// serves over https (webserver.Server.CertPin; "" behind a proxy), so a new
// node trusts a self-made certificate by its key and nothing else.
func WithCertPin(pin func() string) Option { return func(h *handlers) { h.certPin = pin } }

// joinPin is the pin a join command created over r carries: none over http
// or without WithCertPin.
func (h *handlers) joinPin(r *http.Request) string {
	if h.certPin == nil || webserver.Scheme(r) != "https" {
		return ""
	}
	return h.certPin()
}

// masterURL is this master as the browser (or a joining machine) reached it,
// through a trusted reverse proxy included (webserver.Scheme, webserver.Host).
func masterURL(c *gin.Context) string {
	return webserver.Scheme(c.Request) + "://" + webserver.Host(c.Request)
}

// registerJoin mounts the routes a joining machine calls. They sit outside
// the session gate: the one-time token in the path is the credential, and
// every route refuses a used or expired one.
func registerJoin(r *gin.Engine, h *handlers) {
	j, ok := h.cluster.(clusterJoin)
	if !ok {
		return
	}
	fail := func(c *gin.Context, err error) {
		switch {
		case errors.Is(err, cluster.ErrJoinGone):
			c.JSON(http.StatusGone, gin.H{"error": err.Error()})
		case errors.Is(err, cluster.ErrInvalid):
			c.JSON(http.StatusBadRequest, gin.H{"error": strings.TrimPrefix(err.Error(), cluster.ErrInvalid.Error()+": ")})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		}
	}
	r.GET("/api/join/:token/install.sh", func(c *gin.Context) {
		sh, err := j.JoinScript(c.Param("token"), masterURL(c))
		if err != nil {
			// The script goes to sh, and curl -f would swallow an error
			// status: answer 200 with a script that prints why and fails.
			c.String(http.StatusOK, "echo 'cortex: %s' >&2; exit 1\n", strings.ReplaceAll(err.Error(), "'", ""))
			return
		}
		c.Data(http.StatusOK, "text/x-shellscript; charset=utf-8", []byte(sh))
	})
	// The sha256 of every program the token may download, by
	// "<unit>/<arch>": the node checks each download against it.
	r.GET("/api/join/:token/sums", func(c *gin.Context) {
		v, err := j.JoinSums(c.Param("token"))
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, v)
	})
	r.GET("/api/join/:token/bin/:unit/:arch", func(c *gin.Context) {
		p, err := j.JoinBinary(c.Param("token"), c.Param("unit"), c.Param("arch"))
		if err != nil {
			fail(c, err)
			return
		}
		c.FileAttachment(p, c.Param("unit"))
	})
	r.POST("/api/join/:token/claim", func(c *gin.Context) {
		var claim types.JoinClaim
		if err := c.ShouldBindJSON(&claim); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		// The address the master dials back: the TCP peer, never a header
		// a client could set.
		ip, _, _ := net.SplitHostPort(c.Request.RemoteAddr)
		v, err := j.ClaimJoin(c.Request.Context(), c.Param("token"), ip, claim)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, v)
	})
}

// WithCluster mounts the Agents routes and forwards remote capabilities.
func WithCluster(s ClusterService) Option { return func(h *handlers) { h.cluster = s } }

func registerAgents(api *gin.RouterGroup, h *handlers) {
	cl := h.cluster
	if cl == nil {
		return
	}
	api.GET("/agents", func(c *gin.Context) { c.JSON(http.StatusOK, cl.List()) })
	api.GET("/nodes", func(c *gin.Context) { c.JSON(http.StatusOK, cl.Nodes()) })
	api.GET("/sync-status", func(c *gin.Context) { c.JSON(http.StatusOK, cl.SyncStatus()) })
	api.POST("/nodes/:name/restore/:dataset", func(c *gin.Context) {
		v, err := cl.Restore(c.Request.Context(), c.Param("name"), c.Param("dataset"))
		switch {
		case errors.Is(err, cluster.ErrNoCopy):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, cluster.ErrInvalid):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case err != nil:
			c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		default:
			c.JSON(http.StatusOK, v)
		}
	})
	api.POST("/agents", func(c *gin.Context) {
		var req types.AgentLinkRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := cl.Link(c.Request.Context(), req)
		respondAgents(c, v, err)
	})
	if j, ok := cl.(clusterJoin); ok {
		api.POST("/agents/join", func(c *gin.Context) {
			var req types.JoinRequest
			if err := c.ShouldBindJSON(&req); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
				return
			}
			v, err := j.CreateJoin(req, masterURL(c), h.joinPin(c.Request))
			switch {
			case errors.Is(err, cluster.ErrInvalid):
				c.JSON(http.StatusBadRequest, gin.H{"error": strings.TrimPrefix(err.Error(), cluster.ErrInvalid.Error()+": ")})
			case err != nil:
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			default:
				c.JSON(http.StatusOK, v)
			}
		})
	}
	// A whole instance: its core and every module daemon of it.
	api.DELETE("/nodes/:name", func(c *gin.Context) {
		v, err := cl.UnlinkNode(c.Request.Context(), c.Param("name"))
		respondAgents(c, v, err)
	})
	// Reinstall an instance's programs from this master over the channel it
	// already has (cluster/update.go), then restart it.
	api.POST("/nodes/:name/update", func(c *gin.Context) {
		v, err := cl.UpdateNode(c.Request.Context(), c.Param("name"), masterURL(c), h.joinPin(c.Request))
		switch {
		case errors.Is(err, cluster.ErrNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, cluster.ErrInvalid):
			c.JSON(http.StatusBadRequest, gin.H{"error": strings.TrimPrefix(err.Error(), cluster.ErrInvalid.Error()+": ")})
		case err != nil:
			c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		default:
			c.JSON(http.StatusOK, v)
		}
	})
	// One module of an instance ("local": the master's own host).
	api.DELETE("/nodes/:name/services/:service", func(c *gin.Context) {
		v, err := cl.RemoveService(c.Request.Context(), c.Param("name"), c.Param("service"))
		respondAgents(c, v, err)
	})
	api.POST("/nodes/:name/services", func(c *gin.Context) {
		var req types.ServiceAdd
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := cl.AddService(c.Request.Context(), c.Param("name"), req.Module, masterURL(c), h.joinPin(c.Request))
		respondAgents(c, v, err)
	})
	// The machine of an instance, renamed (a core feature: any instance).
	api.PUT("/nodes/:name/hostname", func(c *gin.Context) {
		var req types.HostnameRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := cl.RenameNode(c.Request.Context(), c.Param("name"), req.Hostname)
		respondAgents(c, v, err)
	})
	// The machine of an instance, restarted or shut down (a core feature).
	api.POST("/nodes/:name/power", func(c *gin.Context) {
		var req types.PowerRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		if err := cl.PowerNode(c.Request.Context(), c.Param("name"), req.Action); err != nil {
			respondAgents(c, types.AgentsData{}, err)
			return
		}
		c.JSON(http.StatusAccepted, req)
	})
	// What the machine of an instance is, probed again (kept otherwise).
	api.POST("/nodes/:name/specs", func(c *gin.Context) {
		v, err := cl.RefreshSpecs(c.Request.Context(), c.Param("name"))
		respondAgents(c, v, err)
	})
}

func respondAgents(c *gin.Context, v types.AgentsData, err error) {
	switch {
	case errors.Is(err, cluster.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": strings.TrimPrefix(err.Error(), cluster.ErrInvalid.Error()+": ")})
	case errors.Is(err, cluster.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case err != nil:
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
	default:
		c.JSON(http.StatusOK, v)
	}
}

// remoteAPI handles an /api path no local route matched: a request naming an
// agent node, or a remote capability's request, goes to its agent (behind
// the same session gate); on a node's core, a module's request goes to the
// module beside it; anything else is a 404.
func (h *handlers) remoteAPI(gate gin.HandlerFunc) func(c *gin.Context) bool {
	return func(c *gin.Context) bool {
		if h.cluster == nil {
			if h.localMods == nil || !h.localMods.Owns(c.Request.URL.Path) {
				return false
			}
			gate(c)
			if !c.IsAborted() {
				h.localMods.Forward(c)
			}
			return true
		}
		name := c.GetHeader(NodeHeader)
		if name == "" {
			name = c.Query("node")
		}
		targeted := h.cluster.Targets(name, c.Request.URL.Path)
		if !targeted && !h.cluster.Owns(c.Request.URL.Path) {
			return false
		}
		gate(c)
		if c.IsAborted() {
			return true
		}
		// A request that names the master's own node is about this host:
		// never hand it to the capability's default agent instead.
		if name == LocalNode {
			c.JSON(http.StatusNotFound, gin.H{"error": "this master does not run " + string(capability.Owner(c.Request.URL.Path))})
			return true
		}
		if targeted {
			h.cluster.ForwardTo(name, c)
		} else {
			h.cluster.Forward(c)
		}
		return true
	}
}
