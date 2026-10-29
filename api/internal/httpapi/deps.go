// internal/httpapi/deps.go - routes for the Dependencies page. GET reads the
// package state and the current apt job; POST starts a job (install,
// reinstall or uninstall) and answers at
// once, and the page polls GET while the job runs. Every answer carries the
// fresh page.
package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/sysdeps"
	"cortex/api/internal/types"
)

// DepsService is implemented by sysdeps.Service.
type DepsService interface {
	Get(ctx context.Context) (types.DepsData, error)
	Install(ctx context.Context, r types.DepsInstallRequest) (types.DepsData, error)
	Uninstall(ctx context.Context, r types.DepsUninstallRequest) (types.DepsData, error)
	Dismiss(ctx context.Context, id int) (types.DepsData, error)
}

// WithDeps mounts the Dependencies routes.
func WithDeps(d DepsService) Option {
	return func(h *handlers) { h.deps = d }
}

func registerDeps(api *gin.RouterGroup, h *handlers) {
	d := h.deps
	if d == nil {
		return
	}
	api.GET("/deps", func(c *gin.Context) {
		v, err := d.Get(c.Request.Context())
		respondDeps(c, v, err)
	})
	api.POST("/deps/install", func(c *gin.Context) {
		var r types.DepsInstallRequest
		if err := c.ShouldBindJSON(&r); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := d.Install(c.Request.Context(), r)
		respondDeps(c, v, err)
	})
	api.POST("/deps/uninstall", func(c *gin.Context) {
		var r types.DepsUninstallRequest
		if err := c.ShouldBindJSON(&r); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := d.Uninstall(c.Request.Context(), r)
		respondDeps(c, v, err)
	})
	api.POST("/deps/dismiss", func(c *gin.Context) {
		var r types.DepsDismissRequest
		if err := c.ShouldBindJSON(&r); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := d.Dismiss(c.Request.Context(), r.ID)
		respondDeps(c, v, err)
	})
}

func respondDeps(c *gin.Context, v types.DepsData, err error) {
	if err == nil {
		c.JSON(http.StatusOK, gin.H{"deps": v})
		return
	}
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, sysdeps.ErrInvalid):
		code = http.StatusBadRequest
	case errors.Is(err, sysdeps.ErrBusy):
		code = http.StatusConflict
	default:
		log.Printf("deps: %v", err)
	}
	body := gin.H{"error": err.Error()}
	if v.Items != nil {
		body["deps"] = v
	}
	c.JSON(code, body)
}
