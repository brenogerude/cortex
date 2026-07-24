// internal/persist/persist.go
// File-backed write-through storage. Stdlib only.
// Time-series datasets are JSON arrays of samples pruned to a retention window;
// state datasets keep a latest value plus a change-log. SQLite is a later swap,
// contained to this package.
package persist

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Sample is one timestamped value. Data is kept raw so this package never needs
// to know a dataset's concrete type.
type Sample struct {
	T    string          `json:"t"`
	Data json.RawMessage `json:"data"`
	// Version counts the changes of a state dataset and Changed is when the
	// last one happened (T is the last write, changed or not). Both are empty
	// on files written before versions existed and on time-series samples.
	Version int64  `json:"version,omitempty"`
	Changed string `json:"changed,omitempty"`
}

// Store owns one storage directory. All writes are atomic (temp + rename) and
// serialized per Store by mu so concurrent workers never interleave a file.
type Store struct {
	dir       string
	retention time.Duration
	mu        sync.Mutex
	onState   func(dataset string)
}

// OnStateChange registers a callback run after a state dataset changes (its
// version grew). It runs without the store's lock held.
func (s *Store) OnStateChange(f func(dataset string)) {
	s.mu.Lock()
	s.onState = f
	s.mu.Unlock()
}

// New opens dir as a Store. Cortex state is private to the user Cortex runs
// as: the directory is made 0700 and every regular file directly in it 0600,
// tightening files an older build wrote 0644. Ownership is left alone.
func New(dir string, retention time.Duration) (*Store, error) {
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, dirMode); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Type().IsRegular() {
			if err := os.Chmod(filepath.Join(dir, e.Name()), fileMode); err != nil {
				return nil, err
			}
		}
	}
	return &Store{dir: dir, retention: retention}, nil
}

const (
	dirMode  os.FileMode = 0o700
	fileMode os.FileMode = 0o600
)

func (s *Store) path(dataset string) string { return filepath.Join(s.dir, dataset+".json") }

// Exists reports whether a dataset's latest/array file is present.
func (s *Store) Exists(dataset string) bool {
	_, err := os.Stat(s.path(dataset))
	return err == nil
}

// AppendSample appends {t,data} to the dataset array and prunes entries older
// than t-retention.
func (s *Store) AppendSample(dataset string, t time.Time, data any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	arr, err := s.readSamplesLocked(dataset)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	arr = append(arr, Sample{T: t.UTC().Format(time.RFC3339), Data: raw})
	arr = prune(arr, t.Add(-s.retention))
	return s.writeLocked(dataset, arr)
}

// ReadSamples returns the dataset array, or an empty slice if the file is absent.
func (s *Store) ReadSamples(dataset string) ([]Sample, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readSamplesLocked(dataset)
}

// WriteState writes the latest value and appends to <dataset>.log.json only when
// the value differs from the current latest; a change bumps the version.
func (s *Store) WriteState(dataset string, t time.Time, data any) error {
	changed, err := s.writeState(dataset, t, data)
	if changed && err == nil {
		s.mu.Lock()
		f := s.onState
		s.mu.Unlock()
		if f != nil {
			f(dataset)
		}
	}
	return err
}

func (s *Store) writeState(dataset string, t time.Time, data any) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := json.Marshal(data)
	if err != nil {
		return false, err
	}
	prev, ok, err := s.readStateLocked(dataset)
	if err != nil {
		return false, err
	}
	changed := !ok || !bytes.Equal(prev.Data, raw)
	ts := t.UTC().Format(time.RFC3339)
	sample := Sample{T: ts, Data: raw, Version: prev.Version, Changed: prev.Changed}
	if changed {
		sample.Version++
		sample.Changed = ts
	}
	if err := s.writeLocked(dataset, sample); err != nil {
		return false, err
	}
	if !changed {
		return false, nil
	}
	log, err := s.readSamplesLocked(dataset + ".log")
	if err != nil {
		return true, err
	}
	log = append(log, sample)
	log = prune(log, t.Add(-s.retention))
	return true, s.writeLocked(dataset+".log", log)
}

// Restore writes a state dataset restored from a copy at version over: the
// new version is above both the current one and over, so whoever compares
// versions reads the restore as the newest state.
func (s *Store) Restore(dataset string, t time.Time, data any, over int64) error {
	s.mu.Lock()
	prev, ok, err := s.readStateLocked(dataset)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	raw, err := json.Marshal(data)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	v := over
	if ok && prev.Version > v {
		v = prev.Version
	}
	ts := t.UTC().Format(time.RFC3339)
	sample := Sample{T: ts, Data: raw, Version: v + 1, Changed: ts}
	err = s.writeLocked(dataset, sample)
	f := s.onState
	s.mu.Unlock()
	if err == nil && f != nil {
		f(dataset)
	}
	return err
}

// Stamp reports a state dataset's version and last change time ("" when the
// dataset was never written).
func (s *Store) Stamp(dataset string) (version int64, lastModified string) {
	sm, ok, err := s.ReadState(dataset)
	if err != nil || !ok {
		return 0, ""
	}
	return sm.Version, sm.Changed
}

// ReadState returns the latest value for a state dataset.
func (s *Store) ReadState(dataset string) (Sample, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readStateLocked(dataset)
}

func (s *Store) readSamplesLocked(dataset string) ([]Sample, error) {
	raw, err := os.ReadFile(s.path(dataset))
	if err != nil {
		if os.IsNotExist(err) {
			return []Sample{}, nil
		}
		return nil, err
	}
	var arr []Sample
	if err := json.Unmarshal(raw, &arr); err != nil {
		return nil, err
	}
	return arr, nil
}

func (s *Store) readStateLocked(dataset string) (Sample, bool, error) {
	raw, err := os.ReadFile(s.path(dataset))
	if err != nil {
		if os.IsNotExist(err) {
			return Sample{}, false, nil
		}
		return Sample{}, false, err
	}
	var sm Sample
	if err := json.Unmarshal(raw, &sm); err != nil {
		return Sample{}, false, err
	}
	return sm, true, nil
}

// writeLocked marshals v and swaps it into place atomically (temp + rename).
func (s *Store) writeLocked(dataset string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	final := s.path(dataset)
	tmp := final + ".tmp"
	if err := os.WriteFile(tmp, raw, fileMode); err != nil {
		return err
	}
	return os.Rename(tmp, final)
}

// prune drops samples whose timestamp is before cutoff. A sample with an
// unparseable timestamp is kept (fail open, never silently discard data).
func prune(arr []Sample, cutoff time.Time) []Sample {
	out := arr[:0]
	for _, sm := range arr {
		ts, err := time.Parse(time.RFC3339, sm.T)
		if err != nil || !ts.Before(cutoff) {
			out = append(out, sm)
		}
	}
	return out
}
