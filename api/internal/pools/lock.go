// internal/pools/lock.go - the mount point lock. While a pool is missing (it
// missed its boot mount, or it was unmounted), its mount point is a plain
// folder on the system disk and apps write into it: Docker even creates the
// folders it binds. Locking the empty folder (chattr +i) makes every such
// write fail instead; mounting over a locked folder still works.
//
// The lock is a saved per-pool setting. Mount applies it to the emptied
// mount point; turning it on or off acts on the folder at once. For a mounted
// pool the folder is hidden under the pool, so it is reached through a
// private bind mount of the filesystem that holds it.
package pools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"cortex/api/internal/types"
)

// lockBindDir is where the filesystem holding a mounted pool's mount point is
// bind-mounted for a moment, to reach the folder under the pool.
const lockBindDir = "/run/cortex/mount-lock"

// Locks lists the pools whose mount point lock is on, by UUID.
func (s *Service) Locks() (map[string]bool, error) {
	s.lockMu.Lock()
	defer s.lockMu.Unlock()
	return s.loadLocks()
}

func (s *Service) loadLocks() (map[string]bool, error) {
	out := map[string]bool{}
	if s.d.LockFile == "" {
		return out, nil
	}
	b, err := os.ReadFile(s.d.LockFile)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return map[string]bool{}, fmt.Errorf("read %s: %w", s.d.LockFile, err)
	}
	return out, nil
}

func (s *Service) saveLock(uuid string, on bool) error {
	s.lockMu.Lock()
	defer s.lockMu.Unlock()
	if s.d.LockFile == "" {
		return errors.New("no lock file configured")
	}
	m, err := s.loadLocks()
	if err != nil {
		return err
	}
	if on {
		m[uuid] = true
	} else {
		delete(m, uuid)
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	tmp := s.d.LockFile + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.d.LockFile)
}

func (s *Service) locked(uuid string) bool {
	m, err := s.Locks()
	return err == nil && m[uuid]
}

// SetLock turns a pool's mount point lock on or off and applies it to the
// folder now. Turning it on refuses while files sit in the folder: they would
// stay there, unseen, using the system disk.
// The result is a named return: the deferred close of the private view
// appends its steps after the body returns.
func (s *Service) SetLock(ctx context.Context, uuid string, on bool) (res types.PoolResult, err error) {
	res = types.PoolResult{Steps: []types.PoolStep{}, Warnings: []string{}}
	fs, err := s.pool(ctx, uuid)
	if err != nil {
		return res, err
	}
	res.Confirm = Name(fs)
	mp := fs.Mount
	if mp == "" && s.d.Fstab != nil {
		mp = s.d.Fstab(uuid)
	}
	switch {
	case mp == "":
		return res, fmt.Errorf("%w: %s is not mounted and has no /etc/fstab line: no mount point to lock", ErrInvalid, Name(fs))
	case mp == "/":
		return res, fmt.Errorf("%w: refusing to lock the system root", ErrInvalid)
	}
	flag := "-i"
	if on {
		flag = "+i"
	}
	if !s.mu.TryLock() {
		return res, fmt.Errorf("%w: another pool operation is running", ErrConflict)
	}
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), runTimeout)
	defer cancel()
	step := func(note string, argv ...string) error {
		st := types.PoolStep{Argv: argv, Note: note}
		out, err := s.d.Run(ctx, argv)
		st.Output = out
		if err != nil {
			st.Error = err.Error()
			res.Error = fmt.Sprintf("step %d failed: %v", len(res.Steps)+1, err)
		} else {
			st.Done = true
		}
		res.Steps = append(res.Steps, st)
		return err
	}
	// folder is the mount point as the lock sees it: the path itself while
	// the pool is unmounted, else its twin under the bind mount.
	folder := mp
	if fs.Mount != "" {
		parent, err := s.d.Run(ctx, []string{"findmnt", "-n", "-o", "TARGET", "--target", filepath.Dir(mp)})
		if err != nil {
			return res, fmt.Errorf("find the filesystem holding %s: %s", mp, strings.TrimSpace(parent))
		}
		parent = strings.TrimSpace(parent)
		rel, err := filepath.Rel(parent, mp)
		if err != nil || strings.HasPrefix(rel, "..") {
			return res, fmt.Errorf("%s is not under %s", mp, parent)
		}
		bind := filepath.Join(lockBindDir, uuid)
		if step("make a private view folder", "mkdir", "-p", bind) != nil {
			return res, nil
		}
		if step("show the filesystem holding "+mp+" without the pool on top", "mount", "--bind", parent, bind) != nil {
			return res, nil
		}
		defer func() {
			_ = step("close the private view", "umount", bind)
			_ = step("remove the view folder", "rmdir", bind)
		}()
		folder = filepath.Join(bind, rel)
	}
	if on {
		files, dirs, err := s.strays(ctx, folder)
		if err != nil {
			return res, err
		}
		if len(files) > 0 {
			where := "in " + mp
			if fs.Mount != "" {
				where = "under the mounted pool at " + mp + " (hidden, on the system disk)"
			}
			res.Error = fmt.Sprintf("%d file(s) sit %s, first %s; move them before locking", len(files), where, strings.TrimPrefix(files[0], folder))
			return res, nil
		}
		if dirs > 0 && step(fmt.Sprintf("remove the %d empty folder(s) in the mount point", dirs),
			"find", folder, "-mindepth", "1", "-depth", "-type", "d", "-empty", "-delete") != nil {
			return res, nil
		}
	}
	if step(map[bool]string{true: "lock", false: "unlock"}[on]+" the mount point folder "+mp, "chattr", flag, folder) != nil {
		return res, nil
	}
	if err := s.saveLock(uuid, on); err != nil {
		res.Error = "the folder was changed, but the setting could not be saved: " + err.Error()
	}
	if s.d.Refresh != nil {
		s.d.Refresh()
	}
	return res, nil
}
