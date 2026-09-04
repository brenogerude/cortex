package disks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
)

func TestLinkErrorsTrackARise(t *testing.T) {
	rec := &record{}
	h := func(n int) types.DiskHealth {
		return types.DiskHealth{Status: "PASSED", CrcTracked: true, CrcErrors: n}
	}
	cases := []struct {
		name    string
		step    func() bool
		changed bool
		since   int
		rise    string
	}{
		{"first reading is the baseline", func() bool { return observeCRC(rec, h(103), "t1") }, true, 0, ""},
		{"same count changes nothing", func() bool { return observeCRC(rec, h(103), "t2") }, false, 0, ""},
		{"a rise is recorded", func() bool { return observeCRC(rec, h(6249), "t3") }, true, 6146, "t3"},
		{"an unreadable disk is skipped", func() bool {
			return observeCRC(rec, types.DiskHealth{Status: "UNKNOWN", Error: "asleep", CrcTracked: true}, "t4")
		}, false, 6146, "t3"},
		{"a disk without attr 199 is skipped", func() bool { return observeCRC(rec, types.DiskHealth{Status: "PASSED"}, "t5") }, false, 6146, "t3"},
		{"reset makes the count the baseline", func() bool { resetCRC(rec, "t6"); return true }, true, 0, ""},
		{"only new errors count after a reset", func() bool { return observeCRC(rec, h(6251), "t7") }, true, 2, "t7"},
		{"a lower count is a new counter", func() bool { return observeCRC(rec, h(5), "t8") }, true, 0, ""},
	}
	for _, c := range cases {
		if got := c.step(); got != c.changed {
			t.Fatalf("%s: changed = %v, want %v", c.name, got, c.changed)
		}
		le := linkErrorsOf(rec, h(rec.CrcLast))
		if le.Since != c.since || le.LastRiseAt != c.rise || !le.Tracked {
			t.Fatalf("%s: %+v, want since %d rise %q", c.name, le, c.since, c.rise)
		}
	}
}

