// internal/httpapi/selfupdate.go - POST /api/node/update on a joined node's
// core: install the programs the master names (types.NodeUpdateRequest),
// then restart the instance's units. Installed only on that core's internal
// engine (the one the master reaches over mutual TLS), never on a
// browser-facing one.
package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/power"
	"cortex/api/internal/types"
)

// SelfUpdate downloads and checks the programs of req, installs them, and
// returns a func that restarts the units (run after the reply is sent, since
// the restart stops this process).
type SelfUpdate func(ctx context.Context, req types.NodeUpdateRequest) (restart func(), err error)

// NodeModules adds and removes this node's module daemons (joinnode.Modules).
type NodeModules interface {
	CSR(name string) (string, error)
	Install(ctx context.Context, req types.NodeModuleRequest) error
	Remove(ctx context.Context, name string) error
}

// WithNodeModules installs POST /api/node/csr, POST /api/node/modules and
// DELETE /api/node/modules/:name.
func WithNodeModules(m NodeModules) Option { return func(h *handlers) { h.nodeModules = m } }

// Rename renames this machine (hostname.Renamer.Set).
type Rename func(ctx context.Context, name string) error

// WithRename installs PUT /api/node/hostname.
func WithRename(f Rename) Option { return func(h *handlers) { h.rename = f } }

// RefreshSpecs probes this machine's specs again and saves them.
type RefreshSpecs func(ctx context.Context) (types.HostSpecs, error)

// WithRefreshSpecs installs POST /api/node/specs.
func WithRefreshSpecs(f RefreshSpecs) Option { return func(h *handlers) { h.refreshSpecs = f } }

// Power prepares a power action ("reboot", "poweroff") on this machine and
// returns the func that runs it (after the reply, since it stops this
// process). An error wrapping power.ErrInvalid is the caller's.
type Power func(ctx context.Context, action string) (run func(), err error)

// WithPower installs POST /api/power: this instance's machine restarts or
// shuts down. Every core has it (a core feature), on its web UI and on the
// engine the master reaches; a module never does.
func WithPower(f Power) Option { return func(h *handlers) { h.power = f } }

// WithSelfUpdate installs POST /api/node/update.
func WithSelfUpdate(f SelfUpdate) Option { return func(h *handlers) { h.selfUpdate = f } }

func registerSelfUpdate(api *gin.RouterGroup, h *handlers) {
	if m := h.nodeModules; m != nil {
		api.POST("/node/csr", func(c *gin.Context) {
			var req types.NodeCSRRequest
			if err := c.ShouldBindJSON(&req); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
				return
			}
			csr, err := m.CSR(req.Name)
			if err != nil {
				c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
				return
			}
			c.JSON(http.StatusOK, types.NodeCSRReply{CSR: csr})
		})
		api.POST("/node/modules", func(c *gin.Context) {
			var req types.NodeModuleRequest
			if err := c.ShouldBindJSON(&req); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
				return
			}
			if err := m.Install(c.Request.Context(), req); err != nil {
				c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
				return
			}
			c.Status(http.StatusCreated)
		})
		api.DELETE("/node/modules/:name", func(c *gin.Context) {
			if err := m.Remove(c.Request.Context(), c.Param("name")); err != nil {
				c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
				return
			}
			c.Status(http.StatusNoContent)
		})
	}
	if h.rename != nil {
		api.PUT("/node/hostname", func(c *gin.Context) {
			var req types.HostnameRequest
			if err := c.ShouldBindJSON(&req); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
				return
			}
			if err := h.rename(c.Request.Context(), req.Hostname); err != nil {
				c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
				return
			}
			c.Status(http.StatusNoContent)
		})
	}
	if h.power != nil {
		api.POST("/power", func(c *gin.Context) {
			var req types.PowerRequest
			if err := c.ShouldBindJSON(&req); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
				return
			}
			run, err := h.power(c.Request.Context(), req.Action)
			if errors.Is(err, power.ErrInvalid) {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			if err != nil {
				c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
				return
			}
			c.JSON(http.StatusAccepted, req)
			c.Writer.Flush()
			go run()
		})
	}
	if h.refreshSpecs != nil {
		api.POST("/node/specs", func(c *gin.Context) {
			sp, err := h.refreshSpecs(c.Request.Context())
			if err != nil {
				c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
				return
			}
			c.JSON(http.StatusOK, sp)
		})
	}
	if h.selfUpdate == nil {
		return
	}
	api.POST("/node/update", func(c *gin.Context) {
		var req types.NodeUpdateRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		restart, err := h.selfUpdate(c.Request.Context(), req)
		if err != nil {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		c.Status(http.StatusAccepted)
		c.Writer.Flush()
		go restart()
	})
}
