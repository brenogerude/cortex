// internal/httpapi/pools_test.go
package httpapi

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"cortex/api/internal/auth"
	"cortex/api/internal/pools"
	"cortex/api/internal/store"
	"cortex/api/internal/types"
)

type fakePools struct {
	err        error
	res        types.PoolResult
	gotRecover *bool // set by Mount when non-nil
}

func (f fakePools) Subvolumes(context.Context, string) (types.PoolSubvolumes, error) {
	return types.PoolSubvolumes{Subvolumes: []types.Subvolume{}}, f.err
}
func (f fakePools) CreateSubvolume(context.Context, string, types.SubvolumeRequest) (types.PoolResult, error) {
	return f.res, f.err
}
func (f fakePools) SnapshotSubvolume(context.Context, string, types.SubvolumeRequest) (types.PoolResult, error) {
	return f.res, f.err
}
func (f fakePools) SetSubvolumeReadOnly(context.Context, string, types.SubvolumeRequest) (types.PoolResult, error) {
	return f.res, f.err
}
func (f fakePools) DeleteSubvolume(context.Context, string, types.SubvolumeRequest) (types.PoolResult, error) {
	return f.res, f.err
}
func (f fakePools) Devices(context.Context, string) (types.PoolDevices, error) {
	return types.PoolDevices{Devices: []types.PoolDevice{}}, f.err
}
func (f fakePools) RemoveDevice(context.Context, string, types.PoolDeviceRequest) (types.PoolResult, error) {
	return f.res, f.err
}
func (f fakePools) ReplaceDevice(context.Context, string, types.PoolDeviceRequest) (types.PoolResult, error) {
	return f.res, f.err
}
func (f fakePools) CancelReplace(context.Context, string) (types.PoolResult, error) {
	return f.res, f.err
}
func (f fakePools) GrowDevice(context.Context, string, types.PoolDeviceRequest) (types.PoolResult, error) {
	return f.res, f.err
}
func (f fakePools) ResetDeviceErrors(context.Context, string, types.PoolDeviceRequest) (types.PoolResult, error) {
	return f.res, f.err
}
func (f fakePools) Balance(context.Context, string) (types.PoolBalance, error) {
	return types.PoolBalance{}, f.err
}
func (f fakePools) StartBalance(context.Context, string, types.BalanceRequest) (types.PoolResult, error) {
	return f.res, f.err
}
func (f fakePools) BalanceControl(context.Context, string, string) (types.PoolResult, error) {
	return f.res, f.err
}
func (f fakePools) Candidates(context.Context) (types.PoolCandidates, error) {
	return types.PoolCandidates{}, f.err
}
func (f fakePools) Create(context.Context, types.CreatePoolRequest) (types.PoolResult, error) {
	return f.res, f.err
}
func (f fakePools) AddDevice(context.Context, string, types.AddPoolDeviceRequest) (types.PoolResult, error) {
	return f.res, f.err
}
func (f fakePools) Delete(context.Context, string, types.DeletePoolRequest) (types.PoolResult, error) {
	return f.res, f.err
}
func (f fakePools) Mount(_ context.Context, _ string, recover bool) (types.PoolResult, error) {
	if f.gotRecover != nil {
		*f.gotRecover = recover
	}
	return f.res, f.err
}
func (f fakePools) FixBootMount(context.Context, string) (types.PoolResult, error) {
	return f.res, f.err
}
func (f fakePools) Locks() (map[string]bool, error) { return map[string]bool{"u1": true}, f.err }
func (f fakePools) SetLock(context.Context, string, bool) (types.PoolResult, error) {
	return f.res, f.err
}

