// internal/httpapi/secure.go - browser hardening for every response: strict
// security headers, a cross-site check on state-changing API calls, and a
// cap on request bodies.
package httpapi

import (
	"mime"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/webserver"
)

// contentSecurityPolicy allows only this origin. 'unsafe-inline' styles stay:
// React style props and the UI kit set inline styles; scripts never run
// inline.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data:; font-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; " +
	"base-uri 'self'; form-action 'self'; object-src 'none'"

// Body caps. apiBodyMax matches the cluster forward cap (cluster/proxy.go
// maxBody), so a body this core accepts is one it can forward.
const (
	apiBodyMax  = 8 << 20
	joinBodyMax = 64 << 10
)

var staticSecurityHeaders = map[string]string{
	"Content-Security-Policy":      contentSecurityPolicy,
	"X-Content-Type-Options":       "nosniff",
	"X-Frame-Options":              "DENY",
	"Referrer-Policy":              "no-referrer",
	"Permissions-Policy":           "camera=(), microphone=(), geolocation=()",
	"Cross-Origin-Opener-Policy":   "same-origin",
	"Cross-Origin-Resource-Policy": "same-origin",
}

// secureMiddleware sets the security headers, caps API bodies and refuses
// state-changing API calls that a browser sent from another origin.
func secureMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		r := c.Request
		h := c.Writer.Header()
		for k, v := range staticSecurityHeaders {
			h.Set(k, v)
		}
		if webserver.Scheme(r) == "https" {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}

		p := r.URL.Path
		if p != "/api" && !strings.HasPrefix(p, "/api/") {
			c.Next()
			return
		}
		h.Set("Cache-Control", "no-store")

		join := strings.HasPrefix(p, "/api/join/")
		limit := int64(apiBodyMax)
		if join {
			limit = joinBodyMax
		}
		if r.ContentLength > limit {
			c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{"error": "request body too large"})
			return
		}
		if r.Body != nil && r.Body != http.NoBody {
			r.Body = http.MaxBytesReader(c.Writer, r.Body, limit)
		}

		// A WebSocket starts as a GET but is no read: another site's page
		// could open one with this browser's cookie.
		if !join && (!safeMethod(r.Method) || r.Header.Get("Upgrade") != "") && !sameOriginRequest(r) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "cross-site request refused"})
			return
		}
		c.Next()
	}
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// sameOriginRequest decides whether a state-changing request may run.
// Browsers send Sec-Fetch-Site and Origin on every cross-origin write, so
// either header settles it. Without both (curl, scripts, the master's RPC),
// a request passes unless its body is one a cross-site HTML form could send.
func sameOriginRequest(r *http.Request) bool {
	site := r.Header.Get("Sec-Fetch-Site")
	if site == "same-origin" || site == "none" {
		return true
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		return strings.EqualFold(origin, webserver.Scheme(r)+"://"+webserver.Host(r))
	}
	if site != "" {
		return false
	}
	if r.ContentLength == 0 || r.Body == nil || r.Body == http.NoBody {
		return true
	}
	ct := r.Header.Get("Content-Type")
	if ct == "" {
		return true
	}
	mt, _, err := mime.ParseMediaType(ct)
	return err == nil && mt == "application/json"
}
