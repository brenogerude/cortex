// internal/containers/files.go - what this module keeps on disk: its
// settings and the audit log, both 0600. The log says what was done, to what
// and from where, never a value.
package containers

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"cortex/api/internal/types"
)

type settings struct {
	// Protected is what the user said, by container name; the others follow
	// the default (vital).
	Protected map[string]bool `json:"protected"`
}

const (
	settingsFile = "settings.json"
	auditFile    = "audit.log"
	// auditMax is the size at which the log is set aside (one older file is
	// kept).
	auditMax = 1 << 20
	// auditShown is how many entries a sheet shows.
	auditShown = 20
)

func (s *Service) settings() settings {
	s.files.Lock()
	defer s.files.Unlock()
	return s.readSettings()
}

func (s *Service) readSettings() settings {
	v := settings{Protected: map[string]bool{}}
	b, err := os.ReadFile(filepath.Join(s.d.Dir, settingsFile))
	if err == nil {
		err = json.Unmarshal(b, &v)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("containers: %s: %v", settingsFile, err)
	}
	if v.Protected == nil {
		v.Protected = map[string]bool{}
	}
	return v
}

func (s *Service) changeSettings(f func(*settings)) error {
	s.files.Lock()
	defer s.files.Unlock()
	v := s.readSettings()
	f(&v)
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(s.d.Dir, settingsFile), b)
}

// writeFile replaces path at once, readable by Cortex only.
func writeFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// note adds an entry to the audit log.
func (s *Service) note(action, name, stack, from string, failed error) {
	e := types.ContainerEvent{At: time.Now().UTC().Format(time.RFC3339), Action: action, Name: name, Stack: stack, From: from}
	if failed != nil {
		e.Error = failed.Error()
	}
	s.files.Lock()
	defer s.files.Unlock()
	if err := appendEvent(filepath.Join(s.d.Dir, auditFile), e); err != nil {
		log.Printf("containers: audit: %v (%s %s%s from %s)", err, action, stack, name, from)
	}
}

func appendEvent(path string, e types.ContainerEvent) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if st, err := os.Stat(path); err == nil && st.Size() > auditMax {
		if err := os.Rename(path, path+".1"); err != nil {
			return err
		}
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	return errors.Join(err, f.Close())
}

// Activity is what was done to a container, or to a stack and what is in it,
// newest first. Give one of the two.
func (s *Service) Activity(name, stack string) types.ContainerActivity {
	s.files.Lock()
	defer s.files.Unlock()
	out := types.ContainerActivity{Events: []types.ContainerEvent{}}
	path := filepath.Join(s.d.Dir, auditFile)
	for _, p := range []string{path + ".1", path} {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		for sc := bufio.NewScanner(bytes.NewReader(b)); sc.Scan(); {
			var e types.ContainerEvent
			if json.Unmarshal(sc.Bytes(), &e) == nil && (name != "" && e.Name == name || stack != "" && e.Stack == stack) {
				out.Events = append(out.Events, e)
			}
		}
	}
	slices.Reverse(out.Events)
	out.Events = out.Events[:min(len(out.Events), auditShown)]
	return out
}
