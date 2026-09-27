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
