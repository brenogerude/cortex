package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/types"
)

// WithMembership installs GET /api/membership: on a node's own web UI, this
// instance and the master it belongs to (the Nodes page there, read only).
func WithMembership(f func() types.Membership) Option {
	return func(h *handlers) { h.membership = f }
}

func registerMembership(api *gin.RouterGroup, h *handlers) {
	if h.membership == nil {
		return
	}
	api.GET("/membership", func(c *gin.Context) { c.JSON(http.StatusOK, h.membership()) })
}
