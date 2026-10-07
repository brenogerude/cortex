// internal/httpapi/system.go - routes for the Services page (systemd) and the
// Scheduler page (cron and timers). Every mutating answer carries the fresh
// list, so the page shows the real state even after a refused action.
package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/scheduler"
	"cortex/api/internal/services"
	"cortex/api/internal/types"
)

// ServicesService is implemented by services.Service.
type ServicesService interface {
	List(ctx context.Context) (types.ServicesData, error)
	Detail(ctx context.Context, name string) (types.ServiceDetail, error)
	Action(ctx context.Context, name string, a types.ServiceAction) (types.ServicesData, error)
	Create(ctx context.Context, sp types.ServiceSpec) (types.ServicesData, error)
	Delete(ctx context.Context, name string) (types.ServicesData, error)
}

// SchedulerService is implemented by scheduler.Service.
type SchedulerService interface {
	List(ctx context.Context) (types.SchedulerData, error)
	Save(ctx context.Context, r types.CronJobRequest) (types.SchedulerData, error)
	Delete(ctx context.Context, id, rev string) (types.SchedulerData, error)
}

// WithSystem mounts the Services and Scheduler routes.
func WithSystem(sv ServicesService, sc SchedulerService) Option {
	return func(h *handlers) { h.services, h.scheduler = sv, sc }
}

func registerSystem(api *gin.RouterGroup, h *handlers) {
	if h.services != nil {
		api.GET("/services", func(c *gin.Context) {
			v, err := h.services.List(c.Request.Context())
			respondServices(c, v, err)
		})
		api.GET("/services/:name", func(c *gin.Context) {
			v, err := h.services.Detail(c.Request.Context(), c.Param("name"))
			if err != nil {
				c.JSON(serviceCode(err), gin.H{"error": err.Error()})
				return
			}
			c.JSON(http.StatusOK, v)
		})
		api.POST("/services", func(c *gin.Context) {
			var sp types.ServiceSpec
			if err := c.ShouldBindJSON(&sp); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
				return
			}
			v, err := h.services.Create(c.Request.Context(), sp)
			respondServices(c, v, err)
		})
		api.POST("/services/:name/action", func(c *gin.Context) {
			var r types.ServiceActionRequest
			if err := c.ShouldBindJSON(&r); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
				return
			}
			v, err := h.services.Action(c.Request.Context(), c.Param("name"), r.Action)
			respondServices(c, v, err)
		})
		api.DELETE("/services/:name", func(c *gin.Context) {
			v, err := h.services.Delete(c.Request.Context(), c.Param("name"))
			respondServices(c, v, err)
		})
	}
	if h.scheduler != nil {
		api.GET("/scheduler", func(c *gin.Context) {
			v, err := h.scheduler.List(c.Request.Context())
			respondScheduler(c, v, err)
		})
		api.POST("/scheduler/jobs", func(c *gin.Context) {
			var r types.CronJobRequest
			if err := c.ShouldBindJSON(&r); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
				return
			}
			v, err := h.scheduler.Save(c.Request.Context(), r)
			respondScheduler(c, v, err)
		})
		api.DELETE("/scheduler/jobs/:id", func(c *gin.Context) {
			v, err := h.scheduler.Delete(c.Request.Context(), c.Param("id"), c.Query("rev"))
			respondScheduler(c, v, err)
		})
	}
}

func serviceCode(err error) int {
	switch {
	case errors.Is(err, services.ErrInvalid):
		return http.StatusBadRequest
	case errors.Is(err, services.ErrProtected):
		return http.StatusForbidden
	case errors.Is(err, services.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, services.ErrConflict), errors.Is(err, services.ErrBusy):
		return http.StatusConflict
	}
	return http.StatusInternalServerError
}

func respondServices(c *gin.Context, v types.ServicesData, err error) {
	if err == nil {
		c.JSON(http.StatusOK, gin.H{"services": v})
		return
	}
	code := serviceCode(err)
	if code == http.StatusInternalServerError {
		log.Printf("services: %v", err)
	}
	body := gin.H{"error": err.Error()}
	if v.Services != nil {
		body["services"] = v
	}
	c.JSON(code, body)
}

func respondScheduler(c *gin.Context, v types.SchedulerData, err error) {
	if err == nil {
		c.JSON(http.StatusOK, gin.H{"scheduler": v})
		return
	}
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, scheduler.ErrInvalid):
		code = http.StatusBadRequest
	case errors.Is(err, scheduler.ErrNotFound):
		code = http.StatusNotFound
	case errors.Is(err, scheduler.ErrStale), errors.Is(err, scheduler.ErrBusy):
		code = http.StatusConflict
	default:
		log.Printf("scheduler: %v", err)
	}
	body := gin.H{"error": err.Error()}
	if v.Jobs != nil {
		body["scheduler"] = v
	}
	c.JSON(code, body)
}
