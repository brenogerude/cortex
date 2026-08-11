// internal/httpapi/health.go - the System Health stream, its thresholds, and
// process termination.
package httpapi

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/health"
	"cortex/api/internal/procs"
	"cortex/api/internal/types"
)

// ProcessService signals processes (see internal/procs).
type ProcessService interface {
	Kill(pid int, signal types.KillSignal) (types.KillResult, error)
}

// WithHealth wires the thresholds and, when ps is non-nil, the kill endpoint.
func WithHealth(s *health.Settings, ps ProcessService) Option {
	return func(h *handlers) { h.health, h.procs = s, ps }
}

// healthHeartbeat is how often an idle stream sends a comment line, so a dead
// client is noticed (the write fails) even when telemetry is quiet.
var healthHeartbeat = 15 * time.Second

func registerHealth(api *gin.RouterGroup, h *handlers) {
	api.GET("/health/stream", h.healthStream)
	api.PUT("/health/thresholds", func(c *gin.Context) {
		var th types.HealthThresholds
		if err := c.ShouldBindJSON(&th); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
			return
		}
		if err := h.health.Set(th); err != nil {
			code := http.StatusInternalServerError
			if errors.Is(err, health.ErrInvalid) {
				code = http.StatusBadRequest
			}
			c.JSON(code, gin.H{"error": err.Error()})
			return
		}
		// Statuses on both streams are judged against the thresholds: push.
		h.store.Notify("telemetry")
		c.JSON(http.StatusOK, h.health.Get())
	})
	if h.procs == nil {
		return
	}
	api.POST("/processes/:pid/kill", func(c *gin.Context) {
		pid, err := strconv.Atoi(c.Param("pid"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "pid must be a number"})
			return
		}
		var body types.KillRequest
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
			return
		}
		res, err := h.procs.Kill(pid, body.Signal)
		switch {
		case err == nil:
			c.JSON(http.StatusOK, res)
		case errors.Is(err, procs.ErrInvalid):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, procs.ErrProtected):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		case errors.Is(err, procs.ErrNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		}
	})
}

// healthStream is the System Health page's own SSE stream. It sends a frame
// on connect, then one per telemetry sample (the collector's ticker sets the
// pace), plus a heartbeat comment when idle. It ends, and drops its store
// subscription, as soon as the client disconnects.
func (h *handlers) healthStream(c *gin.Context) {
	sub, cancel := h.store.Subscribe()
	defer cancel()

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")

	id := 0
	send := func(w io.Writer) {
		id++
		f := health.Frame(h.store.Telemetry(), h.store.Processes(), h.health.Get(), time.Now())
		writeFrame(w, "health", id, f)
		c.Writer.Flush()
	}
	send(c.Writer)

	beat := time.NewTicker(healthHeartbeat)
	defer beat.Stop()
	ctx := c.Request.Context()
	c.Stream(func(w io.Writer) bool {
		select {
		case _, ok := <-sub.Wake():
			if !ok {
				return false
			}
			for _, name := range sub.Drain() {
				if name == "telemetry" {
					send(w)
					break
				}
			}
			return true
		case <-beat.C:
			fmt.Fprint(w, ": ping\n\n")
			c.Writer.Flush()
			return true
		case <-ctx.Done():
			return false
		}
	})
}
