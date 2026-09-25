// api/lib/btrfs/parse_test.go
package btrfs

import "testing"

func TestParseMountsBtrfsOnly(t *testing.T) {
	text := "/dev/sda /mnt/NAS_TOSH_RD1 btrfs rw,relatime 0 0\n" +
		"/dev/sda /mnt/NAS_TOSH_RD1/@home btrfs rw,relatime 0 0\n" +
		"proc /proc proc rw 0 0\n" +
		"/dev/sdc /boot ext4 rw 0 0\n"
	m := parseMounts(text)
	if len(m) != 1 {
		t.Fatalf("want 1 btrfs device, got %d: %v", len(m), m)
	}
	if m["/dev/sda"] != "/mnt/NAS_TOSH_RD1" {
		t.Fatalf("first mount should win: %v", m)
	}
}

func TestParseShow(t *testing.T) {
	text := "Label: 'NAS'  uuid: 3f2b1a90-1111-2222-3333-abcabcabcabc\n" +
		"\tTotal devices 2 FS bytes used 4508876738560\n" +
		"\tdevid    1 size 6001175126016 used 2254438369280 path /dev/sda\n" +
		"\tdevid    2 size 6001175126016 used 2254438369280 path /dev/sdb\n"
	fss := parseShow(text)
	if len(fss) != 1 {
		t.Fatalf("want 1 fs, got %d", len(fss))
	}
	if fss[0].uuid != "3f2b1a90-1111-2222-3333-abcabcabcabc" {
		t.Fatalf("uuid = %q", fss[0].uuid)
	}
	if len(fss[0].devices) != 2 || fss[0].devices[0] != "/dev/sda" || fss[0].devices[1] != "/dev/sdb" {
		t.Fatalf("devices = %v", fss[0].devices)
	}
}

// probox is `btrfs filesystem usage -b` from the NAS: 3 x 6 TB in RAID 5.
const probox = `Overall:
    Device size:		    18003525378048
    Device allocated:		     4602074234880
    Device unallocated:		    13401451143168
    Device missing:		                 0
    Device slack:		                 0
    Used:			     4595501049856
    Free (estimated):		     8937662074880	(min: 6704086884352)
    Free (statfs, df):		     8936946896896
    Data ratio:			              1.50
    Metadata ratio:		              2.00
    Global reserve:		         536870912	(used: 0)
    Multiple profiles:		                no

Data,RAID5: Size:3062311682048, Used:3058950369280 (99.89%)
   /dev/sdb	1531155841024
   /dev/sdc	1531155841024
   /dev/sdd	1531155841024

Metadata,RAID1: Size:4294967296, Used:3537485824 (82.36%)
   /dev/sdb	3221225472

System,RAID1: Size:8388608, Used:262144 (3.12%)
   /dev/sdc	   8388608

Unallocated:
   /dev/sdb	4466798059520
`

// single is a fresh one-disk btrfs volume on a 5 TB disk, also from the NAS.
const single = `Overall:
    Device size:		     5000981078016
    Used:			            163840
    Free (estimated):		     5000968495104	(min: 5000968495104)
    Data ratio:			              1.00
Data,single: Size:8388608, Used:0 (0.00%)
Metadata,single: Size:8388608, Used:131072 (1.56%)
System,single: Size:4194304, Used:16384 (0.39%)
`

func TestParseUsage(t *testing.T) {
	cases := []struct {
		given, then       string
		text              string
		total, used, free int64
		raid              string
	}{
		{"a 3 x 6 TB RAID 5 pool", "total is usable space (about 12 TB), not the 18 TB of raw disk", probox,
			3058950369280 + 3537485824 + 262144 + 8937662074880, 3058950369280 + 3537485824 + 262144, 8937662074880, "RAID5"},
		{"a single-disk volume", "total is the disk less nothing but the used bytes", single,
			131072 + 16384 + 5000968495104, 131072 + 16384, 5000968495104, "single"},
		{"output without block-group lines", "the overall figures are kept", "Device size: 100\nUsed: 40\nFree (estimated): 60\n",
			100, 40, 60, ""},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN usage is parsed -> THEN "+tc.then, func(t *testing.T) {
			c := parseUsage(tc.text)
			if c.total != tc.total || c.used != tc.used || c.free != tc.free || c.raid != tc.raid {
				t.Fatalf("got %+v, want total=%d used=%d free=%d raid=%s", c, tc.total, tc.used, tc.free, tc.raid)
			}
		})
	}
	if c := parseUsage(probox); c.total < 11_900_000_000_000 || c.total > 12_100_000_000_000 {
		t.Fatalf("RAID 5 total %d is not about 12 TB", c.total)
	}
}

func TestParseStatsSumsAcrossDevices(t *testing.T) {
	text := "[/dev/sda].write_io_errs    0\n" +
		"[/dev/sda].read_io_errs     2\n" +
		"[/dev/sda].flush_io_errs    0\n" +
		"[/dev/sda].corruption_errs  1\n" +
		"[/dev/sda].generation_errs  0\n" +
		"[/dev/sdb].read_io_errs     3\n" +
		"[/dev/sdb].corruption_errs  0\n"
	e := parseStats(text)
	if e.Read != 5 { // 2 + 3 across both devices
		t.Fatalf("read = %d, want 5", e.Read)
	}
	if e.Corruption != 1 {
		t.Fatalf("corruption = %d, want 1", e.Corruption)
	}
	if e.Write != 0 || e.Flush != 0 || e.Generation != 0 {
		t.Fatalf("unexpected nonzero: %+v", e)
	}
}
