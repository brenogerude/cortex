// internal/httpapi/containers.go - the Containers page of the containers
// module (cortex-containersd).
package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/containers"
	"cortex/api/internal/types"
	"cortex/api/pkg/shared/rpc"
)

// ContainersService is what the routes need (containers.Service).
type ContainersService interface {
	Data(ctx context.Context) types.ContainersData
	Detail(ctx context.Context, id string) (types.ContainerDetail, error)
	Secret(ctx context.Context, id, variable string) (types.ContainerSecret, error)
	Subscribe() (<-chan types.ContainersData, func())
	SubscribeUse() (<-chan types.ContainerUsage, func())
	Size(ctx context.Context, id string) (types.ContainerSize, error)
	Act(ctx context.Context, id, verb, confirm, from string) error
	ActStack(ctx context.Context, stack, verb, confirm, from string) error
	Protect(ctx context.Context, id string, on bool, from string) error
	Activity(name, stack string) types.ContainerActivity
	Check(ctx context.Context, d types.StackDraft) (types.StackCheck, error)
	Deploy(ctx context.Context, d types.StackDraft, from string) (types.StackJob, error)
	RemoveStack(ctx context.Context, stack string, opts types.StackRemoval, from string) (types.StackJob, error)
	FollowJob(ctx context.Context, stack string, emit func(types.StackJobFrame)) error
	Files(stack string) (types.StackFiles, error)
	History(stack string) (types.StackHistory, error)
	Version(stack, id string) (types.StackVersion, error)
	Portainer(ctx context.Context, l types.PortainerLogin) (types.StackProposals, error)
	Propose(ctx context.Context, stack string) (types.StackProposal, error)
	ProposeOne(ctx context.Context, id string) (types.StackProposal, error)
	Adopt(ctx context.Context, d types.StackDraft, from string) error
	Tune(t types.StackTuning) (types.StackTuning, error)
	CheckUpdates(ctx context.Context) error
	UpdateStack(ctx context.Context, stack string, u types.StackUpdate, from string) (types.StackJob, error)
	GoBack(ctx context.Context, stack, confirm, from string) (types.StackJob, error)
	Images(ctx context.Context) (types.ContainerImages, error)
	RemoveImage(ctx context.Context, id, from string) error
	Pull(ctx context.Context, ref, from string) (types.StackJob, error)
	FollowPull(ctx context.Context, ref string, emit func(types.StackJobFrame)) error
	Volumes(ctx context.Context) (types.ContainerVolumes, error)
	VolumeSizes(ctx context.Context) (types.ContainerVolumeSizes, error)
	CreateVolume(ctx context.Context, name, from string) error
	RemoveVolume(ctx context.Context, name, confirm, from string) error
	Networks(ctx context.Context) (types.ContainerNetworks, error)
	CreateNetwork(ctx context.Context, d types.ContainerNetworkDraft, from string) error
	RemoveNetwork(ctx context.Context, id, from string) error
	Registries() (types.ContainerRegistries, error)
	AddRegistry(ctx context.Context, l types.RegistryLogin, from string) error
	RemoveRegistry(host, from string) error
	Terminal(ctx context.Context, id string, sh containers.Shell, from string, con containers.Console) error
	Logs(ctx context.Context, ids []string, tail int, emit func(types.ContainerLogs)) error
	MovingService
	EditingService
}

// WithContainers mounts the Containers routes.
func WithContainers(s ContainersService) Option { return func(h *handlers) { h.containers = s } }

// containerID is a full container id, the only way a container is named.
var containerID = regexp.MustCompile(`^[0-9a-f]{64}$`)

