package modules

import (
	"encoding/json"
	"testing"
	"time"
)

func TestRegistrySumsVersionsAndKeepsTheLatestChange(t *testing.T) {
	r := New()
	r.Add(Storage, "disk-registry", func() Stamp { return Stamp{Version: 3, LastModified: "2026-11-17T10:00:00Z"} })
	r.Add(Storage, "scrub-schedules", func() Stamp { return Stamp{Version: 2, LastModified: "2026-11-17T12:00:00Z"} })
	r.Add(Backups, "backups", func() Stamp { return Stamp{} })

	got := r.List()
	if len(got.Modules) != 2 || got.Modules[0].Name != Backups || got.Modules[1].Name != Storage {
		t.Fatalf("modules = %+v", got.Modules)
	}
	st := got.Modules[1]
	if st.Version != 5 || st.LastModified != "2026-11-17T12:00:00Z" || len(st.Datasets) != 2 {
		t.Fatalf("storage = %+v", st)
	}
	if b := got.Modules[0]; b.Version != 0 || b.LastModified != "" {
		t.Fatalf("an unstamped module = %+v", b)
	}
	if _, ok := r.Get("nope"); ok {
		t.Fatal("unknown module found")
	}
}

func TestStampBumpsAndReadsLegacyFiles(t *testing.T) {
	var s Stamp
	if err := json.Unmarshal([]byte(`{"jobs":[]}`), &s); err != nil || s.Version != 0 {
		t.Fatalf("legacy file: %+v %v", s, err)
	}
	s.Bump(time.Date(2026, 11, 17, 18, 0, 0, 0, time.UTC))
	s.Bump(time.Date(2026, 11, 17, 18, 5, 0, 0, time.UTC))
	if s.Version != 2 || s.LastModified != "2026-11-17T18:05:00Z" {
		t.Fatalf("stamp = %+v", s)
	}
}
