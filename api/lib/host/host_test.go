// api/lib/host/host_test.go
package host

import "testing"

// TestSplitCarvesSections proves the marker split maps each block to its field,
// including the unmarked leading /proc/stat block and the multi-line LAN tail.
func TestSplitCarvesSections(t *testing.T) {
	out := "cpu 1 2 3\n" +
		mMem + "\nMemTotal: 8 kB\n" +
		mUp + "\n123.4 100.0\n" +
		mLoad + "\n0.5 0.4 0.3\n" +
		mNet + "\n  end0: 1 2\n" +
		mTemp + "\n48200\n" +
		mPs + "\n4096\n1 (systemd) S 0\n" +
		mLan + "\nend0\nup\n1000\n" +
		mAcc + "\ngpu 12@1000000000Hz\n"

	r := split(out)
	if r.Stat != "cpu 1 2 3" {
		t.Fatalf("stat = %q", r.Stat)
	}
	if r.Meminfo != "MemTotal: 8 kB" {
		t.Fatalf("meminfo = %q", r.Meminfo)
	}
	if r.Temp != "48200" {
		t.Fatalf("temp = %q", r.Temp)
	}
	if r.Lan != "end0\nup\n1000" {
		t.Fatalf("lan = %q", r.Lan)
	}
	if r.Accel != "gpu 12@1000000000Hz" {
		t.Fatalf("accel = %q", r.Accel)
	}
}
