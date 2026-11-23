// internal/httpapi/sync.go - a daemon's syncable datasets for the master's
// reconciliation: GET /api/sync exports them with their versions, PUT
// /api/sync/:dataset restores the master's copy. Installed only on a daemon's
// internal engine (the one the master reaches over mutual TLS), never on a
// browser-facing one: the export holds secrets (the VPN private key).
package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/modules"
)

// SyncService is a daemon's sync set (modules.SyncSet).
type SyncService interface {
	Export() (modules.SyncData, error)
	Import(ctx context.Context, dataset string, in modules.SyncRestore) error
}

// WithSync installs the reconciliation routes.
func WithSync(s SyncService) Option { return func(h *handlers) { h.sync = s } }

func registerSync(api *gin.RouterGroup, h *handlers) {
	if h.sync == nil {
		return
	}
	api.GET("/sync", func(c *gin.Context) {
		d, err := h.sync.Export()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, d)
	})
	api.PUT("/sync/:dataset", func(c *gin.Context) {
		var in modules.SyncRestore
		if err := c.ShouldBindJSON(&in); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		err := h.sync.Import(c.Request.Context(), c.Param("dataset"), in)
		switch {
		case errors.Is(err, modules.ErrUnknownDataset):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case err != nil:
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		default:
			c.Status(http.StatusNoContent)
		}
	})
}
