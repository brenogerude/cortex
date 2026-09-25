// api/lib/btrfs/status_test.go
package btrfs

import (
	"testing"
	"time"
)

func TestParseScrub(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want Scrub
	}{
		{
			name: "never scrubbed",
			in:   "UUID:             5f06dc31\n\tno stats available\n\tread_errors: 0\n\tcsum_errors: 0\n\tcorrected_errors: 0\n",
			want: Scrub{},
		},
		{
			name: "finished with corrected errors",
			in: "UUID:             5f06dc31\n" +
				"Scrub started:    Sat Nov  1 01:00:01 2026\n" +
				"Status:           finished\n" +
				"Duration:         2:15:30\n" +
				"\tread_errors: 1\n\tcsum_errors: 2\n\tverify_errors: 0\n\tsuper_errors: 0\n" +
				"\tuncorrectable_errors: 0\n\tcorrected_errors: 3\n",
			want: Scrub{LastStart: "2026-11-01T01:00:01Z", DurationSec: 8130, ErrorsFound: 3, ErrorsCorrected: 3, Status: "finished"},
		},
		{
			name: "running",
			in:   "Scrub started:    Thu Nov 13 22:10:00 2026\nStatus:           running\nDuration:         0:05:00\n\tdata_bytes_scrubbed: 1000\n\ttree_bytes_scrubbed: 24\n",
			want: Scrub{Running: true, LastStart: "2026-11-13T22:10:00Z", DurationSec: 300, Status: "running", BytesScrubbed: 1024},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseScrub(tc.in, time.UTC); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestParseSnapshots(t *testing.T) {
	cases := []struct {
		name  string
		in    string
		mount string
		want  []Snapshot
	}{
		{name: "none", in: "", mount: "/mnt/p", want: nil},
		{
			name:  "two snapshots, path with spaces kept",
			mount: "/mnt/p/",
			in: "ID 257 gen 1240 cgen 1240 top level 5 otime 2026-11-13 03:00:00 path .snapshots/2026-11-13_03-00-00\n" +
				"ID 258 gen 1251 cgen 1251 top level 5 otime 2026-11-14 03:00:00 path .snapshots/my snap\n",
			want: []Snapshot{
				{ID: 257, Gen: 1240, Path: "/mnt/p/.snapshots/2026-11-13_03-00-00"},
				{ID: 258, Gen: 1251, Path: "/mnt/p/.snapshots/my snap"},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseSnapshots(tc.in, tc.mount)
			if len(got) != len(tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("[%d] got %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
}
