// internal/httpapi/pools.go
package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/pools"
	"cortex/api/internal/types"
)

// PoolService is the btrfs pool write path, implemented by pools.Service.
type PoolService interface {
	Candidates(ctx context.Context) (types.PoolCandidates, error)
	Create(ctx context.Context, r types.CreatePoolRequest) (types.PoolResult, error)
	AddDevice(ctx context.Context, uuid string, r types.AddPoolDeviceRequest) (types.PoolResult, error)
	Delete(ctx context.Context, uuid string, r types.DeletePoolRequest) (types.PoolResult, error)
	Mount(ctx context.Context, uuid string, recover bool) (types.PoolResult, error)
	FixBootMount(ctx context.Context, uuid string) (types.PoolResult, error)
	Locks() (map[string]bool, error)
	SetLock(ctx context.Context, uuid string, on bool) (types.PoolResult, error)
	Subvolumes(ctx context.Context, uuid string) (types.PoolSubvolumes, error)
	CreateSubvolume(ctx context.Context, uuid string, r types.SubvolumeRequest) (types.PoolResult, error)
	SnapshotSubvolume(ctx context.Context, uuid string, r types.SubvolumeRequest) (types.PoolResult, error)
	SetSubvolumeReadOnly(ctx context.Context, uuid string, r types.SubvolumeRequest) (types.PoolResult, error)
	DeleteSubvolume(ctx context.Context, uuid string, r types.SubvolumeRequest) (types.PoolResult, error)
	Devices(ctx context.Context, uuid string) (types.PoolDevices, error)
	RemoveDevice(ctx context.Context, uuid string, r types.PoolDeviceRequest) (types.PoolResult, error)
	ReplaceDevice(ctx context.Context, uuid string, r types.PoolDeviceRequest) (types.PoolResult, error)
	CancelReplace(ctx context.Context, uuid string) (types.PoolResult, error)
	GrowDevice(ctx context.Context, uuid string, r types.PoolDeviceRequest) (types.PoolResult, error)
	ResetDeviceErrors(ctx context.Context, uuid string, r types.PoolDeviceRequest) (types.PoolResult, error)
	Balance(ctx context.Context, uuid string) (types.PoolBalance, error)
	StartBalance(ctx context.Context, uuid string, r types.BalanceRequest) (types.PoolResult, error)
	BalanceControl(ctx context.Context, uuid, action string) (types.PoolResult, error)
}

// WithPools mounts the pool routes.
func WithPools(s PoolService) Option { return func(h *handlers) { h.pools = s } }

// registerPools mounts pool creation and deletion, member management
// (add, remove, replace, grow, error reset), balance and subvolumes.
func registerPools(api *gin.RouterGroup, h *handlers) {
	if h.pools == nil {
		return
	}
	api.GET("/pools/candidates", h.poolCandidates)
	api.POST("/pools", h.createPool)
	api.POST("/pools/:uuid/devices", h.addPoolDevice)
	api.DELETE("/pools/:uuid", h.deletePool)
	api.POST("/pools/:uuid/mount", h.mountPool)
	api.POST("/pools/:uuid/fix-boot-mount", h.fixBootMount)
	api.GET("/pools/locks", h.poolLocks)
	api.PUT("/pools/:uuid/lock", h.setPoolLock)
	api.GET("/pools/:uuid/subvolumes", func(c *gin.Context) {
		v, err := h.pools.Subvolumes(c.Request.Context(), c.Param("uuid"))
		if err != nil {
			respondPool(c, types.PoolResult{}, err)
			return
		}
		c.JSON(http.StatusOK, v)
	})
	subvol := func(fn func(context.Context, string, types.SubvolumeRequest) (types.PoolResult, error)) gin.HandlerFunc {
		return func(c *gin.Context) {
			var r types.SubvolumeRequest
			if err := c.ShouldBindJSON(&r); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
				return
			}
			v, err := fn(c.Request.Context(), c.Param("uuid"), r)
			respondPool(c, v, err)
		}
	}
	api.POST("/pools/:uuid/subvolumes", subvol(h.pools.CreateSubvolume))
	api.POST("/pools/:uuid/subvolumes/snapshot", subvol(h.pools.SnapshotSubvolume))
	api.POST("/pools/:uuid/subvolumes/readonly", subvol(h.pools.SetSubvolumeReadOnly))
	api.POST("/pools/:uuid/subvolumes/delete", subvol(h.pools.DeleteSubvolume))
	api.GET("/pools/:uuid/devices", func(c *gin.Context) {
		v, err := h.pools.Devices(c.Request.Context(), c.Param("uuid"))
		if err != nil {
			respondPool(c, types.PoolResult{}, err)
			return
		}
		c.JSON(http.StatusOK, v)
	})
	member := func(fn func(context.Context, string, types.PoolDeviceRequest) (types.PoolResult, error)) gin.HandlerFunc {
		return func(c *gin.Context) {
			var r types.PoolDeviceRequest
			if err := c.ShouldBindJSON(&r); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
				return
			}
			v, err := fn(c.Request.Context(), c.Param("uuid"), r)
			respondPool(c, v, err)
		}
	}
	api.POST("/pools/:uuid/devices/remove", member(h.pools.RemoveDevice))
	api.POST("/pools/:uuid/devices/replace", member(h.pools.ReplaceDevice))
	api.POST("/pools/:uuid/devices/grow", member(h.pools.GrowDevice))
	api.POST("/pools/:uuid/devices/reset-errors", member(h.pools.ResetDeviceErrors))
	api.GET("/pools/:uuid/balance", func(c *gin.Context) {
		v, err := h.pools.Balance(c.Request.Context(), c.Param("uuid"))
		if err != nil {
			respondPool(c, types.PoolResult{}, err)
			return
		}
		c.JSON(http.StatusOK, v)
	})
	api.POST("/pools/:uuid/balance", func(c *gin.Context) {
		var r types.BalanceRequest
		if err := c.ShouldBindJSON(&r); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := h.pools.StartBalance(c.Request.Context(), c.Param("uuid"), r)
		respondPool(c, v, err)
	})
	api.POST("/pools/:uuid/balance/:action", func(c *gin.Context) {
		v, err := h.pools.BalanceControl(c.Request.Context(), c.Param("uuid"), c.Param("action"))
		respondPool(c, v, err)
	})
	api.POST("/pools/:uuid/replace/cancel", func(c *gin.Context) {
		v, err := h.pools.CancelReplace(c.Request.Context(), c.Param("uuid"))
		respondPool(c, v, err)
	})
}

