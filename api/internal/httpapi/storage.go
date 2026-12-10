// internal/httpapi/storage.go
package httpapi

import (
	"bufio"
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strconv"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/pools"
	"cortex/api/internal/storage"
	"cortex/api/internal/types"
)

// StorageService is scrub, mount and snapshot policy management, implemented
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
	SnapshotPolicies(ctx context.Context) (types.SnapshotPolicies, error)
	SavePolicy(ctx context.Context, p types.SnapshotPolicy) (types.SnapshotPolicies, error)
	DeletePolicy(ctx context.Context, id string, removeSnapshots bool) (types.StorageResult, error)
	RunPolicy(ctx context.Context, id string) (types.StorageResult, error)
	PathInfo(ctx context.Context, path string) (types.SnapshotPathInfo, error)
	ConvertToSubvolume(ctx context.Context, path string) (types.StorageResult, error)
	Leftovers(ctx context.Context, mount string) (types.Leftovers, error)
	CompareLeftover(ctx context.Context, path string) (types.LeftoverCompare, error)
	RemoveLeftover(ctx context.Context, r types.LeftoverRemoveRequest) (types.StorageResult, error)
	BrowseSnapshot(ctx context.Context, snapshot, path string) (types.SnapshotBrowse, error)
	OpenDownload(ctx context.Context, snapshot, path string) (*storage.SnapshotDownload, error)
	RestoreSnapshot(ctx context.Context, r types.SnapshotRestoreRequest) (types.StorageResult, error)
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
	registerSnapshots(api, h, pathAction)
}

func registerSnapshots(api *gin.RouterGroup, h *handlers, pathAction func(func(context.Context, string) (types.StorageResult, error)) gin.HandlerFunc) {
	api.GET("/snapshots/policies", func(c *gin.Context) {
		v, err := h.storage.SnapshotPolicies(c.Request.Context())
		respondRead(c, v, err)
	})
	api.PUT("/snapshots/policies", func(c *gin.Context) {
		var p types.SnapshotPolicy
		if c.ShouldBindJSON(&p) != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := h.storage.SavePolicy(c.Request.Context(), p)
		respondRead(c, v, err)
	})
	api.POST("/snapshots/policies/delete", func(c *gin.Context) {
		var b struct {
			ID              string `json:"id"`
			RemoveSnapshots bool   `json:"removeSnapshots"`
		}
		if c.ShouldBindJSON(&b) != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := h.storage.DeletePolicy(c.Request.Context(), b.ID, b.RemoveSnapshots)
		respondStorage(c, v, err)
	})
	api.POST("/snapshots/run", func(c *gin.Context) {
		var b struct {
			ID string `json:"id"`
		}
		if c.ShouldBindJSON(&b) != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := h.storage.RunPolicy(c.Request.Context(), b.ID)
		respondStorage(c, v, err)
	})
	api.GET("/snapshots/path", func(c *gin.Context) {
		v, err := h.storage.PathInfo(c.Request.Context(), c.Query("path"))
		respondRead(c, v, err)
	})
	api.POST("/snapshots/convert", pathAction(h.storage.ConvertToSubvolume))
	// The originals conversions keep aside (<name>.before-subvolume).
	api.GET("/snapshots/leftovers", func(c *gin.Context) {
		v, err := h.storage.Leftovers(c.Request.Context(), c.Query("mount"))
		respondRead(c, v, err)
	})
	api.GET("/snapshots/leftovers/compare", func(c *gin.Context) {
		v, err := h.storage.CompareLeftover(c.Request.Context(), c.Query("path"))
		respondRead(c, v, err)
	})
	// Snapshots as a file history: browse one, download from it, restore.
	api.GET("/snapshots/browse", func(c *gin.Context) {
		v, err := h.storage.BrowseSnapshot(c.Request.Context(), c.Query("snapshot"), c.Query("path"))
		respondRead(c, v, err)
	})
	// A .../stream path: the master relays it chunk by chunk to a node.
	api.GET("/snapshots/download/stream", func(c *gin.Context) {
		d, err := h.storage.OpenDownload(c.Request.Context(), c.Query("snapshot"), c.Query("path"))
		if err != nil {
			code, msg := storageStatus(err)
			c.JSON(code, gin.H{"error": msg})
			return
		}
		c.Header("Content-Type", d.ContentType)
		c.Header("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(d.Name))
		if d.Size >= 0 {
			c.Header("Content-Length", strconv.FormatInt(d.Size, 10))
		}
		c.Status(http.StatusOK)
		bw := bufio.NewWriterSize(flushWriter{c.Writer}, 512<<10)
		if err := d.Send(bw); err != nil {
			log.Printf("storage: download %s %s: %v", c.Query("snapshot"), c.Query("path"), err)
			return
		}
		_ = bw.Flush()
	})
	api.POST("/snapshots/restore", func(c *gin.Context) {
		var b types.SnapshotRestoreRequest
		if c.ShouldBindJSON(&b) != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := h.storage.RestoreSnapshot(c.Request.Context(), b)
		respondStorage(c, v, err)
	})
	api.POST("/snapshots/leftovers/remove", func(c *gin.Context) {
		var b types.LeftoverRemoveRequest
		if c.ShouldBindJSON(&b) != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := h.storage.RemoveLeftover(c.Request.Context(), b)
		respondStorage(c, v, err)
	})
}

// flushWriter flushes every write, so a relayed download goes out as it is
// read instead of piling up in memory.
type flushWriter struct{ w gin.ResponseWriter }

func (f flushWriter) Write(b []byte) (int, error) {
	n, err := f.w.Write(b)
	f.w.Flush()
	return n, err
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
