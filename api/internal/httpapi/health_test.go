package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"cortex/api/internal/auth"
	"cortex/api/internal/health"
	"cortex/api/internal/persist"
	"cortex/api/internal/procs"
	"cortex/api/internal/store"
	"cortex/api/internal/types"
)

type fakeKiller struct {
	err error
	got types.KillSignal
}

func (f *fakeKiller) Kill(pid int, sig types.KillSignal) (types.KillResult, error) {
	f.got = sig
	if f.err != nil {
		return types.KillResult{}, f.err
	}
	return types.KillResult{Pid: pid, Name: "sleep", Signal: sig}, nil
}

func newHealthServer(t *testing.T, k ProcessService) (*httptest.Server, *store.Store) {
	t.Helper()
	st := store.New()
	ps, err := persist.New(t.TempDir(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	eng := New(st, auth.NewMemory(nil, auth.WithSkipAuth(true)), ps, fstest.MapFS{}, WithHealth(health.NewSettings(ps), k))
	srv := httptest.NewServer(eng)
	t.Cleanup(srv.Close)
	return srv, st
}

// readFrames decodes "health" events from an SSE body onto a channel.
func readFrames(body *bufio.Scanner, out chan<- types.HealthFrame) {
	event := ""
	for body.Scan() {
		line := body.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: ") && event == "health":
			var f types.HealthFrame
			if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &f) == nil {
				out <- f
			}
		}
	}
	close(out)
}

func next(t *testing.T, ch <-chan types.HealthFrame) types.HealthFrame {
	t.Helper()
	select {
	case f, ok := <-ch:
		if !ok {
			t.Fatal("stream closed")
		}
		return f
	case <-time.After(2 * time.Second):
		t.Fatal("no frame within 2s")
	}
	return types.HealthFrame{}
}

func TestHealthStreamFramesAndDisconnect(t *testing.T) {
	srv, st := newHealthServer(t, nil)
	gib := int64(1 << 30)
	st.SetProcesses([]types.ProcInfo{{Pid: 1, Name: "systemd"}, {Pid: 42, Name: "smbd"}})
	st.SetTelemetry(types.ResourceSnapshot{Cpu: types.CpuInfo{OverallPct: 20}, Mem: types.MemBreakdown{UsedBytes: gib, TotalBytes: 8 * gib}})

	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/health/stream", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content-type %q", ct)
	}
	frames := make(chan types.HealthFrame, 8)
	go readFrames(bufio.NewScanner(resp.Body), frames)

	first := next(t, frames)
	if first.CpuPct != 20 || first.Status != types.StatusHealthy || len(first.Processes) != 2 || first.Thresholds != health.Defaults {
		t.Fatalf("GIVEN a warm store: WHEN connected -> THEN an immediate frame; got %+v", first)
	}

	st.SetTelemetry(types.ResourceSnapshot{Cpu: types.CpuInfo{OverallPct: 80}, Mem: types.MemBreakdown{UsedBytes: gib, TotalBytes: 8 * gib}})
	second := next(t, frames)
	if second.CpuPct != 80 || second.CpuStatus != types.StatusWarning || second.Status != types.StatusWarning {
		t.Fatalf("GIVEN a new sample: WHEN published -> THEN a judged frame; got %+v", second)
	}

	if st.Subscribers() != 1 {
		t.Fatalf("subscribers %d, want 1 while connected", st.Subscribers())
	}
	cancel()
	deadline := time.Now().Add(2 * time.Second)
	for st.Subscribers() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("GIVEN a closed client: WHEN it disconnects -> THEN the subscription is dropped; still %d", st.Subscribers())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestHealthThresholdsAPI(t *testing.T) {
	cases := []struct {
		given, body string
		wantCode    int
		wantWarn    int // checked on a saved body only
	}{
		{"valid thresholds", `{"cpu":{"warnPct":60,"critPct":90},"mem":{"warnPct":70,"critPct":95}}`, 200, 60},
		{"warning not below critical", `{"cpu":{"warnPct":90,"critPct":90},"mem":{"warnPct":70,"critPct":95}}`, 400, 0},
		{"a malformed body", `{"cpu":`, 400, 0},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN PUT -> THEN saved or refused", func(t *testing.T) {
			srv, _ := newHealthServer(t, nil)
			req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/health/thresholds", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.wantCode {
				t.Fatalf("status %d, want %d", resp.StatusCode, tc.wantCode)
			}
			if tc.wantCode != http.StatusOK {
				return
			}
			var th types.HealthThresholds
			_ = json.NewDecoder(resp.Body).Decode(&th)
			if th.Cpu.WarnPct != tc.wantWarn {
				t.Fatalf("cpu warn %d, want %d", th.Cpu.WarnPct, tc.wantWarn)
			}
		})
	}
}

func TestKillAPI(t *testing.T) {
	cases := []struct {
		given, path, body string
		err               error
		wantCode          int
	}{
		{"a killable process", "/api/processes/4242/kill", `{"signal":"TERM"}`, nil, 200},
		{"a protected process", "/api/processes/1/kill", `{"signal":"KILL"}`, procs.ErrProtected, 403},
		{"a missing process", "/api/processes/99999/kill", `{"signal":"TERM"}`, procs.ErrNotFound, 404},
		{"a bad signal", "/api/processes/4242/kill", `{"signal":"HUP"}`, procs.ErrInvalid, 400},
		{"a non-numeric pid", "/api/processes/abc/kill", `{"signal":"TERM"}`, nil, 400},
		{"a failing signal", "/api/processes/4242/kill", `{"signal":"TERM"}`, errors.New("EPERM"), 500},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN killed -> THEN mapped status", func(t *testing.T) {
			srv, _ := newHealthServer(t, &fakeKiller{err: tc.err})
			resp, err := http.Post(srv.URL+tc.path, "application/json", strings.NewReader(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != tc.wantCode {
				t.Fatalf("status %d, want %d", resp.StatusCode, tc.wantCode)
			}
		})
	}
}

func TestKillRouteAbsentWithoutService(t *testing.T) {
	srv, _ := newHealthServer(t, nil)
	resp, err := http.Post(srv.URL+"/api/processes/4242/kill", "application/json", strings.NewReader(`{"signal":"TERM"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GIVEN no process service: WHEN killed -> THEN 404; got %d", resp.StatusCode)
	}
}