func (h *handlers) poolCandidates(c *gin.Context) {
	v, err := h.pools.Candidates(c.Request.Context())
	if err != nil {
		respondPool(c, types.PoolResult{}, err)
		return
	}
	c.JSON(http.StatusOK, v)
}

func (h *handlers) createPool(c *gin.Context) {
	var r types.CreatePoolRequest
	if err := c.ShouldBindJSON(&r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	v, err := h.pools.Create(c.Request.Context(), r)
	respondPool(c, v, err)
}

func (h *handlers) addPoolDevice(c *gin.Context) {
	var r types.AddPoolDeviceRequest
	if err := c.ShouldBindJSON(&r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	v, err := h.pools.AddDevice(c.Request.Context(), c.Param("uuid"), r)
	respondPool(c, v, err)
}

func (h *handlers) deletePool(c *gin.Context) {
	var r types.DeletePoolRequest
	if err := c.ShouldBindJSON(&r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	v, err := h.pools.Delete(c.Request.Context(), c.Param("uuid"), r)
	respondPool(c, v, err)
}

// mountPool brings back a pool that was unmounted (for a power-off, or one
// that missed its boot mount). The body is optional: {"recover": true} moves
// stray files out of the mount point into the pool instead of refusing.
func (h *handlers) mountPool(c *gin.Context) {
	var r types.MountPoolRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&r); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
	}
	v, err := h.pools.Mount(c.Request.Context(), c.Param("uuid"), r.Recover)
	respondPool(c, v, err)
}

// fixBootMount sets a pool's /etc/fstab options to Cortex's standard.
func (h *handlers) fixBootMount(c *gin.Context) {
	v, err := h.pools.FixBootMount(c.Request.Context(), c.Param("uuid"))
	respondPool(c, v, err)
}

// respondPool maps guard errors to 400/404/409 with the reason, and a run that
// stopped at a failed step to 500 carrying the steps so the UI shows where.
func respondPool(c *gin.Context, v types.PoolResult, err error) {
	// A file step (the fstab line) has no argv; send [] rather than null so the
	// client can always treat argv as a list.
	for i := range v.Steps {
		if v.Steps[i].Argv == nil {
			v.Steps[i].Argv = []string{}
		}
	}
	switch {
	case errors.Is(err, pools.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, pools.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, pools.ErrConflict):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case err != nil:
		log.Printf("pools: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "pool operation failed"})
	case v.Error != "":
		c.JSON(http.StatusInternalServerError, v)
	default:
		c.JSON(http.StatusOK, v)
	}
}

// poolLocks lists the pools whose mount point lock is on.
func (h *handlers) poolLocks(c *gin.Context) {
	m, err := h.pools.Locks()
	if err != nil {
		respondPool(c, types.PoolResult{}, err)
		return
	}
	c.JSON(http.StatusOK, types.PoolLocks{Locked: m})
}

// setPoolLock turns a pool's mount point lock on or off, applied at once.
func (h *handlers) setPoolLock(c *gin.Context) {
	var r types.PoolLockRequest
	if err := c.ShouldBindJSON(&r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	v, err := h.pools.SetLock(c.Request.Context(), c.Param("uuid"), r.Enabled)
	respondPool(c, v, err)
}
