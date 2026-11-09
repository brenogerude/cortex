package gateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A config file written before versions existed loads as version 0, and every
// save writes the next version next to the config.
func TestStateFileCarriesAVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway.json")
	if err := os.WriteFile(path, []byte(`{"noAutoHeal":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	saves := 0
	at := time.Date(2026, 11, 17, 18, 0, 0, 0, time.UTC)
	s := New(Deps{StateFile: path, Now: func() time.Time { return at }, OnSave: func() { saves++ }})
	if !s.cfg.NoAutoHeal || s.Stamp().Version != 0 {
		t.Fatalf("legacy load: cfg=%+v stamp=%+v", s.cfg, s.Stamp())
	}
	for i := 0; i < 2; i++ {
		if err := s.save(); err != nil {
			t.Fatal(err)
		}
	}
	var onDisk struct {
		Version      int64  `json:"version"`
		LastModified string `json:"lastModified"`
		NoAutoHeal   bool   `json:"noAutoHeal"`
	}
	b, _ := os.ReadFile(path)
	if err := json.Unmarshal(b, &onDisk); err != nil {
		t.Fatal(err)
	}
	if onDisk.Version != 2 || onDisk.LastModified != "2026-11-17T18:00:00Z" || !onDisk.NoAutoHeal || saves != 2 {
		t.Fatalf("on disk %+v, saves %d", onDisk, saves)
	}
	if again := New(Deps{StateFile: path}); again.Stamp().Version != 2 || !again.cfg.NoAutoHeal {
		t.Fatalf("reload: %+v %+v", again.Stamp(), again.cfg)
	}
}
