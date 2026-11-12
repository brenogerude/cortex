package privfs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type call struct {
	argv  string
	stdin string
}

// fakeSudo records every escalated call and performs none of them.
func fakeSudo(t *testing.T, root bool) *[]call {
	t.Helper()
	var calls []call
	oldRun, oldRoot := runSudo, isRoot
	runSudo = func(stdin []byte, argv ...string) error {
		calls = append(calls, call{argv: strings.Join(argv, " "), stdin: string(stdin)})
		return nil
	}
	isRoot = func() bool { return root }
	t.Cleanup(func() { runSudo, isRoot = oldRun, oldRoot })
	return &calls
}

// lockedDir is a directory the test user cannot write into.
func lockedDir(t *testing.T) string {
	t.Helper()
	d := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(d, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(d, 0o700) })
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	return d
}

func TestWriteFileAtomic(t *testing.T) {
	testCases := []struct {
		name      string
		locked    bool
		root      bool
		wantSudo  []string // argv prefixes, in order
		wantLocal string   // content expected on disk when no sudo is involved
	}{
		{name: "GIVEN a writable dir: WHEN written -> THEN no sudo, file replaced", wantLocal: "new"},
		{name: "GIVEN a root-owned dir and a non-root user: WHEN written -> THEN install, sync, mv through sudo", locked: true,
			wantSudo: []string{"install -m 644 -o root -g root ", "sync ", "mv -f "}},
		{name: "GIVEN a root-owned dir and root: WHEN written -> THEN the error is returned, no sudo", locked: true, root: true},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			calls := fakeSudo(t, tc.root)
			dir := t.TempDir()
			if tc.locked {
				dir = lockedDir(t)
			}
			path := filepath.Join(dir, "70-cortex-lan.network")
			err := WriteFileAtomic(path, []byte("new"), 0o644)
			if tc.locked && tc.root {
				if err == nil {
					t.Fatal("want the permission error for root, got nil")
				}
				if len(*calls) != 0 {
					t.Fatalf("root must not escalate, got %v", *calls)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(*calls) != len(tc.wantSudo) {
				t.Fatalf("sudo calls = %v, want %d", *calls, len(tc.wantSudo))
			}
			for i, p := range tc.wantSudo {
				if !strings.HasPrefix((*calls)[i].argv, p) {
					t.Errorf("call %d = %q, want prefix %q", i, (*calls)[i].argv, p)
				}
			}
			if tc.wantLocal != "" {
				b, err := os.ReadFile(path)
				if err != nil || string(b) != tc.wantLocal {
					t.Fatalf("file = %q, %v; want %q", b, err, tc.wantLocal)
				}
			}
		})
	}
}

func TestWriteFile(t *testing.T) {
	testCases := []struct {
		name     string
		locked   bool
		wantSudo []call
	}{
		{name: "GIVEN a writable file: WHEN written -> THEN no sudo"},
		{name: "GIVEN a new file in a root-owned dir: WHEN written -> THEN tee with the data, then chmod", locked: true,
			wantSudo: []call{{argv: "tee ", stdin: "1"}, {argv: "chmod 644 "}}},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			calls := fakeSudo(t, false)
			dir := t.TempDir()
			if tc.locked {
				dir = lockedDir(t)
			}
			path := filepath.Join(dir, "authorized")
			if err := WriteFile(path, []byte("1"), 0o644); err != nil {
				t.Fatal(err)
			}
			if len(*calls) != len(tc.wantSudo) {
				t.Fatalf("sudo calls = %v, want %v", *calls, tc.wantSudo)
			}
			for i, w := range tc.wantSudo {
				got := (*calls)[i]
				if !strings.HasPrefix(got.argv, w.argv) || got.stdin != w.stdin {
					t.Errorf("call %d = %+v, want prefix %q stdin %q", i, got, w.argv, w.stdin)
				}
			}
		})
	}
}

func TestRemove(t *testing.T) {
	testCases := []struct {
		name     string
		locked   bool
		missing  bool
		wantSudo []string
		wantErr  bool
	}{
		{name: "GIVEN a file in a writable dir: WHEN removed -> THEN no sudo"},
		{name: "GIVEN a file in a root-owned dir: WHEN removed -> THEN rm through sudo", locked: true, wantSudo: []string{"rm -f -- "}},
		{name: "GIVEN a missing file in a root-owned dir: WHEN removed -> THEN not-exist error, no sudo", locked: true, missing: true, wantErr: true},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			calls := fakeSudo(t, false)
			dir := t.TempDir()
			path := filepath.Join(dir, "70-cortex-lan.network")
			if !tc.missing {
				if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if tc.locked {
				if err := os.Chmod(dir, 0o500); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
				if os.Geteuid() == 0 {
					t.Skip("root ignores directory permissions")
				}
			}
			err := Remove(path)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if tc.wantErr && !os.IsNotExist(err) {
				t.Fatalf("want not-exist, got %v", err)
			}
			if len(*calls) != len(tc.wantSudo) {
				t.Fatalf("sudo calls = %v, want %v", *calls, tc.wantSudo)
			}
			for i, p := range tc.wantSudo {
				if !strings.HasPrefix((*calls)[i].argv, p) {
					t.Errorf("call %d = %q, want prefix %q", i, (*calls)[i].argv, p)
				}
			}
		})
	}
}