func registerContainers(api *gin.RouterGroup, h *handlers) {
	s := h.containers
	if s == nil {
		return
	}
	api.GET("/containers", func(c *gin.Context) { c.JSON(http.StatusOK, s.Data(c.Request.Context())) })
	api.GET("/containers/stream", func(c *gin.Context) { containersStream(c, s) })
	api.GET("/containers/logs/stream", func(c *gin.Context) { containerLogs(c, s) })
	api.GET("/containers/activity", func(c *gin.Context) { c.JSON(http.StatusOK, s.Activity(c.Query("name"), c.Query("stack"))) })
	act := func(run func(c *gin.Context, verb, confirm string) error, verb string) gin.HandlerFunc {
		return func(c *gin.Context) {
			var req types.ContainerAction
			if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
				return
			}
			respondAction(c, run(c, verb, req.Confirm))
		}
	}
	for _, verb := range []string{"start", "stop", "restart"} {
		api.POST("/containers/stacks/:name/"+verb, act(func(c *gin.Context, verb, confirm string) error {
			return s.ActStack(c.Request.Context(), c.Param("name"), verb, confirm, c.ClientIP())
		}, verb))
	}
	api.POST("/containers/stacks/check", func(c *gin.Context) {
		var d types.StackDraft
		if !bindContainers(c, &d) {
			return
		}
		v, err := s.Check(c.Request.Context(), d)
		respondStack(c, v, err)
	})
	api.POST("/containers/stacks/tune", func(c *gin.Context) {
		var t types.StackTuning
		if !bindContainers(c, &t) {
			return
		}
		v, err := s.Tune(t)
		respondStack(c, v, err)
	})
	api.POST("/containers/updates", func(c *gin.Context) {
		respondThing(c, gin.H{"ok": true}, s.CheckUpdates(c.Request.Context()))
	})
	api.POST("/containers/portainer", func(c *gin.Context) {
		var l types.PortainerLogin
		if !bindContainers(c, &l) {
			return
		}
		v, err := s.Portainer(c.Request.Context(), l)
		respondStack(c, v, err)
	})
	registerThings(api, s)
	registerMoving(api, s)
	stack := api.Group("/containers/stacks/:name")
	stack.GET("/proposal", func(c *gin.Context) {
		v, err := s.Propose(c.Request.Context(), c.Param("name"))
		respondStack(c, v, err)
	})
	stack.POST("/adopt", func(c *gin.Context) {
		var d types.StackDraft
		if !bindContainers(c, &d) {
			return
		}
		d.Name = c.Param("name")
		respondStack(c, gin.H{"ok": true}, s.Adopt(c.Request.Context(), d, c.ClientIP()))
	})
	stack.POST("/deploy", func(c *gin.Context) {
		var d types.StackDraft
		if !bindContainers(c, &d) {
			return
		}
		d.Name = c.Param("name")
		v, err := s.Deploy(c.Request.Context(), d, c.ClientIP())
		respondStack(c, v, err)
	})
	stack.POST("/update", func(c *gin.Context) {
		var u types.StackUpdate
		if !bindContainers(c, &u) {
			return
		}
		v, err := s.UpdateStack(c.Request.Context(), c.Param("name"), u, c.ClientIP())
		respondStack(c, v, err)
	})
	stack.POST("/back", func(c *gin.Context) {
		var a types.ContainerAction
		if !bindContainers(c, &a) {
			return
		}
		v, err := s.GoBack(c.Request.Context(), c.Param("name"), a.Confirm, c.ClientIP())
		respondStack(c, v, err)
	})
	stack.POST("/remove", func(c *gin.Context) {
		var o types.StackRemoval
		if !bindContainers(c, &o) {
			return
		}
		v, err := s.RemoveStack(c.Request.Context(), c.Param("name"), o, c.ClientIP())
		respondStack(c, v, err)
	})
	stack.GET("/files", func(c *gin.Context) {
		v, err := s.Files(c.Param("name"))
		respondStack(c, v, err)
	})
	stack.GET("/history", func(c *gin.Context) {
		v, err := s.History(c.Param("name"))
		respondStack(c, v, err)
	})
	stack.GET("/history/:version", func(c *gin.Context) {
		v, err := s.Version(c.Param("name"), c.Param("version"))
		respondStack(c, v, err)
	})
	stack.GET("/job/stream", func(c *gin.Context) {
		follow(c, "job", func(ctx context.Context, emit func(types.StackJobFrame)) error {
			return s.FollowJob(ctx, c.Param("name"), emit)
		})
	})
	one := api.Group("/containers/:id", func(c *gin.Context) {
		if !containerID.MatchString(c.Param("id")) {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "invalid container id"})
		}
	})
	one.GET("", func(c *gin.Context) {
		v, err := s.Detail(c.Request.Context(), c.Param("id"))
		respondContainer(c, v, err)
	})
	runOne := func(c *gin.Context, verb, confirm string) error {
		return s.Act(c.Request.Context(), c.Param("id"), verb, confirm, c.ClientIP())
	}
	for _, verb := range []string{"start", "stop", "restart", "kill"} {
		one.POST("/"+verb, act(runOne, verb))
	}
	one.GET("/proposal", func(c *gin.Context) {
		v, err := s.ProposeOne(c.Request.Context(), c.Param("id"))
		respondContainer(c, v, err)
	})
	one.GET("/terminal", func(c *gin.Context) { containerTerminal(c, s) })
	one.DELETE("", act(runOne, "remove"))
	one.PUT("/protected", func(c *gin.Context) {
		var req types.ContainerProtection
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		respondAction(c, s.Protect(c.Request.Context(), c.Param("id"), req.On, c.ClientIP()))
	})
	registerEditing(one, s)
	one.GET("/size", func(c *gin.Context) {
		v, err := s.Size(c.Request.Context(), c.Param("id"))
		respondContainer(c, v, err)
	})
	one.GET("/env/:name", func(c *gin.Context) {
		v, err := s.Secret(c.Request.Context(), c.Param("id"), c.Param("name"))
		respondContainer(c, v, err)
	})
}

