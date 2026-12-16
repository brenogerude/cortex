// internal/httpapi/updates.go - routes for the Updates page. An update runs
// as a job: POST answers at once with it, and the page polls GET meanwhile.
// Every answer carries the fresh page.
package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/types"
	"cortex/api/internal/updates"
)

// UpdatesService is implemented by updates.Service.
type UpdatesService interface {
	Data(ctx context.Context) (types.UpdatesData, error)
	Check(ctx context.Context) (types.UpdatesData, error)
	Preview(ctx context.Context, r types.UpdatesRequest) (types.UpdatesPreview, error)
	Update(ctx context.Context, r types.UpdatesRequest) (types.UpdatesData, error)
	RestartServices(ctx context.Context, r types.UpdatesRequest) (types.UpdatesData, error)
	Hold(ctx context.Context, r types.UpdatesHold) (types.UpdatesData, error)
	SetAuto(ctx context.Context, a types.AutoSettings) (types.UpdatesData, error)
	Dismiss(ctx context.Context, id string) (types.UpdatesData, error)
}

// WithUpdates mounts the Updates routes.
func WithUpdates(s UpdatesService) Option {
	return func(h *handlers) { h.updates = s }
}

func registerUpdates(api *gin.RouterGroup, h *handlers) {
	s := h.updates
	if s == nil {
		return
	}
	api.GET("/updates", func(c *gin.Context) {
		v, err := s.Data(c.Request.Context())
		respondUpdates(c, v, err)
	})
	api.POST("/updates/check", func(c *gin.Context) {
		v, err := s.Check(c.Request.Context())
		respondUpdates(c, v, err)
	})
	api.POST("/updates/preview", func(c *gin.Context) {
		r, ok := updatesBody[types.UpdatesRequest](c)
		if !ok {
			return
		}
		p, err := s.Preview(c.Request.Context(), r)
		if err != nil {
			respondUpdates(c, types.UpdatesData{}, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"preview": p})
	})
	api.POST("/updates/run", updatesChange(s.Update))
	api.POST("/updates/services", updatesChange(s.RestartServices))
	api.PUT("/updates/hold", updatesChange(s.Hold))
	api.PUT("/updates/auto", updatesChange(s.SetAuto))
	api.DELETE("/updates/job/:id", func(c *gin.Context) {
		v, err := s.Dismiss(c.Request.Context(), c.Param("id"))
		respondUpdates(c, v, err)
	})
}

func updatesBody[T any](c *gin.Context) (T, bool) {
	var r T
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 256<<10)
	if err := c.ShouldBindJSON(&r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return r, false
	}
	return r, true
}

func updatesChange[T any](f func(context.Context, T) (types.UpdatesData, error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		r, ok := updatesBody[T](c)
		if !ok {
			return
		}
		v, err := f(c.Request.Context(), r)
		respondUpdates(c, v, err)
	}
}

func respondUpdates(c *gin.Context, v types.UpdatesData, err error) {
	if err == nil {
		c.JSON(http.StatusOK, gin.H{"updates": v})
		return
	}
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, updates.ErrInvalid):
		code = http.StatusBadRequest
	case errors.Is(err, updates.ErrBusy):
		code = http.StatusConflict
	default:
		log.Printf("updates: %v", err)
	}
	body := gin.H{"error": err.Error()}
	if v.Packages != nil {
		body["updates"] = v
	}
	c.JSON(code, body)
}
