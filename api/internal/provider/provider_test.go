// internal/provider/provider_test.go
package provider

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"cortex/api/internal/types"
)

// withMountFixtures points the mounts collector at temp fstab/mounts files.
func withMountFixtures(t *testing.T, fstab, mounts string) {
	t.Helper()
	dir := t.TempDir()
	f, m := filepath.Join(dir, "fstab"), filepath.Join(dir, "mounts")
	if err := os.WriteFile(f, []byte(fstab), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m, []byte(mounts), 0o600); err != nil {
		t.Fatal(err)
	}
	oldF, oldM := fstabPath, mountsPath
	fstabPath, mountsPath = f, m
	t.Cleanup(func() { fstabPath, mountsPath = oldF, oldM })
}

func TestCollectMountsMergesFstabAndLive(t *testing.T) {
	withMountFixtures(t, "UUID=b /mnt/data btrfs defaults 0 0\n", "/dev/sdz1 /mnt/manual ext4 rw 0 0\n")
	v, err := collectMounts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]types.MountStatus{}
	for _, m := range v.(types.MountsData).Mounts {
		got[m.Path] = m
	}
	if m, ok := got["/mnt/manual"]; !ok || !m.Mounted || m.Expected {
		t.Fatalf("manual mount should be mounted and not expected: %+v", got)
	}
	if m, ok := got["/mnt/data"]; !ok || m.Mounted || !m.Expected {
		t.Fatalf("fstab mount should be expected and unmounted: %+v", got)
	}
}

func TestCollectMountsNoProcIsError(t *testing.T) {
	withMountFixtures(t, "", "")
	mountsPath = filepath.Join(t.TempDir(), "missing")
	if _, err := collectMounts(context.Background()); err == nil {
		t.Fatal("want error when the live mount table is unreadable")
	}
}
