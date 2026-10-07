// internal/services/services_test.go
package services

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cortex/api/internal/types"
	"cortex/api/lib/systemd"
)

func newTest(t *testing.T) (*Service, *FakeSystemctl, string) {
	t.Helper()
	dir := t.TempDir()
	units := filepath.Join(dir, "units")
	f := NewFakeSystemctl(units)
	bin := filepath.Join(dir, "app")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := New(Deps{Run: f.Run, UnitDir: units, BackupDir: filepath.Join(dir, "backups"),
		LookupUser: func(u string) error {
			if u == "manager" {
				return nil
			}
			return errors.New("unknown user")
		}})
	return s, f, bin
}

func find(d types.ServicesData, name string) (types.SystemService, bool) {
	for _, s := range d.Services {
		if s.Name == name {
			return s, true
		}
	}
	return types.SystemService{}, false
}

func TestList(t *testing.T) {
	s, _, _ := newTest(t)
	d, err := s.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		unit    string
		present bool
		check   func(sv types.SystemService) bool
	}{
		{"GIVEN a running package unit: WHEN listed -> THEN active, enabled, not custom", "smbd", true,
			func(sv types.SystemService) bool {
				return sv.Active == "active" && sv.UnitFile == "enabled" && !sv.Custom
			}},
		{"GIVEN a disabled unit that is not loaded: WHEN listed -> THEN shown as inactive", "nmbd", true,
			func(sv types.SystemService) bool { return sv.Active == "inactive" && sv.UnitFile == "disabled" }},
		{"GIVEN an admin unit file in the unit dir: WHEN listed -> THEN custom, not Cortex-managed", "photo-sync", true,
			func(sv types.SystemService) bool {
				return sv.Custom && !sv.Managed && sv.Description == "Photo library sync"
			}},
		{"GIVEN Cortex itself: WHEN listed -> THEN protected", "cortex-core", true,
			func(sv types.SystemService) bool { return sv.Protected == "it is Cortex itself" }},
		{"GIVEN a systemd daemon: WHEN listed -> THEN protected", "systemd-journald", true,
			func(sv types.SystemService) bool { return sv.Protected != "" }},
		{"GIVEN a template: WHEN listed -> THEN marked as a template", "getty@", true,
			func(sv types.SystemService) bool { return sv.Template }},
		{"GIVEN a not-found unit with no file: WHEN listed -> THEN hidden", "acct", false, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sv, ok := find(d, tc.unit)
			if ok != tc.present {
				t.Fatalf("present = %v, want %v", ok, tc.present)
			}
			if ok && !tc.check(sv) {
				t.Fatalf("unexpected %+v", sv)
			}
		})
	}
}

func TestAction(t *testing.T) {
	cases := []struct {
		name    string
		unit    string
		action  types.ServiceAction
		wantErr error
		check   func(sv types.SystemService) bool
	}{
		{name: "GIVEN a stopped unit: WHEN started -> THEN active", unit: "nmbd", action: types.ServiceStart,
			check: func(sv types.SystemService) bool { return sv.Active == "active" }},
		{name: "GIVEN a running unit: WHEN stopped -> THEN inactive", unit: "docker", action: types.ServiceStop,
			check: func(sv types.SystemService) bool { return sv.Active == "inactive" }},
		{name: "GIVEN a disabled unit: WHEN enabled -> THEN enabled at boot", unit: "nmbd", action: types.ServiceEnable,
			check: func(sv types.SystemService) bool { return sv.UnitFile == "enabled" }},
		{name: "GIVEN ssh: WHEN stopped -> THEN refused as protected", unit: "ssh", action: types.ServiceStop, wantErr: ErrProtected},
		{name: "GIVEN ssh: WHEN started -> THEN allowed", unit: "ssh", action: types.ServiceStart,
			check: func(sv types.SystemService) bool { return sv.Active == "active" }},
		{name: "GIVEN Cortex: WHEN restarted -> THEN refused", unit: "cortex-core", action: types.ServiceRestart, wantErr: ErrProtected},
		{name: "GIVEN a Cortex daemon seen from the master: WHEN stopped -> THEN allowed (its pages fall back)", unit: "cortex-networkd", action: types.ServiceStop,
			check: func(sv types.SystemService) bool { return sv.Active == "inactive" }},
		{name: "GIVEN a Cortex daemon seen from the master: WHEN disabled at boot -> THEN disabled", unit: "cortex-storaged", action: types.ServiceDisable,
			check: func(sv types.SystemService) bool { return sv.UnitFile == "disabled" }},
		{name: "GIVEN a template: WHEN started -> THEN refused as invalid", unit: "getty@", action: types.ServiceStart, wantErr: ErrInvalid},
		{name: "GIVEN an unknown verb: WHEN run -> THEN invalid", unit: "smbd", action: "mask", wantErr: ErrInvalid},
		{name: "GIVEN a name with a slash: WHEN run -> THEN invalid", unit: "../evil", action: types.ServiceStart, wantErr: ErrInvalid},
		{name: "GIVEN an unknown unit: WHEN run -> THEN not found", unit: "nope", action: types.ServiceStart, wantErr: ErrNotFound},
		{name: "GIVEN a static unit: WHEN enabled -> THEN systemctl's message comes back", unit: "apt-daily", action: types.ServiceEnable, wantErr: errors.New("no installation config")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _ := newTest(t)
			d, err := s.Action(context.Background(), tc.unit, tc.action)
			switch {
			case tc.wantErr == nil && err != nil:
				t.Fatalf("err = %v", err)
			case tc.wantErr != nil && !errors.Is(err, tc.wantErr) && (err == nil || !strings.Contains(err.Error(), tc.wantErr.Error())):
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.check != nil {
				sv, _ := find(d, tc.unit)
				if !tc.check(sv) {
					t.Fatalf("unexpected %+v", sv)
				}
			}
		})
	}
}

