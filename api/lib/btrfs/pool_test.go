package btrfs

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestArgv(t *testing.T) {
	cases := []struct {
		name string
		got  []string
		want string
	}{
		{"raid5 pool gets raid1 metadata", MkfsArgv("tank", RAID5, []string{"/dev/sdb", "/dev/sdc", "/dev/sdd"}),
			"mkfs.btrfs -L tank -d raid5 -m raid1 /dev/sdb /dev/sdc /dev/sdd"},
		{"raid6 pool gets raid1c3 metadata", MkfsArgv("tank", RAID6, []string{"/dev/sdb", "/dev/sdc", "/dev/sdd", "/dev/sde"}),
			"mkfs.btrfs -L tank -d raid6 -m raid1c3 /dev/sdb /dev/sdc /dev/sdd /dev/sde"},
		{"device add", DeviceAddArgv("/dev/sde", "/mnt/tank"), "btrfs device add /dev/sde /mnt/tank"},
		{"extend keeps profile", BalanceArgv("/mnt/tank", Extend), "btrfs balance start --bg --full-balance /mnt/tank"},
		{"convert to raid6", BalanceArgv("/mnt/tank", ConvertRAID6), "btrfs balance start --bg -dconvert=raid6 -mconvert=raid1c3 /mnt/tank"},
		{"wipe partitions then disk", WipeArgv([]string{"/dev/sdb1", "/dev/sdb"}), "wipefs -a /dev/sdb1 /dev/sdb"},
		{"mount", MountArgv("/dev/sdb", "/mnt/tank"), "mount -t btrfs /dev/sdb /mnt/tank"},
		{"uuid", UUIDArgv("/dev/sdb"), "blkid -s UUID -o value /dev/sdb"},
		{"single-disk btrfs", MkfsArgv("bk", Single, []string{"/dev/sdb"}), "mkfs.btrfs -L bk -d single -m single /dev/sdb"},
		{"ext4 volume", FormatArgv("ext4", "bk", "/dev/sdb"), "mkfs.ext4 -L bk /dev/sdb"},
		{"xfs volume", FormatArgv("xfs", "bk", "/dev/sdb"), "mkfs.xfs -L bk /dev/sdb"},
		{"mount ext4", MountFSArgv("ext4", "/dev/sdb", "/mnt/bk"), "mount -t ext4 /dev/sdb /mnt/bk"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := strings.Join(tc.got, " "); got != tc.want {
				t.Fatalf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestProfileRules(t *testing.T) {
	cases := []struct {
		p         Profile
		meta      string
		min       int
		validWant bool
	}{
		{RAID5, "raid1", 3, true},
		{RAID6, "raid1c3", 4, true},
		{Single, "single", 1, true},
		{RAID1, "raid1", 2, true},
		{Profile("raid10"), "raid1", 3, false},
	}
	for _, tc := range cases {
		if tc.p.Metadata() != tc.meta || tc.p.MinDevices() != tc.min || tc.p.Valid() != tc.validWant {
			t.Errorf("%s: meta=%s min=%d valid=%v", tc.p, tc.p.Metadata(), tc.p.MinDevices(), tc.p.Valid())
		}
	}
}

func TestParseBalance(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		running bool
		detail  string
	}{
		{"idle", "No balance found on '/mnt/tank'", false, ""},
		{"running", "Balance on '/mnt/tank' is running\n3 out of about 10 chunks balanced (4 considered),  70% left\n", true,
			"3 out of about 10 chunks balanced (4 considered),  70% left"},
		{"paused", "Balance on '/mnt/tank' is paused\n1 out of about 9 chunks balanced (1 considered),  89% left", true,
			"1 out of about 9 chunks balanced (1 considered),  89% left"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, d := ParseBalance(tc.in)
			if r != tc.running || d != tc.detail {
				t.Fatalf("got (%v, %q)", r, d)
			}
		})
	}
}

func TestFstabEdits(t *testing.T) {
	dir := t.TempDir()
	fstabPath = filepath.Join(dir, "fstab")
	t.Cleanup(func() { fstabPath = "/etc/fstab" })
	base := "UUID=root / ext4 defaults 0 1\nUUID=keep /mnt/old btrfs defaults 0 0"
	if err := os.WriteFile(fstabPath, []byte(base), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := AddFstab("new-uuid", "/mnt/tank"); err != nil {
		t.Fatal(err)
	}
	if err := AddFstab("new-uuid", "/mnt/tank"); err != nil { // idempotent
		t.Fatal(err)
	}
	b, _ := os.ReadFile(fstabPath)
	want := base + "\n" + FstabLine("new-uuid", "/mnt/tank") + "\n"
	if string(b) != want {
		t.Fatalf("after add:\n%s", b)
	}
	if err := RemoveFstab("new-uuid"); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(fstabPath)
	if string(b) != base+"\n" {
		t.Fatalf("after remove:\n%q", b)
	}
	if info, _ := os.Stat(fstabPath); info.Mode().Perm() != 0o644 {
		t.Fatalf("mode changed: %v", info.Mode())
	}
}

func TestFstabOptionsFix(t *testing.T) {
	const root = "UUID=root / ext4 defaults 0 1\n"
	const backup = "UUID=bk  /mnt/BACKUP  btrfs  defaults,nofail,x-systemd.device-timeout=180s  0  0\n"
	cases := []struct {
		given, when, then string
		fstab             string
		uuid              string
		wantBefore        string
		wantErr           bool
		wantAfter         string
	}{
		{"a pool line waiting 5s", "it is fixed", "only its options change",
			root + "UUID=pb  /mnt/PROBOX  btrfs  defaults,nofail,x-systemd.device-timeout=5s  0  0\n" + backup, "pb",
			"defaults,nofail,x-systemd.device-timeout=5s", false,
			root + "UUID=pb  /mnt/PROBOX  btrfs  " + FstabOptions + "  0  0\n" + backup},
		{"a pool line without dump and pass", "it is fixed", "they are added as 0 0",
			root + "UUID=pb /mnt/PROBOX btrfs defaults", "pb",
			"defaults", false,
			root + "UUID=pb  /mnt/PROBOX  btrfs  " + FstabOptions + "  0  0"},
		{"a pool already on the standard options", "it is read", "they match",
			root + backup, "bk", FstabOptions, false, root + backup},
		{"no line for the pool", "it is fixed", "it fails and nothing changes",
			root + backup, "missing", "", true, root + backup},
		{"a commented-out line for the pool", "it is fixed", "the comment is not a line",
			root + "#UUID=pb /mnt/PROBOX btrfs defaults 0 0\n", "pb", "", true,
			root + "#UUID=pb /mnt/PROBOX btrfs defaults 0 0\n"},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			dir := t.TempDir()
			fstabPath = filepath.Join(dir, "fstab")
			t.Cleanup(func() { fstabPath = "/etc/fstab" })
			if err := os.WriteFile(fstabPath, []byte(tc.fstab), 0o644); err != nil {
				t.Fatal(err)
			}
			if got := FstabOptionsOf(tc.uuid); got != tc.wantBefore {
				t.Fatalf("options = %q, want %q", got, tc.wantBefore)
			}
			if err := SetFstabOptions(tc.uuid); (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, want error %v", err, tc.wantErr)
			}
			b, _ := os.ReadFile(fstabPath)
			if string(b) != tc.wantAfter {
				t.Fatalf("fstab:\n%q\nwant:\n%q", b, tc.wantAfter)
			}
		})
	}
}

func TestShowLabel(t *testing.T) {
	got := parseShow("Label: 'n300-01_btrfs'  uuid: e4e0\n\tdevid    1 size 1 used 1 path /dev/sdb1\nLabel: none  uuid: 5f06\n\tdevid 1 size 1 used 1 path /dev/sdc1")
	want := []shownFS{{uuid: "e4e0", label: "n300-01_btrfs", devices: []string{"/dev/sdb1"}}, {uuid: "5f06", devices: []string{"/dev/sdc1"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}
