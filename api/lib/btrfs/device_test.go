package btrfs

import (
	"reflect"
	"testing"

	"cortex/api/internal/types"
)

func TestParseShowRaw(t *testing.T) {
	testCases := []struct {
		given, when, then string
		text              string
		want              []DeviceEntry
	}{
		{"two present members", "show is parsed", "each has its devid, sizes and path",
			"Label: 'tank'  uuid: x\n\tTotal devices 2 FS bytes used 100\n\tdevid    1 size 6000 used 100 path /dev/sda\n\tdevid    2 size 8000 used 120 path /dev/sdb\n",
			[]DeviceEntry{{1, 6000, 100, "/dev/sda", false}, {2, 8000, 120, "/dev/sdb", false}}},
		{"a missing member", "show is parsed", "it is flagged with no path",
			"\tdevid    3 size 6000 used 90 path <missing disk>\n\t*** Some devices missing\n",
			[]DeviceEntry{{3, 6000, 90, "", true}}},
		{"a replace target", "show is parsed", "it shows as devid 0",
			"\tdevid    0 size 6000 used 10 path /dev/sdc\n",
			[]DeviceEntry{{0, 6000, 10, "/dev/sdc", false}}},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			if got := ParseShowRaw(tc.text); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestParseDeviceStats(t *testing.T) {
	got := ParseDeviceStats("[/dev/sda].write_io_errs    0\n[/dev/sda].read_io_errs     4\n[/dev/sda].corruption_errs  1\n[devid:3].flush_io_errs 2\n")
	want := map[string]types.DeviceErrors{"/dev/sda": {Read: 4, Corruption: 1}, "devid:3": {Flush: 2}}
	t.Run("GIVEN stats for a present and a missing member: WHEN parsed -> THEN counters key by bracket", func(t *testing.T) {
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v", got)
		}
	})
}

func TestParseReplaceStatus(t *testing.T) {
	testCases := []struct {
		given, when, then string
		text              string
		running           bool
		pct               float64
	}{
		{"a running replace", "status is parsed", "it is running with its percent", "45.2% done, 0 write errs, 0 uncorr. read errs\n", true, 45.2},
		{"no replace ever", "status is parsed", "it is idle", "Never started\n", false, 0},
		{"a finished replace", "status is parsed", "it is idle", "Started on 9.Dec 10:00:00, finished on 9.Dec 14:00:00, 0 write errs, 0 uncorr. read errs\n", false, 0},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			r, p, _ := ParseReplaceStatus(tc.text)
			if r != tc.running || p != tc.pct {
				t.Fatalf("got %v %v", r, p)
			}
		})
	}
}

func TestDeviceArgv(t *testing.T) {
	testCases := []struct {
		given, when, then string
		got, want         []string
	}{
		{"a present member", "replace argv is built", "it spares the old disk with -r", ReplaceStartArgv(2, "/dev/sdd", "/mnt/t", false), []string{"btrfs", "replace", "start", "-f", "-r", "2", "/dev/sdd", "/mnt/t"}},
		{"a missing member", "replace argv is built", "it drops -r", ReplaceStartArgv(3, "/dev/sdd", "/mnt/t", true), []string{"btrfs", "replace", "start", "-f", "3", "/dev/sdd", "/mnt/t"}},
		{"a missing member", "remove argv is built", "it names missing", DeviceRemoveArgv(3, "/mnt/t", true), []string{"btrfs", "device", "remove", "missing", "/mnt/t"}},
		{"a member", "resize argv is built", "it grows that devid to max", ResizeMaxArgv(2, "/mnt/t"), []string{"btrfs", "filesystem", "resize", "2:max", "/mnt/t"}},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			if !reflect.DeepEqual(tc.got, tc.want) {
				t.Fatalf("got %v", tc.got)
			}
		})
	}
}
