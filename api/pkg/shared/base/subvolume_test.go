package base

import (
	"errors"
	"testing"

	"cortex/api/internal/containers"
)

func TestFindSubvolume(t *testing.T) {
	const mounts = "/dev/sda2 / btrfs rw 0 0\n/dev/sdb1 /mnt/pool btrfs rw 0 0\n/dev/sdc1 /mnt/pool/usb ext4 rw 0 0\n/dev/sdd1 /mnt/my\\040disk btrfs rw 0 0\n"
	is := func(p string) (bool, error) {
		switch p {
		case "/mnt/pool", "/mnt/pool/apps", "/mnt/my disk", "/", "/srv":
			return true, nil
		case "/mnt/pool/apps/new":
			return false, errors.New("no such folder")
		}
		return false, nil
	}
	for _, c := range []struct{ given, path, sub, mount string }{
		{"a folder in a subvolume", "/mnt/pool/apps/tv/config", "/mnt/pool/apps", "/mnt/pool"},
		{"a folder that is not there yet", "/mnt/pool/apps/new", "/mnt/pool/apps", "/mnt/pool"},
		{"a folder at the top of a pool", "/mnt/pool/media", "/mnt/pool", "/mnt/pool"},
		{"a pool with a space in its name", "/mnt/my disk/x", "/mnt/my disk", "/mnt/my disk"},
		{"another filesystem inside the pool", "/mnt/pool/usb/x", "", ""},
		{"the system disk", "/srv/x", "", ""},
		{"a pool whose name starts the same", "/mnt/pool2/x", "", ""},
	} {
		got, ok := findSubvolume(mounts, c.path, is)
		if want := (containers.Subvolume{Path: c.sub, Mount: c.mount}); got != want || ok != (c.sub != "") {
			t.Errorf("GIVEN %s: WHEN looked up -> THEN %v, got %v", c.given, want, got)
		}
	}
}