func TestPoolRoutes(t *testing.T) {
	cases := []struct {
		name   string
		f      fakePools
		method string
		path   string
		body   any
		want   int
	}{
		{"candidates", fakePools{}, "GET", "/api/pools/candidates", nil, 200},
		{"create dry run", fakePools{}, "POST", "/api/pools", map[string]any{"dryRun": true}, 200},
		{"create invalid", fakePools{err: fmt.Errorf("%w: too few", pools.ErrInvalid)}, "POST", "/api/pools", map[string]any{}, 400},
		{"add conflict", fakePools{err: fmt.Errorf("%w: busy", pools.ErrConflict)}, "POST", "/api/pools/u1/devices", map[string]any{}, 409},
		{"delete unknown", fakePools{err: fmt.Errorf("%w: no pool", pools.ErrNotFound)}, "DELETE", "/api/pools/u1", map[string]any{}, 404},
		{"step failed", fakePools{res: types.PoolResult{Error: "step 1 failed"}}, "POST", "/api/pools", map[string]any{}, 500},
		{"subvolumes", fakePools{}, "GET", "/api/pools/u1/subvolumes", nil, 200},
		{"devices", fakePools{}, "GET", "/api/pools/u1/devices", nil, 200},
		{"remove device too few", fakePools{err: fmt.Errorf("%w: min", pools.ErrInvalid)}, "POST", "/api/pools/u1/devices/remove", map[string]any{"devId": 2}, 400},
		{"replace device busy", fakePools{err: fmt.Errorf("%w: busy", pools.ErrConflict)}, "POST", "/api/pools/u1/devices/replace", map[string]any{"devId": 2, "diskId": "d"}, 409},
		{"grow device", fakePools{}, "POST", "/api/pools/u1/devices/grow", map[string]any{"devId": 2}, 200},
		{"reset errors unknown", fakePools{err: fmt.Errorf("%w: no", pools.ErrNotFound)}, "POST", "/api/pools/u1/devices/reset-errors", map[string]any{"devId": 9}, 404},
		{"cancel replace", fakePools{}, "POST", "/api/pools/u1/replace/cancel", nil, 200},
		{"balance", fakePools{}, "GET", "/api/pools/u1/balance", nil, 200},
		{"start balance invalid", fakePools{err: fmt.Errorf("%w: kind", pools.ErrInvalid)}, "POST", "/api/pools/u1/balance", map[string]any{"kind": "x"}, 400},
		{"pause balance idle", fakePools{err: fmt.Errorf("%w: none", pools.ErrConflict)}, "POST", "/api/pools/u1/balance/pause", nil, 409},
		{"subvolumes unmounted", fakePools{err: fmt.Errorf("%w: not mounted", pools.ErrConflict)}, "GET", "/api/pools/u1/subvolumes", nil, 409},
		{"create subvolume bad name", fakePools{err: fmt.Errorf("%w: bad", pools.ErrInvalid)}, "POST", "/api/pools/u1/subvolumes", map[string]any{"rel": "../x"}, 400},
		{"snapshot subvolume", fakePools{}, "POST", "/api/pools/u1/subvolumes/snapshot", map[string]any{"rel": "media", "target": "media-copy"}, 200},
		{"read-only unknown", fakePools{err: fmt.Errorf("%w: no", pools.ErrNotFound)}, "POST", "/api/pools/u1/subvolumes/readonly", map[string]any{"rel": "x"}, 404},
		{"delete subvolume failed", fakePools{res: types.PoolResult{Error: "step 1 failed"}}, "POST", "/api/pools/u1/subvolumes/delete", map[string]any{"rel": "x", "confirm": "x"}, 500},
		{"internal error hidden", fakePools{err: errFake("boom /dev/sda")}, "POST", "/api/pools", map[string]any{}, 500},
		{"mount without a body", fakePools{}, "POST", "/api/pools/u1/mount", nil, 200},
		{"mount with recover", fakePools{}, "POST", "/api/pools/u1/mount", map[string]any{"recover": true}, 200},
		{"mount over stray files", fakePools{err: fmt.Errorf("%w: 3 file(s) were written", pools.ErrConflict)}, "POST", "/api/pools/u1/mount", nil, 409},
		{"fix boot mount", fakePools{}, "POST", "/api/pools/u1/fix-boot-mount", nil, 200},
		{"fix boot mount without fstab line", fakePools{err: fmt.Errorf("%w: no line", pools.ErrInvalid)}, "POST", "/api/pools/u1/fix-boot-mount", nil, 400},
		{"lock settings", fakePools{}, "GET", "/api/pools/locks", nil, 200},
		{"lock on", fakePools{}, "PUT", "/api/pools/u1/lock", map[string]any{"enabled": true}, 200},
		{"lock without a body", fakePools{}, "PUT", "/api/pools/u1/lock", nil, 400},
		{"lock over stray files", fakePools{res: types.PoolResult{Error: "2 file(s) sit in /mnt/x"}}, "PUT", "/api/pools/u1/lock", map[string]any{"enabled": true}, 500},
		// No single-device removal exists, by any verb.
		{"no device removal (DELETE)", fakePools{}, "DELETE", "/api/pools/u1/devices/d1", nil, 404},
		{"no device removal (DELETE collection)", fakePools{}, "DELETE", "/api/pools/u1/devices", nil, 404},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), nil, nil, WithPools(tc.f))
			w := doJSON(t, srv, tc.method, tc.path, tc.body)
			if w.Code != tc.want {
				t.Fatalf("%s %s = %d, want %d (%s)", tc.method, tc.path, w.Code, tc.want, w.Body.String())
			}
			if tc.name == "internal error hidden" && w.Body.String() != `{"error":"pool operation failed"}` {
				t.Fatalf("internal error leaked: %s", w.Body.String())
			}
		})
	}
}

func TestPoolStepArgvNeverNull(t *testing.T) {
	res := types.PoolResult{DryRun: true, Steps: []types.PoolStep{{Note: "add to /etc/fstab"}}}
	srv := New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), nil, nil, WithPools(fakePools{res: res}))
	w := doJSON(t, srv, "POST", "/api/pools", map[string]any{"dryRun": true})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"argv":[]`) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestMountPassesRecover(t *testing.T) {
	cases := []struct {
		given, when, then string
		body              any
		want              bool
	}{
		{"a mount request", "it has no body", "recover is off", nil, false},
		{"a mount request", "it asks to recover", "recover is on", map[string]any{"recover": true}, true},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			got := !tc.want
			srv := New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), nil, nil, WithPools(fakePools{gotRecover: &got}))
			if w := doJSON(t, srv, "POST", "/api/pools/u1/mount", tc.body); w.Code != 200 {
				t.Fatalf("status %d", w.Code)
			}
			if got != tc.want {
				t.Fatalf("recover = %v, want %v", got, tc.want)
			}
		})
	}
}
