// internal/httpapi/containers.go - the Containers page of the containers
// module (cortex-containersd): read-only.
package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"time"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/containers"
	"cortex/api/internal/types"
)

// ContainersService is what the routes need (containers.Service).
type ContainersService interface {
	Data(ctx context.Context) types.ContainersData
	Detail(ctx context.Context, id string) (types.ContainerDetail, error)
	Secret(ctx context.Context, id, variable string) (types.ContainerSecret, error)
	Subscribe() (<-chan types.ContainersData, func())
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
	one := api.Group("/containers/:id", func(c *gin.Context) {
		if !containerID.MatchString(c.Param("id")) {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "invalid container id"})
		}
	})
	one.GET("", func(c *gin.Context) {
		v, err := s.Detail(c.Request.Context(), c.Param("id"))
		respondContainer(c, v, err)
	})
	one.GET("/env/:name", func(c *gin.Context) {
		v, err := s.Secret(c.Request.Context(), c.Param("id"), c.Param("name"))
		respondContainer(c, v, err)
	})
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

// containersStream follows the page over SSE: a "containers" frame with the
// whole page at once and on every change. A comment every 15 s keeps proxies
// from closing an idle stream.
func containersStream(c *gin.Context, s ContainersService) {
	ch, cancel := s.Subscribe()
	defer cancel()
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Writer.WriteHeaderNow()
	c.Writer.Flush()
	keep := time.NewTicker(15 * time.Second)
	defer keep.Stop()
	id := 0
	c.Stream(func(w io.Writer) bool {
		select {
		case v := <-ch:
			id++
			writeFrame(w, "containers", id, v)
			return true
		case <-keep.C:
			_, _ = io.WriteString(w, ": keep-alive\n\n")
			return true
		case <-c.Request.Context().Done():
			return false
		}
	})
}
