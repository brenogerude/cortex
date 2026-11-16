// internal/httpapi/node.go - GET /api/node: this process's role and where
// each capability runs.
package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/types"
)

// NodeService describes this node (capability.Registry).
type NodeService interface {
	Info() types.NodeInfo
}

// WithNode installs the node description.
func WithNode(n NodeService) Option { return func(h *handlers) { h.node = n } }

func registerNode(api *gin.RouterGroup, h *handlers) {
	if h.node == nil {
		return
	}
	api.GET("/node", func(c *gin.Context) { c.JSON(http.StatusOK, h.node.Info()) })
}
