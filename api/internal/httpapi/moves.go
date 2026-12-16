// internal/httpapi/moves.go - moving stacks between machines: the page's
// routes on the master (/api/moves), and the part each machine's containers
// module does for it (/api/containers/move).
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/containers"
	"cortex/api/internal/moves"
	"cortex/api/internal/types"
	"cortex/api/pkg/shared/rpc"
)

// MovesService is the master's side (moves.Service).
type MovesService interface {
	List() types.Moves
	Look(ctx context.Context, p types.MovePlan) (types.MoveSource, error)
	Sizes(ctx context.Context, from string, p types.MovePaths) (types.MoveSizes, error)
	Check(ctx context.Context, p types.MovePlan) (types.MoveCheck, error)
	Pointers(ctx context.Context, p types.MovePlan) (types.MovePointers, error)
	Start(ctx context.Context, p types.MovePlan) (types.Move, error)
	Act(ctx context.Context, id, verb string) (types.Move, error)
	Forget(id string) error
}

// WithMoves mounts /api/moves.
func WithMoves(s MovesService) Option { return func(h *handlers) { h.moves = s } }

func registerMoves(api *gin.RouterGroup, h *handlers) {
	s := h.moves
	if s == nil {
		return
	}
	ctx := func(c *gin.Context) context.Context { return c.Request.Context() }
	api.GET("/moves", func(c *gin.Context) { c.JSON(http.StatusOK, s.List()) })
	plan := func(run func(c *gin.Context, p types.MovePlan) (any, error)) gin.HandlerFunc {
		return func(c *gin.Context) {
			var p types.MovePlan
			if !bindContainers(c, &p) {
				return
			}
			v, err := run(c, p)
			respondMove(c, v, err)
		}
	}
	api.POST("/moves/look", plan(func(c *gin.Context, p types.MovePlan) (any, error) { return s.Look(ctx(c), p) }))
	api.POST("/moves/check", plan(func(c *gin.Context, p types.MovePlan) (any, error) { return s.Check(ctx(c), p) }))
	api.POST("/moves/pointers", plan(func(c *gin.Context, p types.MovePlan) (any, error) { return s.Pointers(ctx(c), p) }))
	api.POST("/moves", plan(func(c *gin.Context, p types.MovePlan) (any, error) { return s.Start(ctx(c), p) }))
	api.POST("/moves/sizes", func(c *gin.Context) {
		var p types.MovePaths
		if !bindContainers(c, &p) {
			return
		}
		v, err := s.Sizes(ctx(c), c.Query("from"), p)
		respondMove(c, v, err)
	})
	for _, verb := range []string{"switch", "cancel", "retry"} {
		api.POST("/moves/:id/"+verb, func(c *gin.Context) {
			v, err := s.Act(ctx(c), c.Param("id"), verb)
			respondMove(c, v, err)
		})
	}
	api.DELETE("/moves/:id", func(c *gin.Context) { respondMove(c, gin.H{"ok": true}, s.Forget(c.Param("id"))) })
}

func respondMove(c *gin.Context, v any, err error) {
	c.Header("Cache-Control", "no-store") // a stack's variables may be in it
	switch {
	case err == nil:
		c.JSON(http.StatusOK, v)
	case errors.Is(err, moves.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, moves.ErrConfirm):
		c.JSON(http.StatusPreconditionRequired, gin.H{"error": err.Error()})
	default:
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	}
}

// MovingService is what a machine does for a move (containers.Service).
type MovingService interface {
	Look(ctx context.Context, w types.MoveWhat) (types.MoveSource, error)
	Sizes(ctx context.Context, paths []string) (types.MoveSizes, error)
	Folders(ctx context.Context, path string) (types.ContainerFolders, error)
	MoveCheck(ctx context.Context, p types.MovePlan) (types.MoveCheck, error)
	Pointers(ctx context.Context, l types.MoveLookup) (types.MovePointers, error)
	Receive(ctx context.Context, b types.MoveBegin, from string) error
	Prepare(ctx context.Context, st types.MoveStep, from string) (types.StackJob, error)
	JobNow(stack string) (types.StackJobNow, error)
	Health(ctx context.Context, id string) (types.MoveHealth, error)
	Leave(ctx context.Context, m types.MoveStop, from string) error
	Return(ctx context.Context, id, from string) error
	Forget(ctx context.Context, id, from string) (types.MoveLeft, error)
	Ports(ctx context.Context, id string) (types.MoveHealth, error)
	Arrived(id string) error
	Drop(ctx context.Context, id, from string) error
	SendCopy(ctx context.Context, source string, w containers.Wire) error
	ReceiveCopy(ctx context.Context, id, source string, w containers.Wire) error
}

