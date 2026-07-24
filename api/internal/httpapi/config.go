// internal/httpapi/config.go
package httpapi

import (
	"net/http"

	"cortex/api/internal/types"

	"github.com/gin-gonic/gin"
)

// config reports server auth mode so the UI can align its login flow. Public:
// it must be reachable before a session exists.
func (h *handlers) config(c *gin.Context) {
	c.JSON(http.StatusOK, types.ServerConfig{SkipAuth: h.auth.SkipAuth()})
}
