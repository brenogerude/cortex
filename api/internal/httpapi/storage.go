// internal/httpapi/storage.go
package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/pools"
	"cortex/api/internal/storage"
	"cortex/api/internal/types"
)

// StorageService is scrub, mount and snapshot-target management, implemented
// by storage.Service.
type StorageService interface {
	ScrubAction(ctx context.Context, r types.ScrubActionRequest) (types.StorageResult, error)
	Schedules(ctx context.Context) (types.ScrubSchedules, error)
	SetSchedule(ctx context.Context, sc types.ScrubSchedule) (types.ScrubSchedules, error)
	Candidates(ctx context.Context) (types.MountCandidates, error)
	Mount(ctx context.Context, r types.MountRequest) (types.StorageResult, error)
	Unmount(ctx context.Context, r types.UnmountRequest) (types.StorageResult, error)
	Remount(ctx context.Context, path string) (types.StorageResult, error)
	Remove(ctx context.Context, path string) (types.StorageResult, error)
}

// WithStorage mounts the storage management routes.
func WithStorage(s StorageService) Option { return func(h *handlers) { h.storage = s } }

func registerStorage(api *gin.RouterGroup, h *handlers) {
	if h.storage == nil {
		return
	}
	api.GET("/scrub/schedules", func(c *gin.Context) {
		v, err := h.storage.Schedules(c.Request.Context())
		respondRead(c, v, err)
	})
	api.PUT("/scrub/schedules", func(c *gin.Context) {
		var sc types.ScrubSchedule
		if c.ShouldBindJSON(&sc) != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := h.storage.SetSchedule(c.Request.Context(), sc)
		respondRead(c, v, err)
	})
	api.POST("/scrub", func(c *gin.Context) {
		var r types.ScrubActionRequest
		if c.ShouldBindJSON(&r) != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := h.storage.ScrubAction(c.Request.Context(), r)
		respondStorage(c, v, err)
	})
	api.GET("/mounts/candidates", func(c *gin.Context) {
		v, err := h.storage.Candidates(c.Request.Context())
		respondRead(c, v, err)
	})
	api.POST("/mounts/mount", func(c *gin.Context) {
		var r types.MountRequest
		if c.ShouldBindJSON(&r) != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := h.storage.Mount(c.Request.Context(), r)
		respondStorage(c, v, err)
	})
	api.POST("/mounts/unmount", func(c *gin.Context) {
		var r types.UnmountRequest
		if c.ShouldBindJSON(&r) != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := h.storage.Unmount(c.Request.Context(), r)
		respondStorage(c, v, err)
	})
	pathAction := func(fn func(context.Context, string) (types.StorageResult, error)) gin.HandlerFunc {
		return func(c *gin.Context) {
			var b struct {
				Path string `json:"path"`
			}
			if c.ShouldBindJSON(&b) != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
				return
			}
			v, err := fn(c.Request.Context(), b.Path)
			respondStorage(c, v, err)
		}
	}
	api.POST("/mounts/remount", pathAction(h.storage.Remount))
	api.POST("/mounts/remove", pathAction(h.storage.Remove))
}

// storageStatus maps storage and pool guard errors; the pool manager's errors
// arrive through the pool unmount path.
func storageStatus(err error) (int, string) {
	switch {
	case errors.Is(err, storage.ErrInvalid), errors.Is(err, pools.ErrInvalid):
		return http.StatusBadRequest, err.Error()
	case errors.Is(err, storage.ErrNotFound), errors.Is(err, pools.ErrNotFound):
		return http.StatusNotFound, err.Error()
	case errors.Is(err, storage.ErrConflict), errors.Is(err, pools.ErrConflict):
		return http.StatusConflict, err.Error()
	}
	log.Printf("storage: %v", err)
	return http.StatusInternalServerError, "storage operation failed"
}

func respondRead(c *gin.Context, v any, err error) {
	if err != nil {
		code, msg := storageStatus(err)
		c.JSON(code, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, v)
}

// respondStorage returns the steps with every outcome; a failed step is a 500
// carrying the steps so the UI shows which command failed.
func respondStorage(c *gin.Context, v types.StorageResult, err error) {
	for i := range v.Steps {
		if v.Steps[i].Argv == nil {
			v.Steps[i].Argv = []string{}
		}
	}
	if v.Steps == nil {
		v.Steps = []types.PoolStep{}
	}
	switch {
	case err != nil:
		code, msg := storageStatus(err)
		v.Error = msg
		c.JSON(code, v)
	case v.Error != "":
		c.JSON(http.StatusInternalServerError, v)
	default:
		c.JSON(http.StatusOK, v)
	}
}