func TestCreate(t *testing.T) {
	cases := []struct {
		name    string
		spec    func(bin string) types.ServiceSpec
		wantErr string
		check   func(t *testing.T, d types.ServicesData, units string)
	}{
		{
			name: "GIVEN a valid spec with enable and start: WHEN created -> THEN the file is Cortex-managed, enabled and running",
			spec: func(bin string) types.ServiceSpec {
				return types.ServiceSpec{Name: "media-index.service", Description: "Media indexer", ExecStart: bin + " --watch", User: "manager", Enable: true, Start: true}
			},
			check: func(t *testing.T, d types.ServicesData, units string) {
				sv, ok := find(d, "media-index")
				if !ok || !sv.Managed || sv.Active != "active" || sv.UnitFile != "enabled" {
					t.Fatalf("unexpected %+v", sv)
				}
				b, _ := os.ReadFile(filepath.Join(units, "media-index.service"))
				for _, want := range []string{systemd.ManagedMarker, "Description=Media indexer", "User=manager", "Restart=on-failure", "WantedBy=multi-user.target"} {
					if !strings.Contains(string(b), want) {
						t.Fatalf("unit file lacks %q:\n%s", want, b)
					}
				}
			},
		},
		{name: "GIVEN an existing name: WHEN created -> THEN conflict",
			spec:    func(bin string) types.ServiceSpec { return types.ServiceSpec{Name: "smbd", ExecStart: bin} },
			wantErr: "already installed"},
		{name: "GIVEN a reserved name: WHEN created -> THEN refused",
			spec:    func(bin string) types.ServiceSpec { return types.ServiceSpec{Name: "systemd-evil", ExecStart: bin} },
			wantErr: "reserved"},
		{name: "GIVEN a relative command: WHEN created -> THEN refused",
			spec:    func(string) types.ServiceSpec { return types.ServiceSpec{Name: "x", ExecStart: "python3 run.py"} },
			wantErr: "absolute path"},
		{name: "GIVEN a missing program: WHEN created -> THEN refused",
			spec:    func(string) types.ServiceSpec { return types.ServiceSpec{Name: "x", ExecStart: "/no/such/bin"} },
			wantErr: "not an executable"},
		{name: "GIVEN a newline in the description: WHEN created -> THEN refused before any write",
			spec: func(bin string) types.ServiceSpec {
				return types.ServiceSpec{Name: "x", Description: "a\nExecStartPre=/bin/rm -rf /", ExecStart: bin}
			},
			wantErr: "single line"},
		{name: "GIVEN an unknown user: WHEN created -> THEN refused",
			spec:    func(bin string) types.ServiceSpec { return types.ServiceSpec{Name: "x", ExecStart: bin, User: "ghost"} },
			wantErr: "no user"},
		{name: "GIVEN a template name: WHEN created -> THEN refused",
			spec:    func(bin string) types.ServiceSpec { return types.ServiceSpec{Name: "x@", ExecStart: bin} },
			wantErr: "no '@'"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f, bin := newTest(t)
			d, err := s.Create(context.Background(), tc.spec(bin))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				ents, _ := os.ReadDir(f.UnitDir)
				if len(ents) != 1 { // only the seeded photo-sync
					t.Fatalf("unit dir changed: %v", ents)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			tc.check(t, d, f.UnitDir)
		})
	}
}

func TestDelete(t *testing.T) {
	cases := []struct {
		name    string
		unit    string
		wantErr string
	}{
		{name: "GIVEN an admin unit file: WHEN deleted -> THEN stopped, disabled, backed up and gone", unit: "photo-sync"},
		{name: "GIVEN a package unit: WHEN deleted -> THEN refused", unit: "docker", wantErr: "installed package"},
		{name: "GIVEN Cortex: WHEN deleted -> THEN refused", unit: "cortex-core", wantErr: "Cortex itself"},
		{name: "GIVEN ssh: WHEN deleted -> THEN refused", unit: "ssh", wantErr: "reachable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f, _ := newTest(t)
			d, err := s.Delete(context.Background(), tc.unit)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := find(d, tc.unit); ok {
				t.Fatal("still listed")
			}
			if _, err := os.Stat(filepath.Join(f.UnitDir, tc.unit+".service")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("file still there: %v", err)
			}
			backups, _ := filepath.Glob(filepath.Join(s.d.BackupDir, tc.unit+".service.*"))
			if len(backups) != 1 {
				t.Fatalf("backups = %v", backups)
			}
			var verbs []string
			for _, c := range f.Calls {
				verbs = append(verbs, c[1])
			}
			if !strings.Contains(strings.Join(verbs, " "), "stop disable daemon-reload reset-failed") {
				t.Fatalf("calls = %v", verbs)
			}
		})
	}
}
