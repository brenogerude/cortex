// internal/httpapi/disks.go
package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/disks"
	"cortex/api/internal/types"
)

// DiskService is the disk registry's write path, implemented by disks.Service.
type DiskService interface {
	Update(id string, p disks.Patch) (types.DisksData, error)
	RenameBay(no int, label string) (types.DisksData, error)
	Forget(id string) (types.DisksData, error)
	Locate(id string) error
	Power(ctx context.Context, ids []string, r types.DiskPowerRequest) (types.DiskPowerResult, error)
	PowerBays(ctx context.Context, r types.DiskPowerRequest) (types.DiskPowerResult, error)
	SetBridgeMode(id, mode string) (types.DisksData, error)
	SetSataCap(ctx context.Context, id string, r types.SataCapRequest) (types.DisksData, error)
	MarkKernelSeen() (types.DisksData, error)
}

// Option configures optional subsystems on the engine.
type Option func(*handlers)

// WithDisks mounts the disk registry routes.
func WithDisks(s DiskService) Option { return func(h *handlers) { h.disks = s } }

func registerDisks(api *gin.RouterGroup, h *handlers) {
	if h.disks == nil {
		return
	}
	api.PATCH("/disks/:id", h.updateDisk)
	api.DELETE("/disks/:id", h.forgetDisk)
	api.POST("/disks/:id/locate", h.locateDisk)
	api.POST("/disks/:id/power", h.powerDisk)
	api.POST("/bays/power", h.powerBays)
	api.PATCH("/bays/:no", h.renameBay)
	api.PUT("/usb-bridges/:id", h.setBridgeMode)
	api.POST("/disks/:id/sata-speed", h.setSataCap)
	api.POST("/kernel-events/seen", func(c *gin.Context) {
		v, err := h.disks.MarkKernelSeen()
		respondDisks(c, v, err)
	})
}

// setSataCap caps a Seagate drive's SATA link speed.
func (h *handlers) setSataCap(c *gin.Context) {
	var r types.SataCapRequest
	if err := c.ShouldBindJSON(&r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	v, err := h.disks.SetSataCap(c.Request.Context(), c.Param("id"), r)
	respondDisks(c, v, err)
}

// setBridgeMode stores and applies a USB bridge model's mode.
func (h *handlers) setBridgeMode(c *gin.Context) {
	var r types.BridgeModeRequest
	if err := c.ShouldBindJSON(&r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	v, err := h.disks.SetBridgeMode(c.Param("id"), r.Mode)
	respondDisks(c, v, err)
}

func (h *handlers) updateDisk(c *gin.Context) {
	var p disks.Patch
	if err := c.ShouldBindJSON(&p); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	v, err := h.disks.Update(c.Param("id"), p)
	respondDisks(c, v, err)
}

func (h *handlers) forgetDisk(c *gin.Context) {
	v, err := h.disks.Forget(c.Param("id"))
	respondDisks(c, v, err)
}

func (h *handlers) locateDisk(c *gin.Context) {
	err := h.disks.Locate(c.Param("id"))
	switch {
	case err == nil:
		c.JSON(http.StatusAccepted, gin.H{"seconds": int(disks.LocateDuration.Seconds())})
	case errors.Is(err, disks.ErrBusy):
		c.JSON(http.StatusConflict, gin.H{"error": "locate already running"})
	default:
		respondDisks(c, types.DisksData{}, err)
	}
}

func (h *handlers) renameBay(c *gin.Context) {
	no, err := strconv.Atoi(c.Param("no"))
	var body struct {
		Label string `json:"label"`
	}
	if err != nil || c.ShouldBindJSON(&body) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	v, err := h.disks.RenameBay(no, body.Label)
	respondDisks(c, v, err)
}

func (h *handlers) powerDisk(c *gin.Context) {
	var r types.DiskPowerRequest
	if err := c.ShouldBindJSON(&r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	v, err := h.disks.Power(c.Request.Context(), []string{c.Param("id")}, r)
	respondPower(c, v, err)
}

func (h *handlers) powerBays(c *gin.Context) {
	var r types.DiskPowerRequest
	if err := c.ShouldBindJSON(&r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	v, err := h.disks.PowerBays(c.Request.Context(), r)
	respondPower(c, v, err)
}

// respondPower sends the result with every outcome: a pool guard refusal is a
// 409 carrying the pools and the text to type, so the UI can ask for it.
func respondPower(c *gin.Context, v types.DiskPowerResult, err error) {
	var inv disks.InvalidError
	if v.Disks == nil {
		v.Disks = []types.DiskPowerStep{}
	}
	if v.Pools == nil {
		v.Pools = []types.PoolHold{}
	}
	if v.Unmounted == nil {
		v.Unmounted = []string{}
	}
	body := gin.H{"result": v}
	switch {
	case err == nil && v.Error != "":
		body["error"] = v.Error
		c.JSON(http.StatusInternalServerError, body)
	case err == nil:
		c.JSON(http.StatusOK, body)
	case errors.Is(err, disks.ErrPoolHeld):
		body["error"] = "unmount the pool first: type " + v.Confirm + " to confirm"
		c.JSON(http.StatusConflict, body)
	case errors.As(err, &inv):
		body["error"] = inv.Msg
		c.JSON(http.StatusBadRequest, body)
	case errors.Is(err, disks.ErrNotFound):
		body["error"] = "disk not found"
		c.JSON(http.StatusNotFound, body)
	case errors.Is(err, disks.ErrNotPresent):
		body["error"] = "disk is not attached"
		c.JSON(http.StatusConflict, body)
	default:
		log.Printf("disks: power: %v", err)
		body["error"] = "power action failed"
		c.JSON(http.StatusInternalServerError, body)
	}
}

// respondDisks maps registry errors to status codes. Validation messages are
// ours and safe to show; anything else becomes a generic 500.
func respondDisks(c *gin.Context, v types.DisksData, err error) {
	var inv disks.InvalidError
	switch {
	case err == nil:
		c.JSON(http.StatusOK, v)
	case errors.As(err, &inv):
		c.JSON(http.StatusBadRequest, gin.H{"error": inv.Msg})
	case errors.Is(err, disks.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "disk not found"})
	case errors.Is(err, disks.ErrNotPresent):
		c.JSON(http.StatusConflict, gin.H{"error": "disk is not attached"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "disk operation failed"})
	}
}