// registerThings mounts the images, volumes, networks and registries.
func registerThings(api *gin.RouterGroup, s ContainersService) {
	ctx := func(c *gin.Context) context.Context { return c.Request.Context() }
	api.GET("/containers/images", func(c *gin.Context) {
		v, err := s.Images(ctx(c))
		respondThing(c, v, err)
	})
	api.DELETE("/containers/images/:id", func(c *gin.Context) {
		respondThing(c, gin.H{"ok": true}, s.RemoveImage(ctx(c), c.Param("id"), c.ClientIP()))
	})
	api.POST("/containers/images/pull", func(c *gin.Context) {
		var d types.ImagePull
		if !bindContainers(c, &d) {
			return
		}
		v, err := s.Pull(ctx(c), d.Image, c.ClientIP())
		respondThing(c, v, err)
	})
	api.GET("/containers/images/pull/stream", func(c *gin.Context) {
		follow(c, "job", func(ctx context.Context, emit func(types.StackJobFrame)) error {
			return s.FollowPull(ctx, c.Query("image"), emit)
		})
	})
	api.GET("/containers/volumes", func(c *gin.Context) {
		v, err := s.Volumes(ctx(c))
		respondThing(c, v, err)
	})
	api.GET("/containers/volumes/sizes", func(c *gin.Context) {
		v, err := s.VolumeSizes(ctx(c))
		respondThing(c, v, err)
	})
	api.POST("/containers/volumes", func(c *gin.Context) {
		var d types.ContainerVolumeDraft
		if !bindContainers(c, &d) {
			return
		}
		respondThing(c, gin.H{"ok": true}, s.CreateVolume(ctx(c), d.Name, c.ClientIP()))
	})
	api.DELETE("/containers/volumes/:name", func(c *gin.Context) {
		var a types.ContainerAction
		if !bindContainers(c, &a) {
			return
		}
		respondThing(c, gin.H{"ok": true}, s.RemoveVolume(ctx(c), c.Param("name"), a.Confirm, c.ClientIP()))
	})
	api.GET("/containers/networks", func(c *gin.Context) {
		v, err := s.Networks(ctx(c))
		respondThing(c, v, err)
	})
	api.POST("/containers/networks", func(c *gin.Context) {
		var d types.ContainerNetworkDraft
		if !bindContainers(c, &d) {
			return
		}
		respondThing(c, gin.H{"ok": true}, s.CreateNetwork(ctx(c), d, c.ClientIP()))
	})
	api.DELETE("/containers/networks/:id", func(c *gin.Context) {
		respondThing(c, gin.H{"ok": true}, s.RemoveNetwork(ctx(c), c.Param("id"), c.ClientIP()))
	})
	api.GET("/containers/registries", func(c *gin.Context) {
		v, err := s.Registries()
		respondThing(c, v, err)
	})
	api.POST("/containers/registries", func(c *gin.Context) {
		var l types.RegistryLogin
		if !bindContainers(c, &l) {
			return
		}
		respondThing(c, gin.H{"ok": true}, s.AddRegistry(ctx(c), l, c.ClientIP()))
	})
	api.DELETE("/containers/registries/:host", func(c *gin.Context) {
		respondThing(c, gin.H{"ok": true}, s.RemoveRegistry(c.Param("host"), c.ClientIP()))
	})
}

func respondThing(c *gin.Context, v any, err error) {
	switch {
	case err == nil:
		c.JSON(http.StatusOK, v)
	case errors.Is(err, containers.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "it no longer exists"})
	default:
		respondAction(c, err)
	}
}

// bindContainers reads a JSON body; false: it answered that it could not.
func bindContainers(c *gin.Context, v any) bool {
	if err := c.ShouldBindJSON(v); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return false
	}
	return true
}

// respondStack answers about a stack; its files hold secrets, so no cache
// keeps it.
func respondStack(c *gin.Context, v any, err error) {
	c.Header("Cache-Control", "no-store")
	switch {
	case err == nil:
		c.JSON(http.StatusOK, v)
	case errors.Is(err, containers.ErrName):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, containers.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Cortex has no such stack"})
	default:
		respondAction(c, err)
	}
}

// console is the far side of a terminal: the call it came on (rpc Attach).
type console struct{ rpc.AttachStream }

