// internal/httpapi/accounts.go - routes for the Users and Groups page. Every
// answer carries the fresh accounts, so the page shows the real state even
// after a refused change. Bodies hold passwords: they are never logged.
package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/accounts"
	"cortex/api/internal/types"
)

// accountsBodyMax bounds a request: the largest is a file of public keys.
const accountsBodyMax = 128 << 10

// AccountsService is implemented by accounts.Service. self is the account
// signed in to this Cortex.
type AccountsService interface {
	Data(ctx context.Context, self string) (types.AccountsData, error)
	CreateUser(ctx context.Context, self string, r types.NewAccount) (types.AccountsData, error)
	ChangeUser(ctx context.Context, self, name string, r types.AccountChange) (types.AccountsData, error)
	DeleteUser(ctx context.Context, self, name string, removeHome bool) (types.AccountsData, error)
	SetPassword(ctx context.Context, self, name, password string) (types.AccountsData, error)
	LockPassword(ctx context.Context, self, name string, locked bool) (types.AccountsData, error)
	SetSSH(ctx context.Context, self, name string, a types.SSHAccess) (types.AccountsData, error)
	AddKeys(ctx context.Context, self, name, text string) (types.AccountsData, error)
	RemoveKey(ctx context.Context, self, name, fingerprint string) (types.AccountsData, error)
	AddSamba(ctx context.Context, self, name string, r types.AccountSamba) (types.AccountsData, error)
	RemoveSamba(ctx context.Context, self, name string) (types.AccountsData, error)
	Confirm(ctx context.Context, self string) (types.AccountsData, error)
	Revert(ctx context.Context, self string) (types.AccountsData, error)
	CreateGroup(ctx context.Context, self string, r types.NewGroup) (types.AccountsData, error)
	SetMembers(ctx context.Context, self, name string, members []string) (types.AccountsData, error)
	DeleteGroup(ctx context.Context, self, name string) (types.AccountsData, error)
	OnRevoke(f func(name string))
}

// WithAccounts mounts the Users and Groups routes.
func WithAccounts(s AccountsService) Option {
	return func(h *handlers) { h.accounts = s }
}

func registerAccounts(api *gin.RouterGroup, h *handlers) {
	s := h.accounts
	if s == nil {
		return
	}
	// The engine behind the login holds the sessions; the one the master
	// reaches a node through has none.
	if !h.auth.SkipAuth() {
		s.OnRevoke(func(name string) { h.auth.RevokeUser(name, nil) })
	}
	// Without a login (the dev loop, the master's way in) nobody is "you".
	self := func(c *gin.Context) string {
		if h.auth.SkipAuth() {
			return ""
		}
		return c.GetString("user")
	}
	// After you change your own password, every other browser signs in again.
	spareSelf := func(c *gin.Context) {
		if name := self(c); name != "" && name == c.Param("name") {
			h.auth.RevokeUser(name, c)
		}
	}
	g := api.Group("/accounts", func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, accountsBodyMax)
	})
	g.GET("", func(c *gin.Context) {
		v, err := s.Data(c.Request.Context(), self(c))
		respondAccounts(c, v, err)
	})
	g.POST("/users", withBody(func(c *gin.Context, r types.NewAccount) {
		v, err := s.CreateUser(c.Request.Context(), self(c), r)
		respondAccounts(c, v, err)
	}))
	g.PUT("/users/:name", withBody(func(c *gin.Context, r types.AccountChange) {
		v, err := s.ChangeUser(c.Request.Context(), self(c), c.Param("name"), r)
		respondAccounts(c, v, err)
	}))
	g.DELETE("/users/:name", func(c *gin.Context) {
		v, err := s.DeleteUser(c.Request.Context(), self(c), c.Param("name"), c.Query("home") == "1")
		respondAccounts(c, v, err)
	})
	g.PUT("/users/:name/password", withBody(func(c *gin.Context, r types.AccountPassword) {
		v, err := s.SetPassword(c.Request.Context(), self(c), c.Param("name"), r.Password)
		if err == nil {
			spareSelf(c)
		}
		respondAccounts(c, v, err)
	}))
	g.PUT("/users/:name/lock", withBody(func(c *gin.Context, r types.AccountLock) {
		v, err := s.LockPassword(c.Request.Context(), self(c), c.Param("name"), r.Locked)
		respondAccounts(c, v, err)
	}))
	g.PUT("/users/:name/ssh", withBody(func(c *gin.Context, r types.AccountSSH) {
		v, err := s.SetSSH(c.Request.Context(), self(c), c.Param("name"), r.Access)
		respondAccounts(c, v, err)
	}))
	g.POST("/users/:name/keys", withBody(func(c *gin.Context, r types.AccountKeys) {
		v, err := s.AddKeys(c.Request.Context(), self(c), c.Param("name"), r.Keys)
		respondAccounts(c, v, err)
	}))
	g.DELETE("/users/:name/keys", func(c *gin.Context) {
		v, err := s.RemoveKey(c.Request.Context(), self(c), c.Param("name"), c.Query("fingerprint"))
		respondAccounts(c, v, err)
	})
	g.PUT("/users/:name/samba", withBody(func(c *gin.Context, r types.AccountSamba) {
		v, err := s.AddSamba(c.Request.Context(), self(c), c.Param("name"), r)
		if err == nil && r.New {
			spareSelf(c)
		}
		respondAccounts(c, v, err)
	}))
	g.DELETE("/users/:name/samba", func(c *gin.Context) {
		v, err := s.RemoveSamba(c.Request.Context(), self(c), c.Param("name"))
		respondAccounts(c, v, err)
	})
	g.POST("/ssh/confirm", func(c *gin.Context) {
		v, err := s.Confirm(c.Request.Context(), self(c))
		respondAccounts(c, v, err)
	})
	g.POST("/ssh/revert", func(c *gin.Context) {
		v, err := s.Revert(c.Request.Context(), self(c))
		respondAccounts(c, v, err)
	})
	g.POST("/groups", withBody(func(c *gin.Context, r types.NewGroup) {
		v, err := s.CreateGroup(c.Request.Context(), self(c), r)
		respondAccounts(c, v, err)
	}))
	g.PUT("/groups/:name", withBody(func(c *gin.Context, r types.GroupMembers) {
		v, err := s.SetMembers(c.Request.Context(), self(c), c.Param("name"), r.Members)
		respondAccounts(c, v, err)
	}))
	g.DELETE("/groups/:name", func(c *gin.Context) {
		v, err := s.DeleteGroup(c.Request.Context(), self(c), c.Param("name"))
		respondAccounts(c, v, err)
	})
}

// withBody reads a JSON body before f; the error never quotes it.
func withBody[T any](f func(c *gin.Context, r T)) gin.HandlerFunc {
	return func(c *gin.Context) {
		var r T
		if err := c.ShouldBindJSON(&r); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return
		}
		f(c, r)
	}
}

func respondAccounts(c *gin.Context, v types.AccountsData, err error) {
	if err == nil {
		c.JSON(http.StatusOK, gin.H{"accounts": v})
		return
	}
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, accounts.ErrInvalid):
		code = http.StatusBadRequest
	case errors.Is(err, accounts.ErrProtected):
		code = http.StatusForbidden
	case errors.Is(err, accounts.ErrNotFound):
		code = http.StatusNotFound
	case errors.Is(err, accounts.ErrBusy), errors.Is(err, accounts.ErrPending):
		code = http.StatusConflict
	default:
		log.Printf("accounts: %v", err)
	}
	body := gin.H{"error": err.Error()}
	if v.Users != nil {
		body["accounts"] = v
	}
	c.JSON(code, body)
}
