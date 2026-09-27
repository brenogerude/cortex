// internal/httpapi/smb.go - routes for the live Samba service.
package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/smb"
	"cortex/api/internal/types"
)

// SmbService is implemented by smb.Service.
type SmbService interface {
	Status(ctx context.Context) (types.SmbStatus, error)
	SetGlobal(ctx context.Context, g types.SmbGlobal) (types.SmbStatus, error)
	Service(ctx context.Context, r types.SmbServiceRequest) (types.SmbStatus, error)
	Shares(ctx context.Context) (types.SharesData, error)
	SaveShare(ctx context.Context, old string, sh types.Share) (types.SharesData, error)
	DeleteShare(ctx context.Context, name string) (types.SharesData, error)
}

// WithSmb mounts the SMB routes.
func WithSmb(s SmbService) Option { return func(h *handlers) { h.smb = s } }

func registerSmb(api *gin.RouterGroup, h *handlers) {
	if h.smb == nil {
		return
	}
	api.GET("/smb", func(c *gin.Context) {
		v, err := h.smb.Status(c.Request.Context())
		respondSmb(c, v, err)
	})
	api.PUT("/smb/global", func(c *gin.Context) {
		var g types.SmbGlobal
		if err := c.ShouldBindJSON(&g); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := h.smb.SetGlobal(c.Request.Context(), g)
		respondSmb(c, v, err)
	})
	api.POST("/smb/service", func(c *gin.Context) {
		var r types.SmbServiceRequest
		if err := c.ShouldBindJSON(&r); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := h.smb.Service(c.Request.Context(), r)
		respondSmb(c, v, err)
	})
}

// respondSmb sends the status with every answer, so the page shows the real
// state even after a failed action. systemctl, testparm and smbcontrol output
// is the host's own and shown to the admin as-is.
func respondSmb(c *gin.Context, v types.SmbStatus, err error) {
	var inv smb.InvalidError
	switch {
	case err == nil:
		c.JSON(http.StatusOK, gin.H{"status": v})
	case errors.As(err, &inv):
		c.JSON(http.StatusBadRequest, gin.H{"status": v, "error": inv.Msg})
	case errors.Is(err, smb.ErrBusy):
		c.JSON(http.StatusConflict, gin.H{"status": v, "error": err.Error()})
	case errors.Is(err, smb.ErrNotInstalled):
		c.JSON(http.StatusConflict, gin.H{"status": v, "error": err.Error()})
	default:
		log.Printf("smb: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"status": v, "error": err.Error()})
	}
}

// registerShares serves Shared Folders: the share sections of smb.conf.
func registerShares(api *gin.RouterGroup, h *handlers) {
	if h.smb == nil {
		return
	}
	api.GET("/shares", func(c *gin.Context) {
		v, err := h.smb.Shares(c.Request.Context())
		respondShares(c, v, err)
	})
	api.POST("/shares", func(c *gin.Context) {
		var sh types.Share
		if err := c.ShouldBindJSON(&sh); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := h.smb.SaveShare(c.Request.Context(), "", sh)
		respondShares(c, v, err)
	})
	api.PUT("/shares/:name", func(c *gin.Context) {
		var sh types.Share
		if err := c.ShouldBindJSON(&sh); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := h.smb.SaveShare(c.Request.Context(), c.Param("name"), sh)
		respondShares(c, v, err)
	})
	api.DELETE("/shares/:name", func(c *gin.Context) {
		v, err := h.smb.DeleteShare(c.Request.Context(), c.Param("name"))
		respondShares(c, v, err)
	})
}

// respondShares mirrors respondSmb: the current list rides along with every
// answer, failed or not.
func respondShares(c *gin.Context, v types.SharesData, err error) {
	var inv smb.InvalidError
	switch {
	case err == nil:
		c.JSON(http.StatusOK, gin.H{"shares": v})
	case errors.As(err, &inv):
		c.JSON(http.StatusBadRequest, gin.H{"shares": v, "error": inv.Msg})
	case errors.Is(err, smb.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"shares": v, "error": err.Error()})
	case errors.Is(err, smb.ErrBusy), errors.Is(err, smb.ErrNotInstalled):
		c.JSON(http.StatusConflict, gin.H{"shares": v, "error": err.Error()})
	default:
		log.Printf("shares: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"shares": v, "error": err.Error()})
	}
}
