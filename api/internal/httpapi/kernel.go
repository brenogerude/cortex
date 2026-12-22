// internal/httpapi/kernel.go - routes for the Kernel page. A change answers at
// once and is applied behind; the page polls GET meanwhile. Every answer
// carries the fresh page.
package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/kernel"
	"cortex/api/internal/types"
)

// KernelService is implemented by kernel.Service.
type KernelService interface {
	Data(ctx context.Context) (types.KernelData, error)
	Driver(ctx context.Context, name string) (types.KernelDriver, error)
	Catalog(ctx context.Context) types.KernelCatalog
	SetOption(ctx context.Context, r types.KernelOptionRequest) (types.KernelData, error)
	SetFlag(ctx context.Context, r types.KernelFlagRequest) (types.KernelData, error)
	EndTrial(ctx context.Context, r types.KernelTrialRequest) (types.KernelData, error)
}

// WithKernel mounts the Kernel routes.
func WithKernel(s KernelService) Option {
	return func(h *handlers) { h.kernel = s }
}

func registerKernel(api *gin.RouterGroup, h *handlers) {
	s := h.kernel
	if s == nil {
		return
	}
	api.GET("/kernel", func(c *gin.Context) {
		v, err := s.Data(c.Request.Context())
		respondKernel(c, v, err)
	})
	api.GET("/kernel/catalog", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"catalog": s.Catalog(c.Request.Context())})
	})
	api.GET("/kernel/drivers/:name", func(c *gin.Context) {
		d, err := s.Driver(c.Request.Context(), c.Param("name"))
		if err != nil {
			respondKernel(c, types.KernelData{}, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"driver": d})
	})
	api.PUT("/kernel/option", kernelChange(s.SetOption))
	api.PUT("/kernel/flag", kernelChange(s.SetFlag))
	api.POST("/kernel/trial", kernelChange(s.EndTrial))
}

func kernelChange[T any](f func(context.Context, T) (types.KernelData, error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		var r T
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
		if err := c.ShouldBindJSON(&r); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		v, err := f(c.Request.Context(), r)
		respondKernel(c, v, err)
	}
}

func respondKernel(c *gin.Context, v types.KernelData, err error) {
	if err == nil {
		c.JSON(http.StatusOK, gin.H{"kernel": v})
		return
	}
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, kernel.ErrInvalid):
		code = http.StatusBadRequest
	case errors.Is(err, kernel.ErrBusy):
		code = http.StatusConflict
	default:
		log.Printf("kernel: %v", err)
	}
	body := gin.H{"error": err.Error()}
	if v.Flags != nil {
		body["kernel"] = v
	}
	c.JSON(code, body)
}
