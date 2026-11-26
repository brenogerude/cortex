package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"cortex/api/internal/auth"
	"cortex/api/internal/power"
	"cortex/api/internal/store"
)

func TestPowerRoutes(t *testing.T) {
	cases := []struct {
		given, when, then string
		path, body        string
		prepareErr        error
		code              int
		ran               string // what this instance ran
		went              string // what the master's cluster was asked
	}{
		{given: "an instance", when: "its own machine is restarted", then: "202, then it runs",
			path: "/api/power", body: `{"action":"reboot"}`, code: http.StatusAccepted, ran: "reboot"},
		{given: "an instance", when: "its own machine is shut down", then: "202, then it runs",
			path: "/api/power", body: `{"action":"poweroff"}`, code: http.StatusAccepted, ran: "poweroff"},
		{given: "an instance", when: "an unknown action is asked", then: "400, nothing runs",
			path: "/api/power", body: `{"action":"suspend"}`, prepareErr: fmt.Errorf("%w: suspend", power.ErrInvalid), code: http.StatusBadRequest},
		{given: "an instance whose check fails", when: "a restart is asked", then: "409, nothing runs",
			path: "/api/power", body: `{"action":"reboot"}`, prepareErr: errors.New("cannot reboot this machine"), code: http.StatusConflict},
		{given: "the master", when: "a node is restarted", then: "its cluster asks that node",
			path: "/api/nodes/opi5/power", body: `{"action":"reboot"}`, code: http.StatusAccepted, went: "opi5 reboot"},
		{given: "the master", when: "a node gets an unknown action", then: "400",
			path: "/api/nodes/opi5/power", body: `{"action":"suspend"}`, code: http.StatusBadRequest},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			ran := make(chan string, 1)
			pw := func(_ context.Context, action string) (func(), error) {
				if c.prepareErr != nil {
					return nil, c.prepareErr
				}
				return func() { ran <- action }, nil
			}
			fc := &fakeCluster{}
			srv := New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), nil, fstest.MapFS{"index.html": {Data: []byte("spa")}}, WithPower(pw), WithCluster(fc))
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, c.path, strings.NewReader(c.body))
			req.Header.Set("Content-Type", "application/json")
			srv.ServeHTTP(rec, req)
			if rec.Code != c.code || fc.went != c.went {
				t.Fatalf("code %d went %q body %s", rec.Code, fc.went, rec.Body)
			}
			got := ""
			select {
			case got = <-ran:
			case <-time.After(200 * time.Millisecond):
			}
			if got != c.ran {
				t.Fatalf("ran %q, want %q", got, c.ran)
			}
		})
	}
}
