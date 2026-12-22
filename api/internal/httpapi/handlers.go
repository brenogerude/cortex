// internal/httpapi/handlers.go
package httpapi

import (
	"context"
	"errors"
	"log"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/auth"
	"cortex/api/internal/health"
	"cortex/api/internal/persist"
	"cortex/api/internal/store"
	"cortex/api/internal/types"
	"cortex/api/internal/webserver"
)

type handlers struct {
	store        *store.Store
	auth         *auth.Manager
	persist      *persist.Store
	disks        DiskService
	pools        PoolService
	storage      StorageService
	containers   ContainersService
	moves        MovesService
	smb          SmbService
	health       *health.Settings
	procs        ProcessService
	services     ServicesService
	scheduler    SchedulerService
	accounts     AccountsService
	updates      UpdatesService
	kernel       KernelService
	gateway      GatewayService
	deps         DepsService
	backup       BackupService
	modules      ModuleLister
	sync         SyncService
	selfUpdate   SelfUpdate
	nodeModules  NodeModules
	rename       Rename
	refreshSpecs RefreshSpecs
	power        Power
	membership   func() types.Membership // GET /api/membership (membership.go)
	node         NodeService
	cluster      ClusterService
	certPin      func() string // WithCertPin: the served key's pin for join commands
	localMods    LocalModules
	refreshNow   func(ctx context.Context) error
	web          func() *webserver.Server // WithWebServer: the security page (security.go)
}

// loginBodyMax bounds the login body: it carries a name and a password, and
// the endpoint is public.
const loginBodyMax = 4 << 10

// login checks the throttle, then the credentials against the host's
// accounts, and on success sets the session cookie. Every refusal looks the
// same to the client; the reason is only logged.
func (h *handlers) login(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, loginBodyMax)
	var body struct {
		User     string `json:"user"`
		Pass     string `json:"pass"`
		Remember bool   `json:"remember"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{"error": "request too large"})
			return
		}
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	ip, lim := c.ClientIP(), h.auth.Limiter()
	if ok, wait := lim.Allow(ip, body.User); !ok {
		secs := int(math.Ceil(wait.Seconds()))
		c.Header("Retry-After", strconv.Itoa(secs))
		c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "too many attempts", "retryAfter": secs})
		return
	}
	if err := h.auth.Login(c.Request.Context(), body.User, body.Pass); err != nil {
		lim.Fail(ip, body.User)
		log.Printf("auth: login failed for %q from %s", body.User, ip)
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid username or password"})
		return
	}
	lim.Reset(ip, body.User)
	tok, exp := h.auth.Issue(body.User, body.Remember, c.Request.UserAgent())
	h.auth.SetCookie(c, tok, exp, body.Remember)
	log.Printf("auth: login ok for %q from %s", body.User, ip)
	c.JSON(http.StatusOK, gin.H{"user": body.User})
}

// logout revokes the caller's session; with ?all=1 it signs out every
// session, which takes a valid session of its own (a stray request must not
// sign everyone out).
func (h *handlers) logout(c *gin.Context) {
	if c.Query("all") == "1" {
		if _, ok := h.auth.User(c); !ok {
			h.auth.ClearCookie(c)
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		h.auth.RevokeAll()
		h.auth.ClearCookie(c)
		c.Status(http.StatusOK)
		return
	}
	h.auth.Logout(c)
	c.Status(http.StatusOK)
}

// me names the signed-in user ("dev" under SKIP_AUTH).
func (h *handlers) me(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"user": c.GetString("user")})
}

func (h *handlers) state(c *gin.Context) {
	c.JSON(http.StatusOK, h.store.State())
}

// refreshTimeout bounds a manual refresh: a slow disk can take a while to
// answer SMART, but the request must not hang forever.
var refreshTimeout = 2 * time.Minute

// refresh re-collects the storage cards now and returns once they are
// published (the SSE stream carries the new values). Without a refresher
// (tests) it only acknowledges.
func (h *handlers) refresh(c *gin.Context) {
	if h.refreshNow == nil {
		c.Status(http.StatusOK)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), refreshTimeout)
	defer cancel()
	if err := h.refreshNow(ctx); err != nil {
		log.Printf("refresh: %v", err)
		if errors.Is(err, context.Canceled) {
			return // the client went away
		}
		c.JSON(http.StatusGatewayTimeout, gin.H{"error": "the refresh did not finish in time; the cards update when it does"})
		return
	}
	c.Status(http.StatusOK)
}

// WithRefresh wires POST /api/refresh to an immediate collect.
func WithRefresh(f func(ctx context.Context) error) Option {
	return func(h *handlers) { h.refreshNow = f }
}