func (c console) Read() ([]byte, int, int, error) {
	f, err := c.Recv()
	if err != nil {
		return nil, 0, 0, err
	}
	return f.Data, f.Cols, f.Rows, nil
}

func (c console) Write(b []byte) error { return c.Send(&rpc.AttachFrame{Data: b}) }

// containerTerminal opens a shell. It needs a call both sides talk on: the
// core makes one from the page's WebSocket (cluster/attach.go).
func containerTerminal(c *gin.Context, s ContainersService) {
	call := rpc.Attached(c.Request.Context())
	if call == nil {
		c.JSON(http.StatusUpgradeRequired, gin.H{"error": "a terminal needs a WebSocket"})
		return
	}
	size := func(key string, or int) int {
		if n, err := strconv.Atoi(c.Query(key)); err == nil && n > 0 && n <= 1000 {
			return n
		}
		return or
	}
	err := s.Terminal(c.Request.Context(), c.Param("id"), containers.Shell{
		Program: c.Query("shell"), User: c.Query("user"), Cols: size("cols", 80), Rows: size("rows", 24),
	}, c.ClientIP(), console{call})
	respondAction(c, err)
}

// respondContainer answers with a record that may hold secrets: no cache
// keeps it.
func respondContainer(c *gin.Context, v any, err error) {
	c.Header("Cache-Control", "no-store")
	switch {
	case errors.Is(err, containers.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "this container no longer exists"})
	case err != nil:
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
	default:
		c.JSON(http.StatusOK, v)
	}
}

// respondAction answers a change: the page itself follows on its stream.
func respondAction(c *gin.Context, err error) {
	switch {
	case err == nil:
		c.JSON(http.StatusOK, gin.H{"ok": true})
	case errors.Is(err, containers.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "this container no longer exists"})
	case errors.Is(err, containers.ErrConfirm):
		c.JSON(http.StatusPreconditionRequired, gin.H{"error": err.Error()})
	default:
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	}
}

// startStream sends the head of a live stream.
func startStream(c *gin.Context) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-store")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Writer.WriteHeaderNow()
	c.Writer.Flush()
}

const (
	// logIDs is the most containers one log follows.
	logIDs = 50
	// logTail is the most lines of each it starts with.
	logTail = 5000
)

// containerLogs follows the output of the containers in ?ids= over SSE, from
// the last ?tail= lines of each.
func containerLogs(c *gin.Context, s ContainersService) {
	ids := strings.Split(c.Query("ids"), ",")
	if len(ids) > logIDs || slices.ContainsFunc(ids, func(id string) bool { return !containerID.MatchString(id) }) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid container ids"})
		return
	}
	tail, err := strconv.Atoi(c.DefaultQuery("tail", "200"))
	if err != nil || tail < 0 || tail > logTail {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid tail"})
		return
	}
	follow(c, "logs", func(ctx context.Context, emit func(types.ContainerLogs)) error { return s.Logs(ctx, ids, tail, emit) })
}

// follow sends what read emits as frames named event, until it ends.
func follow[T any](c *gin.Context, event string, read func(ctx context.Context, emit func(T)) error) {
	startStream(c)
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	frames := make(chan T)
	ended := make(chan error, 1)
	go func() {
		ended <- read(ctx, func(f T) {
			select {
			case frames <- f:
			case <-ctx.Done():
			}
		})
	}()
	keep := time.NewTicker(15 * time.Second)
	defer keep.Stop()
	id := 0
	c.Stream(func(w io.Writer) bool {
		select {
		case f := <-frames:
			id++
			writeFrame(w, event, id, f)
			return true
		case <-keep.C:
			_, _ = io.WriteString(w, ": keep-alive\n\n")
			return true
		case <-ended:
			return false
		}
	})
}

// containersStream follows the page over SSE: a "containers" frame with the
// whole page at once and on every change, and a "usage" frame every two
// seconds. A comment every 15 s keeps proxies from closing an idle stream.
func containersStream(c *gin.Context, s ContainersService) {
	ch, cancel := s.Subscribe()
	defer cancel()
	uses, cancelUse := s.SubscribeUse()
	defer cancelUse()
	startStream(c)
	keep := time.NewTicker(15 * time.Second)
	defer keep.Stop()
	id := 0
	c.Stream(func(w io.Writer) bool {
		select {
		case v := <-ch:
			id++
			writeFrame(w, "containers", id, v)
			return true
		case v := <-uses:
			id++
			writeFrame(w, "usage", id, v)
			return true
		case <-keep.C:
			_, _ = io.WriteString(w, ": keep-alive\n\n")
			return true
		case <-c.Request.Context().Done():
			return false
		}
	})
}
