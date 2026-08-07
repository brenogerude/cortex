// internal/httpapi/sse_test.go
package httpapi

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"cortex/api/internal/auth"
	"cortex/api/internal/persist"
	"cortex/api/internal/store"
	"cortex/api/internal/types"
)

func TestEventsPushesChangedDatasetFrame(t *testing.T) {
	st := store.New()
	am := auth.NewMemory(nil, auth.WithSkipAuth(true)) // skipAuth: no session needed in the test
	ps, err := persist.New(t.TempDir(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	eng := New(st, am, ps, fstest.MapFS{})

	srv := httptest.NewServer(eng)
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	// Fire a distinguishable change AFTER the on-connect burst.
	go func() {
		time.Sleep(100 * time.Millisecond)
		st.SetCard(types.CardScrub, types.CardSlot{LastErr: "CHANGED-MARKER"})
	}()

	got := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(resp.Body)
		var event, id string
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "id: "):
				id = strings.TrimPrefix(line, "id: ")
			case strings.HasPrefix(line, "data: "):
				// Only the post-connect change carries the marker.
				if event == string(types.CardScrub) && id != "" && strings.Contains(line, "CHANGED-MARKER") {
					close(got)
					return
				}
			}
		}
	}()
	select {
	case <-got:
	case <-time.After(3 * time.Second):
		t.Fatal("no scrub card frame carrying the post-connect change (event+id+marker)")
	}
}
