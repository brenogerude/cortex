// internal/httpapi/security.go - Control Panel > Security: the HTTPS mode,
// the certificate and trusted proxies of this instance's web server, and its
// signed-in sessions. The paths are master-only in package capability, so
// nodeTarget never forwards them: every core manages its own port.
package httpapi

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/auth"
	"cortex/api/internal/webserver"
)

// certBodyMax bounds a certificate upload: a PEM chain and its key.
const certBodyMax = 64 << 10

// proxyNotice is the reply to a switch into proxy mode: the port stops
// serving https itself, so the browser has to come back through the proxy.
const proxyNotice = "Reach Cortex through your proxy from now on. Recovery: set CORTEX_TLS=auto in the service environment and restart."

// WithWebServer gives the security routes the browser-facing web server. It
// is a getter because the server is built around the engine this package
// returns; nil (or a getter returning nil) serves no security page.
func WithWebServer(get func() *webserver.Server) Option {
	return func(h *handlers) { h.web = get }
}

// securityView is GET /api/security. Cert is nil when no certificate is
// served (CORTEX_TLS=off).
type securityView struct {
	Settings webserver.Settings  `json:"settings"`
	Cert     *webserver.CertInfo `json:"cert"`
	Sessions []auth.SessionInfo  `json:"sessions"`
	Notice   string              `json:"notice,omitempty"`
}

func registerSecurity(api *gin.RouterGroup, h *handlers) {
	if h.web == nil {
		return
	}
	api.GET("/security", h.securityGet)
	api.PUT("/security", h.securityPut)
	api.PUT("/security/certificate", h.securityCertPut)
	api.DELETE("/security/certificate", h.securityCertDelete)
	api.DELETE("/security/sessions/:id", h.securityRevoke)
}

// webServer is the server, or a 503 written when there is none.
func (h *handlers) webServer(c *gin.Context) *webserver.Server {
	ws := h.web()
	if ws == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "web server not ready"})
	}
	return ws
}

func (h *handlers) securityView(c *gin.Context, ws *webserver.Server) securityView {
	v := securityView{Settings: ws.Settings(), Sessions: h.auth.SessionsFor(c)}
	if info, err := ws.CertInfo(); err == nil {
		v.Cert = &info
	}
	return v
}

func (h *handlers) securityGet(c *gin.Context) {
	ws := h.webServer(c)
	if ws == nil {
		return
	}
	c.JSON(http.StatusOK, h.securityView(c, ws))
}

// securityPut applies a mode and trusted proxies. webserver.Apply refuses
// proxy mode without a trusted proxy (the lock-out guard) and custom mode
// before a certificate was uploaded.
func (h *handlers) securityPut(c *gin.Context) {
	ws := h.webServer(c)
	if ws == nil {
		return
	}
	var set webserver.Settings
	if err := c.ShouldBindJSON(&set); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	if err := ws.Apply(set); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	v := h.securityView(c, ws)
	if v.Settings.Mode == webserver.ModeProxy {
		v.Notice = proxyNotice
	}
	c.JSON(http.StatusOK, v)
}

func (h *handlers) securityCertPut(c *gin.Context) {
	ws := h.webServer(c)
	if ws == nil {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, certBodyMax)
	var body struct {
		CertPEM string `json:"certPem"`
		KeyPEM  string `json:"keyPem"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "certificate too large"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	if err := ws.SetCustom([]byte(body.CertPEM), []byte(body.KeyPEM)); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, h.securityView(c, ws))
}

// securityCertDelete goes back to the self-made certificate. The uploaded
// files stay on disk; custom mode is simply no longer selected.
func (h *handlers) securityCertDelete(c *gin.Context) {
	ws := h.webServer(c)
	if ws == nil {
		return
	}
	set := ws.Settings()
	set.Mode = webserver.ModeAuto
	if err := ws.Apply(set); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, h.securityView(c, ws))
}

// securityRevoke ends one session by its SessionsFor id (a hash prefix,
// useless as a credential).
func (h *handlers) securityRevoke(c *gin.Context) {
	if !h.auth.Revoke(c.Param("id")) {
		c.JSON(http.StatusNotFound, gin.H{"error": "no such session"})
		return
	}
	c.Status(http.StatusNoContent)
}
