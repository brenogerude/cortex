// internal/httpapi/container_files.go - the files a container was given:
// browse, edit, apply with a restart, and the earlier texts.
package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/containers"
	"cortex/api/internal/hostfile"
	"cortex/api/internal/types"
)

// EditingService is the part of ContainersService behind these routes.
type EditingService interface {
	Places(ctx context.Context, id string) (types.ContainerPlaces, error)
	Folder(ctx context.Context, id, path string) (types.ContainerFolder, error)
	ReadFile(ctx context.Context, id, path string) (types.ContainerText, error)
	SaveFile(ctx context.Context, id string, d types.ContainerTextEdit, from string) (types.ContainerFileOutcome, error)
	ApplyFile(ctx context.Context, id string, d types.ContainerTextEdit, from string) (types.ContainerFileOutcome, error)
	MakeFile(ctx context.Context, id string, d types.ContainerFileChange, from string) error
	RenameFile(ctx context.Context, id string, d types.ContainerFileChange, from string) error
	RemoveFile(ctx context.Context, id string, d types.ContainerFileChange, from string) error
	FileVersions(ctx context.Context, id, path string) (types.ContainerFileVersions, error)
	FileVersion(ctx context.Context, id, path, version string) (types.ContainerText, error)
}

// registerEditing mounts them under one container.
func registerEditing(one *gin.RouterGroup, s EditingService) {
	one.GET("/places", func(c *gin.Context) {
		v, err := s.Places(c.Request.Context(), c.Param("id"))
		respondFile(c, v, err)
	})
	one.GET("/folder", func(c *gin.Context) {
		v, err := s.Folder(c.Request.Context(), c.Param("id"), c.Query("path"))
		respondFile(c, v, err)
	})
	one.GET("/file", func(c *gin.Context) {
		v, err := s.ReadFile(c.Request.Context(), c.Param("id"), c.Query("path"))
		respondFile(c, v, err)
	})
	one.GET("/file/versions", func(c *gin.Context) {
		v, err := s.FileVersions(c.Request.Context(), c.Param("id"), c.Query("path"))
		respondFile(c, v, err)
	})
	one.GET("/file/versions/:version", func(c *gin.Context) {
		v, err := s.FileVersion(c.Request.Context(), c.Param("id"), c.Query("path"), c.Param("version"))
		respondFile(c, v, err)
	})
	edit := func(run func(context.Context, string, types.ContainerTextEdit, string) (types.ContainerFileOutcome, error)) gin.HandlerFunc {
		return func(c *gin.Context) {
			var d types.ContainerTextEdit
			if !bindContainers(c, &d) {
				return
			}
			v, err := run(c.Request.Context(), c.Param("id"), d, c.ClientIP())
			respondFile(c, v, err)
		}
	}
	one.PUT("/file", edit(s.SaveFile))
	one.POST("/file/apply", edit(s.ApplyFile))
	change := func(run func(context.Context, string, types.ContainerFileChange, string) error) gin.HandlerFunc {
		return func(c *gin.Context) {
			var d types.ContainerFileChange
			if !bindContainers(c, &d) {
				return
			}
			respondFile(c, gin.H{"ok": true}, run(c.Request.Context(), c.Param("id"), d, c.ClientIP()))
		}
	}
	one.POST("/file", change(s.MakeFile))
	one.POST("/file/rename", change(s.RenameFile))
	one.DELETE("/file", change(s.RemoveFile))
}

// respondFile answers 412 when the file is another by now, 422 when it is
// not for this editor. What a file holds is never cached.
func respondFile(c *gin.Context, v any, err error) {
	c.Header("Cache-Control", "no-store")
	var e *hostfile.Error
	switch {
	case err == nil:
		c.JSON(http.StatusOK, v)
	case errors.Is(err, containers.ErrChanged):
		c.JSON(http.StatusPreconditionFailed, gin.H{"error": err.Error()})
	case errors.As(err, &e) && e.Code == hostfile.Missing:
		c.JSON(http.StatusNotFound, gin.H{"error": e.Text})
	case errors.As(err, &e) && e.Code == hostfile.Refused:
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": e.Text})
	default:
		respondAction(c, err)
	}
}