func registerMoving(api *gin.RouterGroup, s MovingService) {
	g := api.Group("/containers/move")
	ctx := func(c *gin.Context) context.Context { return c.Request.Context() }
	ok := gin.H{"ok": true}
	g.POST("/look", func(c *gin.Context) {
		var w types.MoveWhat
		if !bindContainers(c, &w) {
			return
		}
		v, err := s.Look(ctx(c), w)
		respondMoving(c, v, err)
	})
	g.POST("/sizes", func(c *gin.Context) {
		var p types.MovePaths
		if !bindContainers(c, &p) {
			return
		}
		v, err := s.Sizes(ctx(c), p.Paths)
		respondMoving(c, v, err)
	})
	g.GET("/folders", func(c *gin.Context) {
		v, err := s.Folders(ctx(c), c.Query("path"))
		respondMoving(c, v, err)
	})
	g.POST("/check", func(c *gin.Context) {
		var p types.MovePlan
		if !bindContainers(c, &p) {
			return
		}
		v, err := s.MoveCheck(ctx(c), p)
		respondMoving(c, v, err)
	})
	g.POST("/pointers", func(c *gin.Context) {
		var l types.MoveLookup
		if !bindContainers(c, &l) {
			return
		}
		v, err := s.Pointers(ctx(c), l)
		respondMoving(c, v, err)
	})
	g.POST("/receive", func(c *gin.Context) {
		var b types.MoveBegin
		if !bindContainers(c, &b) {
			return
		}
		respondMoving(c, ok, s.Receive(ctx(c), b, c.ClientIP()))
	})
	g.POST("/prepare", func(c *gin.Context) {
		var st types.MoveStep
		if !bindContainers(c, &st) {
			return
		}
		v, err := s.Prepare(ctx(c), st, c.ClientIP())
		respondMoving(c, v, err)
	})
	g.GET("/job", func(c *gin.Context) {
		v, err := s.JobNow(c.Query("stack"))
		respondMoving(c, v, err)
	})
	g.GET("/health", func(c *gin.Context) {
		v, err := s.Health(ctx(c), c.Query("id"))
		respondMoving(c, v, err)
	})
	g.POST("/leave", func(c *gin.Context) {
		var m types.MoveStop
		if !bindContainers(c, &m) {
			return
		}
		respondMoving(c, ok, s.Leave(ctx(c), m, c.ClientIP()))
	})
	for verb, run := range map[string]func(ctx context.Context, id, from string) error{
		"return": s.Return, "drop": s.Drop,
		"arrived": func(_ context.Context, id, _ string) error { return s.Arrived(id) },
	} {
		g.POST("/"+verb, func(c *gin.Context) {
			var st types.MoveStep
			if !bindContainers(c, &st) {
				return
			}
			respondMoving(c, ok, run(ctx(c), st.ID, c.ClientIP()))
		})
	}
	g.POST("/forget", func(c *gin.Context) {
		var st types.MoveStep
		if !bindContainers(c, &st) {
			return
		}
		v, err := s.Forget(ctx(c), st.ID, c.ClientIP())
		respondMoving(c, v, err)
	})
	g.GET("/ports", func(c *gin.Context) {
		v, err := s.Ports(ctx(c), c.Query("id"))
		respondMoving(c, v, err)
	})
	g.GET("/send", func(c *gin.Context) {
		copyOver(c, func(w containers.Wire) error { return s.SendCopy(ctx(c), c.Query("source"), w) })
	})
	g.GET("/receive", func(c *gin.Context) {
		copyOver(c, func(w containers.Wire) error { return s.ReceiveCopy(ctx(c), c.Query("id"), c.Query("source"), w) })
	})
}

// respondMoving answers the master. 423 asks it to come back later.
func respondMoving(c *gin.Context, v any, err error) {
	c.Header("Cache-Control", "no-store")
	switch {
	case errors.Is(err, containers.ErrBusy):
		c.JSON(http.StatusLocked, gin.H{"error": err.Error()})
	case errors.Is(err, containers.ErrName):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, containers.ErrConfirm):
		c.JSON(http.StatusPreconditionRequired, gin.H{"error": err.Error()})
	case errors.Is(err, containers.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "it no longer exists on this machine"})
	case err != nil:
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	default:
		c.JSON(http.StatusOK, v)
	}
}

func copyOver(c *gin.Context, run func(containers.Wire) error) {
	call := rpc.Attached(c.Request.Context())
	if call == nil {
		c.JSON(http.StatusUpgradeRequired, gin.H{"error": "only the master copies"})
		return
	}
	respondMoving(c, gin.H{"ok": true}, run(wire{call}))
}

// wire is a copy's way to the other machine: the call it came on.
type wire struct{ rpc.AttachStream }

func (w wire) Send(data []byte, note *containers.CopyNote) error {
	if note == nil {
		return w.AttachStream.Send(&rpc.AttachFrame{Data: data, Raw: true})
	}
	b, err := json.Marshal(note)
	if err != nil {
		return err
	}
	return w.AttachStream.Send(&rpc.AttachFrame{Note: b})
}

func (w wire) Recv() ([]byte, *containers.CopyNote, error) {
	f, err := w.AttachStream.Recv()
	if err != nil || f.Note == nil {
		return f.Data, nil, err
	}
	n := new(containers.CopyNote)
	return nil, n, json.Unmarshal(f.Note, n)
}
