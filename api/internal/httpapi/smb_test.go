package httpapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"cortex/api/internal/auth"
	"cortex/api/internal/smb"
	"cortex/api/internal/store"
	"cortex/api/internal/types"
)

type fakeSmb struct{ err error }

func (f fakeSmb) Status(context.Context) (types.SmbStatus, error) {
	return types.SmbStatus{Installed: true, Running: true}, nil
}
func (f fakeSmb) SetGlobal(context.Context, types.SmbGlobal) (types.SmbStatus, error) {
	return types.SmbStatus{Installed: true}, f.err
}
func (f fakeSmb) Service(context.Context, types.SmbServiceRequest) (types.SmbStatus, error) {
	return types.SmbStatus{Installed: true}, f.err
}

func (f fakeSmb) Shares(context.Context) (types.SharesData, error) {
	return types.SharesData{ConfigPath: "/etc/samba/smb.conf"}, nil
}
func (f fakeSmb) SaveShare(context.Context, string, types.Share) (types.SharesData, error) {
	return types.SharesData{ConfigPath: "/etc/samba/smb.conf"}, f.err
}
func (f fakeSmb) DeleteShare(context.Context, string) (types.SharesData, error) {
	return types.SharesData{ConfigPath: "/etc/samba/smb.conf"}, f.err
}

func TestShareRoutes(t *testing.T) {
	testCases := []struct {
		given, method, path string
		err                 error
		body                any
		want                int
	}{
		{given: "the NAS", method: "GET", path: "/api/shares", want: 200},
		{given: "a valid share", method: "POST", path: "/api/shares", body: map[string]any{"name": "Backup", "path": "/mnt/BACKUP"}, want: 200},
		{given: "a share on a missing path", method: "POST", path: "/api/shares", err: smb.InvalidError{Msg: "path does not exist"}, body: map[string]any{"name": "X"}, want: 400},
		{given: "a body that is not JSON", method: "PUT", path: "/api/shares/Media", body: "x", want: 400},
		{given: "an unknown share", method: "PUT", path: "/api/shares/Ghost", err: smb.ErrNotFound, body: map[string]any{"name": "Ghost"}, want: 404},
		{given: "another edit running", method: "DELETE", path: "/api/shares/Media", err: smb.ErrBusy, want: 409},
		{given: "an existing share", method: "DELETE", path: "/api/shares/Media", want: 200},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.method+" "+tc.path+" -> THEN status and the list ride back", func(t *testing.T) {
			srv := New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), nil, nil, WithSmb(fakeSmb{err: tc.err}))
			w := doJSON(t, srv, tc.method, tc.path, tc.body)
			if w.Code != tc.want {
				t.Fatalf("got %d, want %d (%s)", w.Code, tc.want, w.Body.String())
			}
			if tc.body != "x" && !strings.Contains(w.Body.String(), `"configPath":"/etc/samba/smb.conf"`) {
				t.Fatalf("share list missing from response: %s", w.Body.String())
			}
		})
	}
}

func TestSmbRoutes(t *testing.T) {
	testCases := []struct {
		given, method, path string
		err                 error
		body                any
		want                int
		wantError           string
	}{
		{given: "a running samba", method: "GET", path: "/api/smb", want: 200},
		{given: "a valid edit", method: "PUT", path: "/api/smb/global", body: map[string]any{"workgroup": "HOME"}, want: 200},
		{given: "a rejected edit", method: "PUT", path: "/api/smb/global", err: smb.InvalidError{Msg: "workgroup must be"}, body: map[string]any{}, want: 400, wantError: "workgroup must be"},
		{given: "a body that is not JSON", method: "PUT", path: "/api/smb/global", body: "x", want: 400},
		{given: "another action running", method: "POST", path: "/api/smb/service", err: smb.ErrBusy, body: map[string]any{"unit": "smbd", "action": "restart"}, want: 409},
		{given: "samba missing", method: "POST", path: "/api/smb/service", err: smb.ErrNotInstalled, body: map[string]any{"action": "start"}, want: 409},
		{given: "systemctl failing", method: "POST", path: "/api/smb/service", err: errFake("systemctl start failed: Job failed"), body: map[string]any{"action": "start"}, want: 500, wantError: "Job failed"},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.method+" "+tc.path+" -> THEN status and body", func(t *testing.T) {
			srv := New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), nil, nil, WithSmb(fakeSmb{err: tc.err}))
			w := doJSON(t, srv, tc.method, tc.path, tc.body)
			if w.Code != tc.want {
				t.Fatalf("got %d, want %d (%s)", w.Code, tc.want, w.Body.String())
			}
			var got struct {
				Status *types.SmbStatus `json:"status"`
				Error  string           `json:"error"`
			}
			_ = json.Unmarshal(w.Body.Bytes(), &got)
			if tc.wantError != "" && !strings.Contains(got.Error, tc.wantError) {
				t.Fatalf("error = %q, want %q", got.Error, tc.wantError)
			}
			if tc.want != 400 || tc.err != nil {
				if got.Status == nil || !got.Status.Installed {
					t.Fatalf("status missing from response: %s", w.Body.String())
				}
			}
		})
	}
}
