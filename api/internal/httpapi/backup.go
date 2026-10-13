// internal/httpapi/backup.go - routes for the Backup page. Every answer
// carries the fresh page data, so the page shows the real state even after
// a refused action.
package httpapi

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/backup"
	"cortex/api/internal/types"
)

// BackupService is implemented by backup.Service.
type BackupService interface {
	Data(ctx context.Context) types.BackupData
	Save(ctx context.Context, r types.BackupJobRequest) (types.BackupData, error)
	Delete(ctx context.Context, id string) (types.BackupData, error)
	RunNow(ctx context.Context, id string) (types.BackupData, error)
	Cancel(ctx context.Context) (types.BackupData, error)
	Pause(ctx context.Context) (types.BackupData, error)
	Resume(ctx context.Context) (types.BackupData, error)
	Subscribe() (*types.BackupRun, []types.BackupLogLine, <-chan backup.Event, func())
	Restore(ctx context.Context, r types.RestoreRequest) (types.BackupData, error)
	Browse(ctx context.Context, path string) (types.BrowseData, error)
	DeleteRun(ctx context.Context, id string) (types.BackupData, error)
	ClearHistory(ctx context.Context) (types.BackupData, error)
}

// WithBackup mounts the Backup routes.
func WithBackup(b BackupService) Option {
	return func(h *handlers) { h.backup = b }
}

func registerBackup(api *gin.RouterGroup, h *handlers) {
	if h.backup == nil {
		return
	}
	b := h.backup
	api.GET("/backups", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"backups": b.Data(c.Request.Context())})
	})
	api.POST("/backups/jobs", func(c *gin.Context) {
		var r types.BackupJobRequest
		if err := c.ShouldBindJSON(&r); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := b.Save(c.Request.Context(), r)
		respondBackup(c, v, err)
	})
	api.DELETE("/backups/jobs/:id", func(c *gin.Context) {
		v, err := b.Delete(c.Request.Context(), c.Param("id"))
		respondBackup(c, v, err)
	})
	api.POST("/backups/jobs/:id/run", func(c *gin.Context) {
		v, err := b.RunNow(c.Request.Context(), c.Param("id"))
		respondBackup(c, v, err)
	})
	api.POST("/backups/cancel", func(c *gin.Context) {
		v, err := b.Cancel(c.Request.Context())
		respondBackup(c, v, err)
	})
	api.POST("/backups/pause", func(c *gin.Context) {
		v, err := b.Pause(c.Request.Context())
		respondBackup(c, v, err)
	})
	api.POST("/backups/resume", func(c *gin.Context) {
		v, err := b.Resume(c.Request.Context())
		respondBackup(c, v, err)
	})
	api.GET("/backups/stream", func(c *gin.Context) { backupStream(c, b) })
	api.DELETE("/backups/runs/:id", func(c *gin.Context) {
		v, err := b.DeleteRun(c.Request.Context(), c.Param("id"))
		respondBackup(c, v, err)
	})
	api.DELETE("/backups/runs", func(c *gin.Context) {
		v, err := b.ClearHistory(c.Request.Context())
		respondBackup(c, v, err)
	})
	api.POST("/backups/restore", func(c *gin.Context) {
		var r types.RestoreRequest
		if err := c.ShouldBindJSON(&r); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := b.Restore(c.Request.Context(), r)
		respondBackup(c, v, err)
	})
	api.GET("/backups/browse", func(c *gin.Context) {
		v, err := b.Browse(c.Request.Context(), c.Query("path"))
		if err != nil {
			c.JSON(backupCode(err), gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, v)
	})
}

// backupStream is `tail -f` for the run in progress, over SSE. On connect:
// a "run" frame (the run, or null when idle) and a "lines" frame with the
// last lines of its log; then "line" frames as rsync prints them (each file
// as it is copied, rsync's messages, pauses and rests) and "run" frames on
// every state change and at most once a second for progress. A "done" frame
// carries the finished run. A comment every 15 s keeps proxies from closing
// an idle stream.
func backupStream(c *gin.Context, b BackupService) {
	run, tail, ch, cancel := b.Subscribe()
	defer cancel()
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	id := 0
	frame := func(event string, v any) {
		id++
		writeFrame(c.Writer, event, id, v)
	}
	emit := func(e backup.Event) {
		switch {
		case e.Line != nil:
			frame("line", e.Line)
		case e.Done:
			frame("done", e.Run)
		default:
			frame("run", e.Run)
		}
	}
	frame("run", run)
	frame("lines", tail)
	c.Writer.Flush()
	keep := time.NewTicker(15 * time.Second)
	defer keep.Stop()
	c.Stream(func(w io.Writer) bool {
		select {
		case e := <-ch:
			emit(e)
			// Drain what is already queued into the same flush: a busy
			// copy prints hundreds of file names a second.
			for drained := 0; drained < 200; drained++ {
				select {
				case e := <-ch:
					emit(e)
					continue
				default:
				}
				break
			}
			return true
		case <-keep.C:
			_, _ = io.WriteString(w, ": keep-alive\n\n")
			return true
		case <-c.Request.Context().Done():
			return false
		}
	})
}

func backupCode(err error) int {
	switch {
	case errors.Is(err, backup.ErrInvalid):
		return http.StatusBadRequest
	case errors.Is(err, backup.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, backup.ErrBusy):
		return http.StatusConflict
	}
	log.Printf("backup: %v", err)
	return http.StatusInternalServerError
}

func respondBackup(c *gin.Context, v types.BackupData, err error) {
	if err == nil {
		c.JSON(http.StatusOK, gin.H{"backups": v})
		return
	}
	body := gin.H{"error": err.Error()}
	if v.Jobs != nil {
		body["backups"] = v
	}
	c.JSON(backupCode(err), body)
}
