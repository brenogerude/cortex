package base

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"cortex/api/internal/types"
)

func TestSpecsFile(t *testing.T) {
	saved := types.HostSpecs{OS: "Debian 13", Kernel: "6.12.48", Arch: "x86_64", CPU: "i3-8100"}
	cases := []struct {
		given, when, then string
		file              *types.HostSpecs
		running           string
		refresh           bool
		wantProbes        int
		wantKernel        string
	}{
		{given: "a first start (no file)", when: "specs are asked twice", then: "probed once, then read from the file",
			running: "6.12.48", wantProbes: 1, wantKernel: "6.12.48"},
		{given: "a saved file for the running kernel", when: "specs are asked twice", then: "never probed",
			file: &saved, running: "6.12.48", wantProbes: 0, wantKernel: "6.12.48"},
		{given: "a saved file from before a kernel upgrade", when: "specs are asked twice", then: "probed once for the new kernel",
			file: &saved, running: "6.12.60", wantProbes: 1, wantKernel: "6.12.60"},
		{given: "a saved file", when: "refreshed", then: "probed again and saved",
			file: &saved, running: "6.12.48", refresh: true, wantProbes: 1, wantKernel: "6.12.48"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "specs.json")
			if c.file != nil {
				b, _ := json.Marshal(c.file)
				if err := os.WriteFile(path, b, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			probes := 0
			f := &specsFile{Path: path, Running: func() string { return c.running },
				Probe: func(context.Context) (types.HostSpecs, error) {
					probes++
					sp := saved
					sp.Kernel = c.running
					return sp, nil
				}}
			if c.refresh {
				if _, err := f.Refresh(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			f.Get()
			got := f.Get()
			if probes != c.wantProbes || got.Kernel != c.wantKernel {
				t.Fatalf("probes %d kernel %q, want %d %q", probes, got.Kernel, c.wantProbes, c.wantKernel)
			}
			var onDisk types.HostSpecs
			b, _ := os.ReadFile(path)
			if json.Unmarshal(b, &onDisk) != nil || onDisk.Kernel != c.wantKernel {
				t.Fatalf("file holds %q, want %q", onDisk.Kernel, c.wantKernel)
			}
			if fi, err := os.Stat(path); c.wantProbes > 0 && (err != nil || fi.Mode().Perm() != 0o600) {
				t.Fatalf("saved file mode = %v (%v), want 0600", fi.Mode().Perm(), err)
			}
		})
	}
}
