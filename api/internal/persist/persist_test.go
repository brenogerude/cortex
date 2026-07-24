// internal/persist/persist_test.go
package persist

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type payload struct {
	V int `json:"v"`
}

func newStore(t *testing.T, retention time.Duration) *Store {
	t.Helper()
	s, err := New(t.TempDir(), retention)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAppendSampleRoundTrips(t *testing.T) {
	s := newStore(t, time.Hour)
	now := time.Date(2026, 7, 30, 12, 0, 0, 0, time.UTC)
	if err := s.AppendSample("telemetry", now, payload{V: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendSample("telemetry", now.Add(time.Second), payload{V: 2}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ReadSamples("telemetry")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	var p payload
	if err := json.Unmarshal(got[1].Data, &p); err != nil || p.V != 2 {
		t.Fatalf("second sample = %+v err=%v", p, err)
	}
}

func TestAppendSamplePrunesByRetention(t *testing.T) {
	s := newStore(t, time.Hour)
	base := time.Date(2026, 7, 30, 12, 0, 0, 0, time.UTC)
	// old sample, 2h before the newest; should be pruned when the newest lands.
	if err := s.AppendSample("drives", base.Add(-2*time.Hour), payload{V: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendSample("drives", base, payload{V: 2}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.ReadSamples("drives")
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1 (old pruned)", len(got))
	}
}

func TestAtomicWriteLeavesNoTempAndValidJSON(t *testing.T) {
	dir := t.TempDir()
	s, _ := New(dir, time.Hour)
	if err := s.AppendSample("telemetry", time.Now().UTC(), payload{V: 7}); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".tmp" {
			t.Fatalf("temp file left behind: %s", e.Name())
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "telemetry.json"))
	if err != nil {
		t.Fatal(err)
	}
	var arr []Sample
	if err := json.Unmarshal(raw, &arr); err != nil {
		t.Fatalf("target is not valid JSON array: %v", err)
	}
}

func TestWriteStateChangeLogGrowsOnlyOnChange(t *testing.T) {
	s := newStore(t, time.Hour)
	now := time.Date(2026, 7, 30, 12, 0, 0, 0, time.UTC)
	// same value twice -> log length 1
	if err := s.WriteState("scrub", now, payload{V: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteState("scrub", now.Add(time.Second), payload{V: 1}); err != nil {
		t.Fatal(err)
	}
	log1, _ := s.ReadSamples("scrub.log")
	if len(log1) != 1 {
		t.Fatalf("log len = %d, want 1 after unchanged write", len(log1))
	}
	// different value -> log length 2
	if err := s.WriteState("scrub", now.Add(2*time.Second), payload{V: 2}); err != nil {
		t.Fatal(err)
	}
	log2, _ := s.ReadSamples("scrub.log")
	if len(log2) != 2 {
		t.Fatalf("log len = %d, want 2 after changed write", len(log2))
	}
	latest, ok, _ := s.ReadState("scrub")
	if !ok {
		t.Fatal("latest missing")
	}
	var p payload
	_ = json.Unmarshal(latest.Data, &p)
	if p.V != 2 {
		t.Fatalf("latest V = %d, want 2", p.V)
	}
}

func TestWriteStateVersionsChangesOnly(t *testing.T) {
	s, err := New(t.TempDir(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var fired []string
	s.OnStateChange(func(d string) { fired = append(fired, d) })
	t0 := time.Date(2026, 11, 17, 18, 0, 0, 0, time.UTC)
	steps := []struct {
		at      time.Time
		value   string
		version int64
		changed string
		t       string
	}{
		{t0, "a", 1, "2026-11-17T18:00:00Z", "2026-11-17T18:00:00Z"},
		{t0.Add(time.Minute), "a", 1, "2026-11-17T18:00:00Z", "2026-11-17T18:01:00Z"},
		{t0.Add(2 * time.Minute), "b", 2, "2026-11-17T18:02:00Z", "2026-11-17T18:02:00Z"},
	}
	for i, st := range steps {
		if err := s.WriteState("cfg", st.at, st.value); err != nil {
			t.Fatal(err)
		}
		sm, _, _ := s.ReadState("cfg")
		if sm.Version != st.version || sm.Changed != st.changed || sm.T != st.t {
			t.Fatalf("step %d: %+v", i, sm)
		}
	}
	if v, at := s.Stamp("cfg"); v != 2 || at != "2026-11-17T18:02:00Z" {
		t.Fatalf("stamp = %d %s", v, at)
	}
	if len(fired) != 2 {
		t.Fatalf("change callbacks = %v", fired)
	}
	if v, at := s.Stamp("never"); v != 0 || at != "" {
		t.Fatalf("missing dataset stamp = %d %q", v, at)
	}
}

// TestStoreFilesArePrivate proves Cortex state is not world-readable: the
// storage dir is 0700 and its files 0600, including files and a dir an older
// build left 0644 / 0755, which New tightens on start.
func TestStoreFilesArePrivate(t *testing.T) {
	cases := []struct {
		given, when, then string
		setup             func(t *testing.T, dir string)
		write             func(s *Store) error
		wantFiles         []string
	}{
		{"a fresh storage dir", "a sample is appended", "dir 0700, file 0600",
			nil,
			func(s *Store) error { return s.AppendSample("telemetry", time.Now().UTC(), payload{V: 1}) },
			[]string{"telemetry.json"}},
		{"a fresh storage dir", "a state is written", "dir 0700, file 0600",
			nil,
			func(s *Store) error { _, err := s.writeState("pools", time.Now().UTC(), payload{V: 1}); return err },
			[]string{"pools.json"}},
		{"a dir and files an older build left 0755 / 0644", "the store opens", "both are tightened",
			func(t *testing.T, dir string) {
				if err := os.Chmod(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				for _, n := range []string{"drives.json", "specs.json"} {
					if err := os.WriteFile(filepath.Join(dir, n), []byte("[]"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
			},
			nil,
			[]string{"drives.json", "specs.json"}},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "data")
			if tc.setup != nil {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				tc.setup(t, dir)
			}
			s, err := New(dir, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			if tc.write != nil {
				if err := tc.write(s); err != nil {
					t.Fatal(err)
				}
			}
			if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
				t.Fatalf("dir mode = %v (%v), want 0700", fi, err)
			}
			for _, n := range tc.wantFiles {
				if fi, err := os.Stat(filepath.Join(dir, n)); err != nil || fi.Mode().Perm() != 0o600 {
					t.Fatalf("%s mode = %v (%v), want 0600", n, fi, err)
				}
			}
		})
	}
}
