// internal/storage/storage.go - the Storage page's write paths that are not
// pool lifecycle: scrub actions and schedules, mount/unmount of standalone
// filesystems under /mnt/, and snapshot policies. Every command runs
// through Deps.Run (sudo -n) and is logged; one storage action runs at a time.
package storage

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/persist"
	"cortex/api/internal/types"
	"cortex/api/lib/btrfs"
	"cortex/api/lib/lsblk"
)

var (
	ErrInvalid  = errors.New("invalid request")
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
)

// Deps is everything the service touches on the host.
type Deps struct {
	Pools       func(ctx context.Context) ([]types.Filesystem, error)
	Scrub       func(ctx context.Context, mount string) (btrfs.Scrub, error)
	Probe       func(ctx context.Context, names ...string) ([]lsblk.Node, error) // no names = every disk
	Run         func(ctx context.Context, argv []string) (string, error)
	AddFstab    func(uuid, mount, fstype string) error
	RemoveFstab func(mount string) error
	FstabSource func(mount string) string
	// PoolUnmount unmounts a btrfs pool through the pool manager (typed
	// confirmation, balance check).
	PoolUnmount func(ctx context.Context, uuid, confirm string) error
	Refresh     func() // republish the storage cards after a change
	Now         func() time.Time
	// IsSubvolume, ListDir and Kind read the pool's folders for snapshot
	// policies; nil means the real filesystem.
	IsSubvolume func(path string) (bool, error)
	ListDir     func(path string) ([]string, error) // folder names in path
	Kind        func(path string) string            // "dir", "other", "" when absent (no symlink follow)
}

// Service implements the storage actions. Schedules persist in ps.
type Service struct {
	d  Deps
	ps *persist.Store
	mu sync.Mutex // one storage action at a time

	schedMu sync.Mutex
	sched   map[string]types.ScrubSchedule // mount -> schedule

	snapMu   sync.Mutex
	policies map[string]types.SnapshotPolicy // id -> policy
}

const scheduleDataset = "scrub-schedules"

func New(d Deps, ps *persist.Store) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.IsSubvolume == nil {
		d.IsSubvolume = btrfs.IsSubvolume
	}
	if d.ListDir == nil {
		d.ListDir = listDirs
	}
	if d.Kind == nil {
		d.Kind = pathKind
	}
	s := &Service{d: d, ps: ps, sched: map[string]types.ScrubSchedule{}, policies: map[string]types.SnapshotPolicy{}}
	if ps != nil {
		var savedPolicies struct {
			Policies []types.SnapshotPolicy `json:"policies"`
		}
		if sm, ok, err := ps.ReadState(policyDataset); err == nil && ok {
			if jsonUnmarshal(sm.Data, &savedPolicies) == nil {
				for _, p := range savedPolicies.Policies {
					s.policies[p.ID] = stored(p)
				}
			}
		}
		var saved struct {
			Schedules []types.ScrubSchedule `json:"schedules"`
		}
		if sm, ok, err := ps.ReadState(scheduleDataset); err == nil && ok {
			if jsonUnmarshal(sm.Data, &saved) == nil {
				for _, sc := range saved.Schedules {
					s.sched[sc.Mount] = sc
				}
			}
		}
	}
	return s
}

// runTimeout bounds one action. Package var so tests can shorten it.
var runTimeout = 10 * time.Minute

// run executes argv steps in order under the service lock, stopping at the
// first failure. Every step and its output is logged. The steps are detached
// from the caller's cancellation so a disconnecting browser never leaves a
// mount half-done.
func (s *Service) run(ctx context.Context, what string, argvs ...[]string) (types.StorageResult, error) {
	res := types.StorageResult{Steps: []types.PoolStep{}}
	if !s.mu.TryLock() {
		return res, fmt.Errorf("%w: another storage action is running", ErrConflict)
	}
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), runTimeout)
	defer cancel()
	defer func() {
		if s.d.Refresh != nil {
			s.d.Refresh()
		}
	}()
	for i, argv := range argvs {
		st := types.PoolStep{Argv: argv}
		out, err := s.d.Run(ctx, argv)
		st.Output = out
		log.Printf("storage: %s: step %d %q -> err=%v out=%q", what, i+1, strings.Join(argv, " "), err, out)
		if err != nil {
			st.Error = err.Error()
			res.Steps = append(res.Steps, st)
			res.Error = fmt.Sprintf("%s failed: %s", argv[0], firstLine(out, err))
			return res, nil
		}
		st.Done = true
		res.Steps = append(res.Steps, st)
	}
	return res, nil
}

func firstLine(out string, err error) string {
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return err.Error()
}

// mountedPool finds the mounted pool at a mount path.
func (s *Service) mountedPool(ctx context.Context, mount string) (types.Filesystem, bool, error) {
	pools, err := s.d.Pools(ctx)
	if err != nil {
		return types.Filesystem{}, false, err
	}
	for _, fs := range pools {
		if fs.Mount != "" && fs.Mount == mount {
			return fs, true, nil
		}
	}
	return types.Filesystem{}, false, nil
}

// poolName mirrors pools.Name without importing it: label, else UUID prefix.
func poolName(fs types.Filesystem) string {
	if fs.Label != "" {
		return fs.Label
	}
	if len(fs.UUID) >= 8 {
		return fs.UUID[:8]
	}
	return fs.UUID
}

func listDirs(path string) ([]string, error) {
	ents, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

func pathKind(path string) string {
	fi, err := os.Lstat(path)
	switch {
	case err != nil:
		return ""
	case fi.IsDir():
		return "dir"
	}
	return "other"
}
