package disks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
)

// TestCmdTimeoutIsKeptOnTheDisk: a chosen timeout is written when the kernel
// has another value, left alone when equal or not chosen, and a failed write
// shows on the disk.
func TestCmdTimeoutIsKeptOnTheDisk(t *testing.T) {
	dir := t.TempDir()
	old := sysClassBlock
	sysClassBlock = dir
	t.Cleanup(func() { sysClassBlock = old })
	for _, k := range []string{"sda", "sdb", "sdc"} {
		_ = os.MkdirAll(filepath.Join(dir, k, "device"), 0o755)
		_ = os.WriteFile(filepath.Join(dir, k, "device", "timeout"), []byte("30\n"), 0o644)
	}
	disk := func(id, dev string, chosen int) types.DiskEntry {
		return types.DiskEntry{ID: id, Present: true, Device: "/dev/" + dev,
			CmdTimeout: types.DiskCmdTimeout{Chosen: chosen, Current: cmdTimeoutOf(dev)}}
	}
	var a timeoutApplier
	disks := []types.DiskEntry{disk("backup", "sda", 180), disk("other", "sdb", 0), disk("gone", "sdz", 120)}
	a.sync(disks)
	a.decorate(disks)
	cases := []struct {
		name    string
		d       types.DiskEntry
		current int
		err     bool
	}{
		{"chosen value written", disks[0], 180, false},
		{"nothing chosen: untouched", disks[1], 30, false},
		{"write fails: error shown", disks[2], 0, true},
	}
	for _, c := range cases {
		if c.d.CmdTimeout.Current != c.current || (c.d.CmdTimeout.Error != "") != c.err {
			t.Errorf("%s: %+v", c.name, c.d.CmdTimeout)
		}
	}
	// Already right: nothing written (a read-only file would fail otherwise).
	f := filepath.Join(dir, "sda", "device", "timeout")
	_ = os.Chmod(f, 0o444)
	again := []types.DiskEntry{disk("backup", "sda", 180)}
	a.sync(again)
	a.decorate(again)
	if again[0].CmdTimeout.Error != "" {
		t.Fatalf("rewrote an equal value: %+v", again[0].CmdTimeout)
	}
}

func TestCmdTimeoutPatchValidation(t *testing.T) {
	r := New()
	r.Observe([]Live{{Kernel: "sda", Model: "M", Serial: "S1", SizeBytes: 1}}, time.Unix(0, 0))
	id := ShortID(Identity("M", "S1", ""))
	for _, c := range []struct {
		v  int
		ok bool
	}{{180, true}, {0, true}, {10, false}, {601, false}, {30, true}} {
		v := c.v
		_, err := r.Update(id, Patch{CmdTimeout: &v})
		if (err == nil) != c.ok {
			t.Errorf("timeout %d: err %v", c.v, err)
		}
		if err != nil && !strings.Contains(err.Error(), "between 30 and 600") {
			t.Errorf("timeout %d: message %v", c.v, err)
		}
	}
	if snap := r.snapshotLocked(); snap.Disks[0].CmdTimeout != 30 {
		t.Fatalf("persisted %d", snap.Disks[0].CmdTimeout)
	}
}
