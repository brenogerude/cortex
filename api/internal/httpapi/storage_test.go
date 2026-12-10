package httpapi

import (
	"context"
	"strings"
	"testing"

	"cortex/api/internal/auth"
	"cortex/api/internal/storage"
	"cortex/api/internal/store"
	"cortex/api/internal/types"
)

type fakeStorage struct {
	err error
	res types.StorageResult
}

func (f fakeStorage) ScrubAction(context.Context, types.ScrubActionRequest) (types.StorageResult, error) {
	return f.res, f.err
}
func (f fakeStorage) Schedules(context.Context) (types.ScrubSchedules, error) {
	return types.ScrubSchedules{Schedules: []types.ScrubSchedule{}}, f.err
}
func (f fakeStorage) SetSchedule(context.Context, types.ScrubSchedule) (types.ScrubSchedules, error) {
	return types.ScrubSchedules{Schedules: []types.ScrubSchedule{}}, f.err
}
func (f fakeStorage) Candidates(context.Context) (types.MountCandidates, error) {
	return types.MountCandidates{Candidates: []types.MountCandidate{}}, f.err
}
func (f fakeStorage) Mount(context.Context, types.MountRequest) (types.StorageResult, error) {
	return f.res, f.err
}
func (f fakeStorage) Unmount(context.Context, types.UnmountRequest) (types.StorageResult, error) {
	return f.res, f.err
}
func (f fakeStorage) Remount(context.Context, string) (types.StorageResult, error) {
	return f.res, f.err
}
func (f fakeStorage) Remove(context.Context, string) (types.StorageResult, error) {
	return f.res, f.err
}
func (f fakeStorage) SnapshotPolicies(context.Context) (types.SnapshotPolicies, error) {
	return types.SnapshotPolicies{Policies: []types.SnapshotPolicy{}, Roots: []types.SnapshotRoot{}}, f.err
}
func (f fakeStorage) SavePolicy(context.Context, types.SnapshotPolicy) (types.SnapshotPolicies, error) {
	return types.SnapshotPolicies{Policies: []types.SnapshotPolicy{}, Roots: []types.SnapshotRoot{}}, f.err
}
func (f fakeStorage) DeletePolicy(context.Context, string, bool) (types.StorageResult, error) {
	return f.res, f.err
}
func (f fakeStorage) RunPolicy(context.Context, string) (types.StorageResult, error) {
	return f.res, f.err
}
func (f fakeStorage) PathInfo(context.Context, string) (types.SnapshotPathInfo, error) {
	return types.SnapshotPathInfo{}, f.err
}
func (f fakeStorage) Leftovers(context.Context, string) (types.Leftovers, error) {
	return types.Leftovers{Leftovers: []types.Leftover{}}, f.err
}
func (f fakeStorage) CompareLeftover(context.Context, string) (types.LeftoverCompare, error) {
	return types.LeftoverCompare{}, f.err
}
func (f fakeStorage) RemoveLeftover(context.Context, types.LeftoverRemoveRequest) (types.StorageResult, error) {
	return f.res, f.err
}
func (f fakeStorage) BrowseSnapshot(context.Context, string, string) (types.SnapshotBrowse, error) {
	return types.SnapshotBrowse{Entries: []types.SnapshotEntry{}}, f.err
}
func (f fakeStorage) OpenDownload(context.Context, string, string) (*storage.SnapshotDownload, error) {
	if f.err == nil {
		return nil, storage.ErrNotFound
	}
	return nil, f.err
}
func (f fakeStorage) RestoreSnapshot(context.Context, types.SnapshotRestoreRequest) (types.StorageResult, error) {
	return f.res, f.err
}
func (f fakeStorage) ConvertToSubvolume(context.Context, string) (types.StorageResult, error) {
	return f.res, f.err
}
func TestStorageRoutes(t *testing.T) {
	cases := []struct {
		name, method, path string
		f                  fakeStorage
		body               any
		want               int
	}{
		{"schedules", "GET", "/api/scrub/schedules", fakeStorage{}, nil, 200},
		{"bad schedule", "PUT", "/api/scrub/schedules", fakeStorage{err: storage.ErrInvalid}, map[string]any{"mount": "/mnt/x"}, 400},
		{"scrub busy", "POST", "/api/scrub", fakeStorage{err: storage.ErrConflict}, map[string]any{"mount": "/mnt/x", "action": "start"}, 409},
		{"mount pool member refused", "POST", "/api/mounts/mount", fakeStorage{err: storage.ErrInvalid}, map[string]any{"name": "x", "device": "/dev/sdc"}, 400},
		{"unmount busy step", "POST", "/api/mounts/unmount", fakeStorage{res: types.StorageResult{Error: "umount failed"}}, map[string]any{"path": "/mnt/x"}, 500},
		{"remount ok", "POST", "/api/mounts/remount", fakeStorage{}, map[string]any{"path": "/mnt/x"}, 200},
		{"internal error hidden", "POST", "/api/mounts/remove", fakeStorage{err: errFake("boom /dev/sda")}, map[string]any{"path": "/mnt/x"}, 500},
		{"snapshot policies", "GET", "/api/snapshots/policies", fakeStorage{}, nil, 200},
		{"plain folder policy refused", "PUT", "/api/snapshots/policies", fakeStorage{err: storage.ErrInvalid}, map[string]any{"path": "/mnt/x/docs"}, 400},
		{"delete unknown policy", "POST", "/api/snapshots/policies/delete", fakeStorage{err: storage.ErrNotFound}, map[string]any{"id": "nope"}, 404},
		{"run policy busy", "POST", "/api/snapshots/run", fakeStorage{err: storage.ErrConflict}, map[string]any{"id": "a1"}, 409},
		{"path info", "GET", "/api/snapshots/path?path=/mnt/x/docs", fakeStorage{}, nil, 200},
		{"snapshot browse", "GET", "/api/snapshots/browse?snapshot=/mnt/x/.snapshots/a&path=docs", fakeStorage{}, nil, 200},
		{"snapshot browse refused", "GET", "/api/snapshots/browse?snapshot=/mnt/x&path=..", fakeStorage{err: storage.ErrInvalid}, nil, 400},
		{"snapshot download missing", "GET", "/api/snapshots/download/stream?snapshot=/mnt/x/.snapshots/a&path=nope", fakeStorage{}, nil, 404},
		{"snapshot restore", "POST", "/api/snapshots/restore", fakeStorage{}, map[string]any{"snapshot": "/mnt/x/.snapshots/a", "path": "a.txt", "mode": "copy"}, 200},
		{"snapshot restore gone", "POST", "/api/snapshots/restore", fakeStorage{err: storage.ErrConflict}, map[string]any{"snapshot": "/mnt/x/.snapshots/a", "path": "a.txt", "mode": "copy"}, 409},
		{"leftovers", "GET", "/api/snapshots/leftovers?mount=/mnt/x", fakeStorage{}, nil, 200},
		{"leftover compare", "GET", "/api/snapshots/leftovers/compare?path=/mnt/x/a.before-subvolume", fakeStorage{}, nil, 200},
		{"leftover remove refused", "POST", "/api/snapshots/leftovers/remove", fakeStorage{err: storage.ErrInvalid}, map[string]any{"path": "/mnt/x/a", "confirm": "a"}, 400},
		{"convert copy failed", "POST", "/api/snapshots/convert", fakeStorage{res: types.StorageResult{Error: "cp failed"}}, map[string]any{"path": "/mnt/x/docs"}, 500},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), nil, nil, WithStorage(tc.f))
			w := doJSON(t, srv, tc.method, tc.path, tc.body)
			if w.Code != tc.want {
				t.Fatalf("%s %s = %d, want %d (%s)", tc.method, tc.path, w.Code, tc.want, w.Body.String())
			}
			if strings.Contains(w.Body.String(), "boom") {
				t.Fatalf("internal error leaked: %s", w.Body.String())
			}
		})
	}
}
