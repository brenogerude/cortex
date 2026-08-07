// internal/httpapi/refresh_test.go
package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"

	"cortex/api/internal/auth"
	"cortex/api/internal/store"
)

func TestRefresh(t *testing.T) {
	testCases := []struct {
		given, then string
		refresher   func(ctx context.Context) error
		wantCode    int
		wantCalls   int
	}{
		{"no refresher wired", "it only acknowledges", nil, http.StatusOK, 0},
		{"a refresher that finishes", "the collect runs and 200 returns", func(context.Context) error { return nil }, http.StatusOK, 1},
		{"a refresher that times out", "504 tells the UI it is still running", func(context.Context) error { return context.DeadlineExceeded }, http.StatusGatewayTimeout, 1},
		{"a refresher that fails", "504 is returned, never a 500", func(context.Context) error { return errors.New("boom") }, http.StatusGatewayTimeout, 1},
		{"a client that hung up", "nothing is written", func(context.Context) error { return context.Canceled }, http.StatusOK, 1},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN POST /api/refresh -> THEN "+tc.then, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			calls := 0
			var opts []Option
			if tc.refresher != nil {
				opts = append(opts, WithRefresh(func(ctx context.Context) error { calls++; return tc.refresher(ctx) }))
			}
			spa := fstest.MapFS{"index.html": {Data: []byte("app")}}
			r := New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), nil, spa, opts...)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/refresh", nil))
			if w.Code != tc.wantCode || calls != tc.wantCalls {
				t.Fatalf("code=%d calls=%d body=%s", w.Code, calls, w.Body.String())
			}
		})
	}
}