func TestMergeQuirks(t *testing.T) {
	cases := []struct {
		name, cur string
		modes     map[string]string
		want      string
	}{
		{"force one", "", map[string]string{"2109:0715": BridgeUsbStorage}, "2109:0715:u"},
		{"keep entries Cortex did not write", "152d:0578:u,174c:55aa:k", map[string]string{"2109:0715": BridgeUsbStorage}, "152d:0578:u,174c:55aa:k,2109:0715:u"},
		{"back to auto removes ours only", "152d:0578:u,2109:0715:u", map[string]string{"2109:0715": BridgeAuto}, "152d:0578:u"},
		{"replaces a hand-written entry for a managed model", "2109:0715:ug", map[string]string{"2109:0715": BridgeUsbStorage}, "2109:0715:u"},
		{"nothing managed leaves it alone", "174c:55aa:k", map[string]string{}, "174c:55aa:k"},
	}
	for _, c := range cases {
		if got := mergeQuirks(c.cur, c.modes); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// The NAS's extlinux.conf shape: a normal and a recovery entry.
const extlinux = `## /boot/extlinux/extlinux.conf
default l0
menu title U-Boot menu

label l0
	menu label Ubuntu 24.04.1 LTS 6.1.0-1025-rockchip
	linux /boot/vmlinuz-6.1.0-1025-rockchip
	append root=UUID=4fc3 rootwait rw console=ttyS2,1500000 console=tty1 cgroup_enable=memory

label l0r
	menu label Ubuntu 24.04.1 LTS 6.1.0-1025-rockchip (rescue target)
	append root=UUID=4fc3 rootwait rw console=ttyS2,1500000 console=tty1 cgroup_enable=memory single
`

func TestSetBootArg(t *testing.T) {
	set := setBootArg(extlinux, "2109:0715:u", true)
	if strings.Count(set, "usb-storage.quirks=2109:0715:u") != 2 {
		t.Fatalf("both append lines need the argument:\n%s", set)
	}
	if !strings.Contains(set, "\tappend root=UUID=4fc3 rootwait rw console=ttyS2,1500000 console=tty1 cgroup_enable=memory single usb-storage.quirks=2109:0715:u") ||
		!strings.Contains(set, "\tlinux /boot/vmlinuz-6.1.0-1025-rockchip\n") {
		t.Fatalf("other lines or token order changed:\n%s", set)
	}
	if again := setBootArg(set, "2109:0715:u", true); again != set {
		t.Fatal("setting the same value twice changed the file")
	}
	if cleared := setBootArg(set, "", true); cleared != extlinux {
		t.Fatalf("clearing did not restore the original:\n%s", cleared)
	}
	cmd := "root=UUID=4fc3 rootwait rw console=tty1\n"
	if got := setBootArg(cmd, "2109:0715:u", false); got != "root=UUID=4fc3 rootwait rw console=tty1 usb-storage.quirks=2109:0715:u\n" {
		t.Fatalf("cmdline = %q", got)
	}
	if fileArgValue(set, true) != "2109:0715:u" || fileArgValue(extlinux, true) != "" {
		t.Fatal("fileArgValue")
	}
}

// fakeHost points the package's sysfs and boot paths at a temp tree.
func fakeHost(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	old := []string{quirksParam, usbDevicesDir, sysFsBtrfs, sysClassBlock}
	oldBoot, oldPause := bootFiles, reattachPause
	quirksParam = filepath.Join(dir, "quirks")
	usbDevicesDir = filepath.Join(dir, "usb")
	sysFsBtrfs = filepath.Join(dir, "btrfs")
	sysClassBlock = filepath.Join(dir, "block")
	bootFiles = []string{filepath.Join(dir, "extlinux.conf"), filepath.Join(dir, "cmdline")}
	reattachPause = 0
	t.Cleanup(func() {
		quirksParam, usbDevicesDir, sysFsBtrfs, sysClassBlock = old[0], old[1], old[2], old[3]
		bootFiles, reattachPause = oldBoot, oldPause
	})
	_ = os.WriteFile(quirksParam, []byte("\n"), 0o644)
	_ = os.WriteFile(bootFiles[0], []byte(extlinux), 0o644)
	_ = os.WriteFile(bootFiles[1], []byte("root=UUID=4fc3 rootwait rw\n"), 0o644)
	for _, p := range []string{"8-1.1", "8-1.2", "8-1.4"} {
		_ = os.MkdirAll(filepath.Join(usbDevicesDir, p), 0o755)
		_ = os.WriteFile(filepath.Join(usbDevicesDir, p, "authorized"), []byte("1"), 0o644)
	}
	// sdb is mounted; sdc is a member of that btrfs pool (not in /proc/mounts);
	// sda is idle.
	_ = os.MkdirAll(filepath.Join(sysFsBtrfs, "147c", "devices", "sdc"), 0o755)
	for _, k := range []string{"sda", "sdb", "sdc"} {
		_ = os.MkdirAll(filepath.Join(sysClassBlock, k), 0o755)
	}
	return dir
}

func liveDisk(kernel, port, driver string, mounts ...string) Live {
	return Live{Kernel: kernel, Mounts: mounts, Link: types.DiskLink{BridgeID: "2109:0715", Bridge: "VIA Labs,Inc. USB3.1 SATA Bridge",
		USBPort: port, Driver: driver}}
}

func TestBridgeApplierForcesUsbStorage(t *testing.T) {
	dir := fakeHost(t)
	live := []Live{
		liveDisk("sda", "8-1.4", "uas"),                // idle: re-attached
		liveDisk("sdb", "8-1.1", "uas", "/mnt/PROBOX"), // mounted: left alone
		liveDisk("sdc", "8-1.2", "uas"),                // pool member: left alone
	}
	busy := inUse(live)
	if busy["sda"] || !busy["sdb"] || !busy["sdc"] {
		t.Fatalf("inUse = %v", busy)
	}
	a := newBridgeApplier(filepath.Join(dir, "backups"))
	// Watch the authorized writes of each port.
	var writes []string
	modes := map[string]string{"2109:0715": BridgeUsbStorage}
	a.sync(modes, live, true, time.Unix(1000, 0))
	for _, p := range []string{"8-1.1", "8-1.2", "8-1.4"} {
		b, _ := os.ReadFile(filepath.Join(usbDevicesDir, p, "authorized"))
		writes = append(writes, p+"="+string(b))
	}
	if q, _ := os.ReadFile(quirksParam); strings.TrimSpace(string(q)) != "2109:0715:u" {
		t.Fatalf("quirks = %q", q)
	}
	ext, _ := os.ReadFile(bootFiles[0])
	cmd, _ := os.ReadFile(bootFiles[1])
	if strings.Count(string(ext), "usb-storage.quirks=2109:0715:u") != 2 || !strings.Contains(string(cmd), "usb-storage.quirks=2109:0715:u") {
		t.Fatalf("boot files:\n%s\n%s", ext, cmd)
	}
	backups, _ := os.ReadDir(filepath.Join(dir, "backups", "boot"))
	if len(backups) != 2 {
		t.Fatalf("backups = %d, want 2 (one per boot file)", len(backups))
	}
	// sda was de-authorized and re-authorized (ends at 1); the others untouched.
	if strings.Join(writes, " ") != "8-1.1=1 8-1.2=1 8-1.4=1" {
		t.Fatalf("authorized = %v", writes)
	}

	view := a.view(modes, live, []types.DiskEntry{{Device: "/dev/sdb", Alias: "Disk 1"}, {Device: "/dev/sdc", Alias: "Disk 2"}})
	if len(view) != 1 || !view[0].Live || view[0].Boot != "set" || view[0].Mode != BridgeUsbStorage ||
		!strings.Contains(view[0].Status, "Disk 1, Disk 2") || !strings.Contains(view[0].Status, "next boot") {
		t.Fatalf("view = %+v", view)
	}

	// Back to auto: Cortex takes its entries back out, others stay.
	_ = os.WriteFile(quirksParam, []byte("2109:0715:u,174c:55aa:k\n"), 0o644)
	modes["2109:0715"] = BridgeAuto
	a.sync(modes, live, true, time.Unix(2000, 0))
	if q, _ := os.ReadFile(quirksParam); strings.TrimSpace(string(q)) != "174c:55aa:k" {
		t.Fatalf("quirks after auto = %q", q)
	}
	if ext, _ := os.ReadFile(bootFiles[0]); string(ext) != extlinux {
		t.Fatalf("extlinux not restored:\n%s", ext)
	}
}

func TestBridgeApplierLeavesTheHostAloneUntilAModeIsChosen(t *testing.T) {
	fakeHost(t)
	_ = os.WriteFile(quirksParam, []byte("174c:55aa:k\n"), 0o644)
	a := newBridgeApplier("")
	a.sync(map[string]string{}, []Live{liveDisk("sda", "8-1.4", "uas")}, true, time.Unix(1, 0))
	if q, _ := os.ReadFile(quirksParam); string(q) != "174c:55aa:k\n" {
		t.Fatalf("quirks touched: %q", q)
	}
	if ext, _ := os.ReadFile(bootFiles[0]); string(ext) != extlinux {
		t.Fatal("boot file touched")
	}
	v := a.view(map[string]string{}, []Live{liveDisk("sda", "8-1.4", "uas")}, nil)
	if len(v) != 1 || v[0].Mode != BridgeAuto || v[0].Status != "Kernel default." {
		t.Fatalf("view = %+v", v)
	}
}

func TestRegistryBridgeModeValidation(t *testing.T) {
	r := New()
	if err := r.SetBridgeMode("2109:0715", "fast"); err == nil {
		t.Fatal("bad mode accepted")
	}
	if err := r.SetBridgeMode("../etc", BridgeUsbStorage); err == nil {
		t.Fatal("bad id accepted")
	}
	if err := r.SetBridgeMode("2109:0715", BridgeUsbStorage); err != nil {
		t.Fatal(err)
	}
	snap := r.snapshotLocked()
	r2 := New()
	r2.load(snap)
	if r2.BridgeModes()["2109:0715"] != BridgeUsbStorage {
		t.Fatal("mode not persisted")
	}
}
