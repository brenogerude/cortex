// internal/httpapi/disks_test.go
package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"cortex/api/internal/auth"
	"cortex/api/internal/disks"
	"cortex/api/internal/store"
	"cortex/api/internal/types"
)

type fakeDisks struct{ err error }

func (f fakeDisks) Update(string, disks.Patch) (types.DisksData, error) {
	return types.DisksData{}, f.err
}
func (f fakeDisks) RenameBay(int, string) (types.DisksData, error) { return types.DisksData{}, f.err }
func (f fakeDisks) Forget(string) (types.DisksData, error)         { return types.DisksData{}, f.err }
func (f fakeDisks) Locate(string) error                            { return f.err }
func (f fakeDisks) Power(context.Context, []string, types.DiskPowerRequest) (types.DiskPowerResult, error) {
	return types.DiskPowerResult{Confirm: "PROBOX"}, f.err
}
func (f fakeDisks) MarkKernelSeen() (types.DisksData, error) {
	return types.DisksData{Disks: []types.DiskEntry{}, Bays: []types.Bay{}, Bridges: []types.UsbBridge{}}, f.err
}

func (f fakeDisks) SetSataCap(_ context.Context, id string, r types.SataCapRequest) (types.DisksData, error) {
	return types.DisksData{Disks: []types.DiskEntry{}, Bays: []types.Bay{}, Bridges: []types.UsbBridge{}}, nil
}

func (f fakeDisks) SetBridgeMode(id, mode string) (types.DisksData, error) {
	if mode != "auto" && mode != "usb-storage" {
		return types.DisksData{}, disks.InvalidError{Msg: "mode must be auto or usb-storage"}
	}
	return types.DisksData{Disks: []types.DiskEntry{}, Bays: []types.Bay{},
		Bridges: []types.UsbBridge{{ID: id, Mode: mode, Ports: []types.UsbBridgePort{}}}}, nil
}

func (f fakeDisks) PowerBays(context.Context, types.DiskPowerRequest) (types.DiskPowerResult, error) {
	return types.DiskPowerResult{}, f.err
}

func TestDiskRoutesErrorMapping(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		method string
		path   string
		body   any
		want   int
	}{
		{"update ok", nil, "PATCH", "/api/disks/abc", map[string]any{"alias": "x"}, 200},
		{"update invalid", disks.InvalidError{Msg: "alias is required"}, "PATCH", "/api/disks/abc", map[string]any{"alias": ""}, 400},
		{"update unknown", disks.ErrNotFound, "PATCH", "/api/disks/abc", map[string]any{}, 404},
		{"bay on detached disk", disks.ErrNotPresent, "PATCH", "/api/disks/abc", map[string]any{"bayNo": 1}, 409},
		{"internal error hidden", errFake("boom /dev/sda"), "PATCH", "/api/disks/abc", map[string]any{}, 500},
		{"locate accepted", nil, "POST", "/api/disks/abc/locate", nil, 202},
		{"locate busy", disks.ErrBusy, "POST", "/api/disks/abc/locate", nil, 409},
		{"power ok", nil, "POST", "/api/disks/abc/power", map[string]any{"action": "standby"}, 200},
		{"power pool guard", disks.ErrPoolHeld, "POST", "/api/disks/abc/power", map[string]any{"action": "standby"}, 409},
		{"power on SSD", disks.InvalidError{Msg: "not a spinning disk"}, "POST", "/api/disks/abc/power", map[string]any{"action": "standby"}, 400},
		{"power internal error hidden", errFake("boom"), "POST", "/api/bays/power", map[string]any{"action": "standby"}, 500},
		{"bays power ok", nil, "POST", "/api/bays/power", map[string]any{"action": "wake"}, 200},
		{"rename bay bad number", nil, "PATCH", "/api/bays/x", map[string]any{"label": "a"}, 400},
		{"forget", nil, "DELETE", "/api/disks/abc", nil, 200},
		{"forget attached disk refused", disks.InvalidError{Msg: "an attached disk cannot be forgotten"}, "DELETE", "/api/disks/abc", nil, 400},
		{"forget unknown disk", disks.ErrNotFound, "DELETE", "/api/disks/abc", nil, 404},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), nil, nil, WithDisks(fakeDisks{err: tc.err}))
			w := doJSON(t, srv, tc.method, tc.path, tc.body)
			if w.Code != tc.want {
				t.Fatalf("%s %s = %d, want %d (%s)", tc.method, tc.path, w.Code, tc.want, w.Body.String())
			}
			if tc.want == http.StatusInternalServerError && strings.Contains(w.Body.String(), "boom") {
				t.Fatalf("internal error leaked: %s", w.Body.String())
			}
		})
	}
}

type errFake string

func (e errFake) Error() string { return string(e) }
