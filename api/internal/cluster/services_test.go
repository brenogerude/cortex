package cluster

import (
	"context"
	"errors"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"cortex/api/internal/types"
	"cortex/api/pkg/shared/node"
)

func TestRemoveAndAddLocalService(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		given, when, then string
		unitErr           error
		wantRemoveErr     string
		wantCalls         []string
		wantAddable       []string
	}{
		{given: "a storage daemon of this host", when: "it is removed, then added back", then: "turned off then on, out of the map then back",
			wantCalls: []string{"cortex-storaged off", "cortex-storaged on"}, wantAddable: []string{"storage"}},
		{given: "a unit systemctl refuses to turn off", when: "it is removed", then: "the error, the daemon stays",
			unitErr: errors.New("sudo: a password is required"), wantRemoveErr: "password is required"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			s, _, _ := newMaster(t, "storage")
			var calls []string
			s.d.Unit = func(_ context.Context, unit string, on bool) error {
				state := "off"
				if on {
					state = "on"
				}
				calls = append(calls, unit+" "+state)
				return c.unitErr
			}
			if err := s.EnsureDaemon("storaged", "cortex-storaged", node.Storage, freePort(t)); err != nil {
				t.Fatal(err)
			}
			_, err := s.RemoveService(ctx, "local", "storaged")
			if c.wantRemoveErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantRemoveErr) {
					t.Fatalf("err = %v, want %q", err, c.wantRemoveErr)
				}
				if !hasAgent(s, "storaged") {
					t.Fatal("storaged forgotten after a failed removal")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if hasAgent(s, "storaged") {
				t.Fatal("storaged still mapped after removal")
			}
			if got := s.Nodes().Nodes[0].Addable; strings.Join(got, ",") != strings.Join(c.wantAddable, ",") {
				t.Fatalf("master addable = %v, want %v", got, c.wantAddable)
			}
			// A master restart does not record it again.
			if err := s.EnsureDaemon("storaged", "cortex-storaged", node.Storage, 1); err != nil || hasAgent(s, "storaged") {
				t.Fatalf("EnsureDaemon brought a removed daemon back (err %v)", err)
			}
			if _, err := s.AddService(ctx, "local", "storage", base, ""); err != nil {
				t.Fatal(err)
			}
			if !hasAgent(s, "storaged") || len(s.Nodes().Nodes[0].Addable) != 0 {
				t.Fatal("storaged not back after add")
			}
			if strings.Join(calls, ",") != strings.Join(c.wantCalls, ",") {
				t.Fatalf("calls = %v, want %v", calls, c.wantCalls)
			}
		})
	}
}

func hasAgent(s *Service, name string) bool {
	for _, a := range s.List().Agents {
		if a.Name == name {
			return true
		}
	}
	return false
}

func TestServiceRefusals(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		given, when, then string
		run               func(s *Service) error
		wantIs            error
		wantErr           string
	}{
		{given: "a joined node", when: "its core is removed as a service", then: "refused: unlink the instance",
			run: func(s *Service) error { _, err := s.RemoveService(ctx, "nas", "nas"); return err }, wantIs: ErrInvalid, wantErr: "unlink the whole instance"},
		{given: "a joined node that is offline", when: "its storage is removed", then: "refused, still mapped",
			run: func(s *Service) error { _, err := s.RemoveService(ctx, "nas", "nas-storage"); return err }, wantIs: ErrInvalid, wantErr: "is not online"},
		{given: "a joined node", when: "a daemon of another node is removed under its name", then: "not found",
			run: func(s *Service) error { _, err := s.RemoveService(ctx, "other", "nas-storage"); return err }, wantIs: ErrNotFound},
		{given: "a joined node", when: "a module it serves is added", then: "refused",
			run: func(s *Service) error { _, err := s.AddService(ctx, "nas", "storage", base, ""); return err }, wantIs: ErrInvalid, wantErr: "already serves storage"},
		{given: "a joined node that is offline", when: "network is added", then: "refused",
			run: func(s *Service) error { _, err := s.AddService(ctx, "nas", "network", base, ""); return err }, wantIs: ErrInvalid, wantErr: "is not online"},
		{given: "a joined node", when: "an unknown module is added", then: "refused",
			run: func(s *Service) error { _, err := s.AddService(ctx, "nas", "gpu", base, ""); return err }, wantIs: ErrInvalid, wantErr: "unknown module"},
		{given: "the master with nothing removed", when: "storage is added to it", then: "refused: nothing to add",
			run: func(s *Service) error { _, err := s.AddService(ctx, "local", "storage", base, ""); return err }, wantIs: ErrInvalid, wantErr: "no storage daemon to add"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			s, _, _ := newMaster(t, "storage")
			tk, err := s.CreateJoin(types.JoinRequest{Name: "nas", Port: 9500}, base, "")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.ClaimJoin(ctx, tokenOf(t, tk.Command), "10.0.0.5", csrs(t, "core", "storage")); err != nil {
				t.Fatal(err)
			}
			err = c.run(s)
			if !errors.Is(err, c.wantIs) || !strings.Contains(errString(err), c.wantErr) {
				t.Fatalf("err = %v, want %v containing %q", err, c.wantIs, c.wantErr)
			}
			if !hasAgent(s, "nas-storage") {
				t.Fatal("nas-storage forgotten by a refused call")
			}
		})
	}
}

func TestMissingModules(t *testing.T) {
	cases := []struct {
		given, when, then string
		have, want        []string
	}{
		{"a core only", "the missing modules are listed", "all", nil, []string{"containers", "network", "storage"}},
		{"a storage node", "the missing modules are listed", "the others", []string{"storage"}, []string{"containers", "network"}},
		{"a node with all", "the missing modules are listed", "none", []string{"network", "storage", "containers"}, []string{}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			if got := missingModules(c.have); strings.Join(got, ",") != strings.Join(c.want, ",") {
				t.Fatalf("missingModules = %v, want %v", got, c.want)
			}
		})
	}
}

func TestCallErr(t *testing.T) {
	cases := []struct {
		given, when, then string
		err               error
		want              string
		invalid           bool
	}{
		{given: "a core built before the node routes", when: "it refuses at its gate", then: "join it again once",
			err: status.Error(codes.PermissionDenied, "this agent does not serve /api/node/update"), want: "join it again once", invalid: true},
		{given: "a node that dropped the call", when: "the call fails", then: "the error as it is",
			err: status.Error(codes.Unavailable, "connection refused"), want: "connection refused"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			err := callErr("update opi5", c.err)
			if !strings.Contains(err.Error(), c.want) || errors.Is(err, ErrInvalid) != c.invalid {
				t.Fatalf("err = %v", err)
			}
		})
	}
}
