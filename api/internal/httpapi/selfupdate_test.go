package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/auth"
	"cortex/api/internal/store"
	"cortex/api/internal/types"
)

func TestSelfUpdateRoute(t *testing.T) {
	cases := []struct {
		given, when, then string
		body              string
		err               error
		wantStatus        int
		wantRestart       bool
	}{
		{given: "a node core that installs the programs", when: "the master posts an update", then: "202, then the restart runs",
			body: `{"master":"http://m","token":"t","arch":"arm64","programs":[],"units":["cortex-agent-opi5"]}`, wantStatus: http.StatusAccepted, wantRestart: true},
		{given: "a download that fails its check", when: "the master posts an update", then: "409 with the reason, no restart",
			body: `{}`, err: errors.New("sha256 mismatch"), wantStatus: http.StatusConflict},
		{given: "a body that is not JSON", when: "the master posts it", then: "400",
			body: `nope`, wantStatus: http.StatusBadRequest},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			restarted := make(chan struct{}, 1)
			f := func(context.Context, types.NodeUpdateRequest) (func(), error) {
				if c.err != nil {
					return nil, c.err
				}
				return func() { restarted <- struct{}{} }, nil
			}
			srv := New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), nil, nil, WithSelfUpdate(f))
			w := httptest.NewRecorder()
			srv.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/node/update", strings.NewReader(c.body)))
			if w.Code != c.wantStatus {
				t.Fatalf("status = %d, want %d (%s)", w.Code, c.wantStatus, w.Body.String())
			}
			select {
			case <-restarted:
				if !c.wantRestart {
					t.Fatal("restarted, want no restart")
				}
			case <-time.After(time.Second):
				if c.wantRestart {
					t.Fatal("no restart")
				}
			}
		})
	}
}

func TestRenameRoute(t *testing.T) {
	cases := []struct {
		given, when, then string
		body              string
		err               error
		wantStatus        int
		wantName          string
	}{
		{given: "a node core", when: "the master asks for a new name", then: "204 and the machine is renamed",
			body: `{"hostname":"opi5"}`, wantStatus: http.StatusNoContent, wantName: "opi5"},
		{given: "hostnamectl failing", when: "the master asks", then: "409 with the reason",
			body: `{"hostname":"opi5"}`, err: errors.New("hostnamectl: denied"), wantStatus: http.StatusConflict, wantName: "opi5"},
		{given: "a body that is not JSON", when: "the master sends it", then: "400",
			body: `nope`, wantStatus: http.StatusBadRequest},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			got := ""
			f := func(_ context.Context, name string) error {
				got = name
				return c.err
			}
			srv := New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), nil, nil, WithRename(f))
			w := httptest.NewRecorder()
			srv.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/api/node/hostname", strings.NewReader(c.body)))
			if w.Code != c.wantStatus || got != c.wantName {
				t.Fatalf("status = %d name %q, want %d %q (%s)", w.Code, got, c.wantStatus, c.wantName, w.Body.String())
			}
		})
	}
}
