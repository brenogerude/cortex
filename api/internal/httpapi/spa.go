// internal/httpapi/spa.go
package httpapi

import (
	"io/fs"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// registerSPA serves embedded static assets, falling back to index.html for any
// non-/api path so client-side routing (react-router) works on deep links.
// remote, when set, gets the first try at an unmatched /api path (a capability
// served by an agent) and reports whether it answered.
func registerSPA(r *gin.Engine, spa fs.FS, remote func(*gin.Context) bool) {
	var fileServer http.Handler
	if spa != nil {
		fileServer = http.FileServer(http.FS(spa))
	}
	r.NoRoute(func(c *gin.Context) {
		// An unmatched /api path is a missing route, never a client-side one.
		// Without this carve-out it fell through to index.html below and every
		// renamed or not-yet-deployed endpoint answered 200 text/html, so the
		// caller saw a JSON parse error and went looking for a client bug.
		reqPath := c.Request.URL.Path
		if reqPath == "/api" || strings.HasPrefix(reqPath, "/api/") {
			if remote != nil && remote(c) {
				return
			}
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}
		if spa == nil {
			// A module's engine: it answers its core's RPC, never a browser.
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}

		p := strings.TrimPrefix(reqPath, "/")
		if p == "" {
			p = "index.html"
		}
		if _, err := fs.Stat(spa, p); err != nil {
			// Unknown path -> serve index.html (SPA route).
			c.Request.URL.Path = "/"
			index, _ := fs.ReadFile(spa, "index.html")
			c.Data(http.StatusOK, "text/html; charset=utf-8", index)
			return
		}
		fileServer.ServeHTTP(c.Writer, c.Request)
	})
}
