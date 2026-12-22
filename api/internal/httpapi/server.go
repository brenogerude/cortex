// internal/httpapi/server.go
package httpapi

import (
	"io/fs"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/auth"
	"cortex/api/internal/health"
	"cortex/api/internal/persist"
	"cortex/api/internal/store"
)

// New builds the Gin engine: JSON API under /api (session-gated except login)
// plus the embedded SPA with client-side-routing fallback.
func New(st *store.Store, am *auth.Manager, ps *persist.Store, spa fs.FS, opts ...Option) *gin.Engine {
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(secureMiddleware())

	h := &handlers{store: st, auth: am, persist: ps}
	for _, o := range opts {
		o(h)
	}
	if h.health == nil {
		h.health = health.NewSettings(nil)
	}

	r.GET("/api/config", h.config)
	r.POST("/api/login", h.login)
	r.POST("/api/logout", h.logout)

	registerJoin(r, h)

	api := r.Group("/api", am.Middleware(), h.nodeTarget)
	api.GET("/me", h.me)
	api.GET("/state", h.state)
	api.POST("/refresh", h.refresh)
	api.GET("/events", h.events)

	registerDisks(api, h)
	registerPools(api, h)
	registerStorage(api, h)
	registerContainers(api, h)
	registerMoves(api, h)
	registerSmb(api, h)
	registerShares(api, h)
	registerHealth(api, h)
	registerSystem(api, h)
	registerAccounts(api, h)
	registerUpdates(api, h)
	registerKernel(api, h)
	registerGateway(api, h)
	registerDeps(api, h)
	registerBackup(api, h)
	registerNode(api, h)
	registerSync(api, h)
	registerSelfUpdate(api, h)
	registerAgents(api, h)
	registerMembership(api, h)
	registerSecurity(api, h)

	registerSPA(r, spa, h.remoteAPI(am.Middleware()))
	return r
}
