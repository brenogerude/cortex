package backup

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A state file written before versions existed (the one a running backup
// reattaches from) still loads, and each save writes the next version.
func TestStateFileCarriesAVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backups.json")
	legacy := `{"jobs":[{"id":"j1","name":"Documents"}],"runs":[{"id":"r1","jobId":"j1","state":"failed"}]}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	saves := 0
	at := time.Date(2026, 11, 17, 18, 0, 0, 0, time.UTC)
	s := New(Deps{StateFile: path, Now: func() time.Time { return at }, OnSave: func() { saves++ }})
	if s.Stamp().Version != 0 || len(s.st.Jobs) != 1 || len(s.st.Runs) != 1 {
		t.Fatalf("legacy load: stamp=%+v st=%+v", s.Stamp(), s.st)
	}
	if _, err := s.ClearHistory(context.Background()); err != nil {
		t.Fatal(err)
	}
	var onDisk struct {
		Version      int64             `json:"version"`
		LastModified string            `json:"lastModified"`
		Jobs         []json.RawMessage `json:"jobs"`
	}
	b, _ := os.ReadFile(path)
	if err := json.Unmarshal(b, &onDisk); err != nil {
		t.Fatal(err)
	}
	if onDisk.Version != 1 || onDisk.LastModified != "2026-11-17T18:00:00Z" || len(onDisk.Jobs) != 1 || saves != 1 {
		t.Fatalf("on disk %+v, saves %d", onDisk, saves)
	}
	if got := s.Stamp(); got.Version != 1 {
		t.Fatalf("stamp after save = %+v", got)
	}
}
