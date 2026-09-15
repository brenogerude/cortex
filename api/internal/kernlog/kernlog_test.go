package kernlog

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		msg, kind, sev string
	}{
		{"critical target error, dev sda, sector 643936 op 0x1:(WRITE) flags 0x4800 phys_seg 16 prio class 2", KindDiskIO, SevBad},
		{"sd 0:0:0:0: [sda] tag#0 Sense Key : Illegal Request [current] ", KindDiskIO, SevBad},
		{"sd 0:0:0:0: [sda] tag#0 FAILED Result: hostbyte=DID_NO_CONNECT driverbyte=DRIVER_OK cmd_age=0s", KindDiskIO, SevBad},
		{"BTRFS error (device sda): bdev /dev/sda errs: wr 270, rd 0, flush 0, corrupt 0, gen 0", KindFS, SevBad},
		{"BTRFS warning (device sda: state E): Skipping commit of aborted transaction.", KindFS, SevWarn},
		{"sd 0:0:0:0: [sda] tag#3 uas_eh_abort_handler 0 uas-tag 1 inflight: CMD IN ", KindLink, SevWarn},
		{"usb 8-1.3: reset SuperSpeed USB device number 17 using xhci-hcd", KindLink, SevWarn},
		{"Kernel panic - not syncing: Fatal exception", KindCrash, SevBad},
		{"INFO: task btrfs-transacti:612 blocked for more than 120 seconds.", KindCrash, SevBad},
		{"BTRFS info (device sda): first mount of filesystem 352ac759", "", ""},
		{"sd 3:0:0:0: [sdd] Mode Sense: 2f 00 00 00", "", ""},
	}
	for _, c := range cases {
		k, s, ok := classify(c.msg)
		if ok != (c.kind != "") || k != c.kind || s != c.sev {
			t.Errorf("%q: %s %s %v, want %s %s", c.msg, k, s, ok, c.kind, c.sev)
		}
	}
}

func TestDeviceOf(t *testing.T) {
	dir := t.TempDir()
	old := sysBlock
	sysBlock = filepath.Join(dir, "block")
	t.Cleanup(func() { sysBlock = old })
	// sdd hangs off USB port 8-1.3, SCSI host 3.
	dev := filepath.Join(dir, "devices", "xhci", "usb8", "8-1", "8-1.3", "8-1.3:1.0", "host3", "target3:0:0", "3:0:0:0")
	_ = os.MkdirAll(dev, 0o755)
	_ = os.MkdirAll(filepath.Join(sysBlock, "sdd"), 0o755)
	_ = os.Symlink(dev, filepath.Join(sysBlock, "sdd", "device"))
	cases := map[string]string{
		"critical target error, dev sda, sector 1":                  "sda",
		"sd 0:0:0:0: [sdb] tag#0 FAILED Result: hostbyte=DID_ERROR": "sdb",
		"BTRFS error (device sdc): bdev /dev/sdc errs: wr 1":        "sdc",
		"usb 8-1.3: reset SuperSpeed USB device number 17":          "sdd",
		"scsi host3: uas_eh_device_reset_handler start":             "sdd",
		"usb 8-1.1: USB disconnect, device number 4":                "",
		"Kernel panic - not syncing":                                "",
	}
	for msg, want := range cases {
		if got := deviceOf(msg); got != want {
			t.Errorf("%q: %q, want %q", msg, got, want)
		}
	}
}

func rec(us int64, msg string) string {
	return fmt.Sprintf(`{"MESSAGE":%q,"__REALTIME_TIMESTAMP":"%d","__CURSOR":"c%d"}`, msg, us, us)
}

// TestFollowCollapsesRepeats: hundreds of identical failures on one disk are
// one event with a count; a new event is announced once; the view is newest
// first and carries the disk's alias.
func TestFollowCollapsesRepeats(t *testing.T) {
	now := time.Date(2026, 11, 17, 15, 0, 0, 0, time.UTC)
	var notes []string
	s := New(Deps{Now: func() time.Time { return now },
		DiskOf:  func(k string) (string, string) { return "id-" + k, "D4" },
		OnEvent: func(e types.KernelEvent) { notes = append(notes, Note(e)) }})
	base := now.Add(-time.Minute).UnixMicro()
	for i := 0; i < 571; i++ {
		s.ingestJSON(rec(base+int64(i)*100000, fmt.Sprintf("critical target error, dev sda, sector %d op 0x1:(WRITE)", 643936+i*1024)), "current", true)
	}
	s.ingestJSON(rec(base+58000000, "BTRFS info (device sda): using free space tree"), "current", true)
	s.ingestJSON(rec(base+59000000, "usb 8-1.4: reset SuperSpeed USB device number 14 using xhci-hcd"), "current", true)
	s.ingestJSON(`not json`, "current", true)
	v := s.View()
	if !v.Available || len(v.Events) != 2 {
		t.Fatalf("view = %+v", v)
	}
	io := v.Events[1]
	if io.Count != 571 || io.Device != "sda" || io.Disk != "D4" || io.DiskID != "id-sda" || io.Kind != KindDiskIO || io.At >= io.LastAt {
		t.Fatalf("io event = %+v", io)
	}
	if len(notes) != 2 || notes[0] != "kernel: D4 (sda): critical target error, dev sda, sector 643936 op 0x1:(WRITE)" {
		t.Fatalf("notes = %q", notes)
	}
}

// TestLastBoot: a boot that ended without the shutdown messages is unclean,
// with its crash lines first; one that logged "Journal stopped" is clean.
func TestLastBoot(t *testing.T) {
	now := time.Date(2026, 11, 17, 15, 0, 0, 0, time.UTC)
	boots := `[{"boot_id":"aaa","first_entry":1,"last_entry":1794954013000000},{"boot_id":"cur","first_entry":0,"last_entry":1794999999000000},{"boot_id":"old","first_entry":1,"last_entry":1700000000000000}]`
	for _, c := range []struct {
		name  string
		tail  string
		clean bool
	}{
		{"unclean", rec(1, "sysrq: Emergency Remount R/O"), false},
		{"clean", rec(1, "Journal stopped") + "\n" + rec(2, "reboot: Restarting system"), true},
	} {
		var asked []string
		s := New(Deps{Now: func() time.Time { return now }, BootID: func() string { return "cur" },
			Output: func(_ context.Context, args ...string) ([]byte, error) {
				asked = append(asked, strings.Join(args, " "))
				switch {
				case args[0] == "--list-boots":
					return []byte(boots), nil
				case args[0] == "-k":
					return []byte(rec(1, "Kernel panic - not syncing: oops") + "\n" + rec(2, "I/O error, dev sda, sector 9")), nil
				}
				return []byte(c.tail), nil
			}})
		s.checkLastBoot(context.Background())
		lb := s.View().LastBoot
		if !lb.Checked || lb.EndedAt == "" || len(lb.Crash) != 2 || lb.Crash[0].Kind != KindCrash {
			t.Fatalf("%s: %+v", c.name, lb)
		}
		// A panic in the log makes even a "clean" end unclean.
		if lb.Clean || !strings.Contains(asked[1], "-b aaa") {
			t.Fatalf("%s: clean %v, asked %q", c.name, lb.Clean, asked)
		}
	}
	// No crash lines: the shutdown messages decide.
	s := New(Deps{Now: func() time.Time { return now }, BootID: func() string { return "cur" },
		Output: func(_ context.Context, args ...string) ([]byte, error) {
			if args[0] == "--list-boots" {
				return []byte(boots), nil
			}
			if args[0] == "-k" {
				return nil, nil
			}
			return []byte(rec(1, "Journal stopped")), nil
		}})
	s.checkLastBoot(context.Background())
	if lb := s.View().LastBoot; !lb.Clean || len(lb.Crash) != 0 {
		t.Fatalf("clean boot: %+v", lb)
	}
}

func TestPstoreRecordsAreCrashes(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "dmesg-ramoops-0"), []byte("line\nKernel panic - not syncing: Fatal\n---[ end ]---\n"), 0o600)
	s := New(Deps{PstoreDirs: []string{dir}, Output: func(context.Context, ...string) ([]byte, error) { return nil, fmt.Errorf("no journal") }})
	s.checkLastBoot(context.Background())
	lb := s.View().LastBoot
	if len(lb.Crash) != 1 || !strings.Contains(lb.Crash[0].Message, "Kernel panic") {
		t.Fatalf("%+v", lb)
	}
}

func TestMarkSeenSurvivesARestart(t *testing.T) {
	now := time.Date(2026, 11, 17, 17, 20, 0, 0, time.UTC)
	f := filepath.Join(t.TempDir(), "state", "seen")
	s := New(Deps{SeenFile: f, Now: func() time.Time { return now }})
	if s.View().SeenAt != "" {
		t.Fatal("seen before any mark")
	}
	if err := s.MarkSeen(); err != nil {
		t.Fatal(err)
	}
	if got := New(Deps{SeenFile: f}).View().SeenAt; got != "2026-11-17T17:20:00Z" {
		t.Fatalf("after restart seenAt = %q", got)
	}
}

// TestExpectedEventsRaiseNothing: what the kernel logs while Cortex
// re-attaches a disk on purpose is marked with the reason and not announced;
// the same message later, or on another disk, is a real event.
func TestExpectedEventsRaiseNothing(t *testing.T) {
	now := time.Date(2026, 11, 17, 17, 23, 59, 0, time.UTC)
	var notes []string
	s := New(Deps{Now: func() time.Time { return now }, OnEvent: func(e types.KernelEvent) { notes = append(notes, e.Message) }})
	s.Expect("sdb", "8-1.4", "Cortex re-attached this disk", 30*time.Second)
	us := now.UnixMicro()
	s.ingestJSON(rec(us+1e6, "sd 1:0:0:0: [sdb] Synchronize Cache(10) failed: Result: hostbyte=DID_ERROR driverbyte=DRIVER_OK"), "current", true)
	s.ingestJSON(rec(us+5e6, "usb 8-1.4: reset SuperSpeed USB device number 23 using xhci-hcd"), "current", true)
	s.ingestJSON(rec(us+6e6, "sd 2:0:0:0: [sdc] Synchronize Cache(10) failed: Result: hostbyte=DID_ERROR driverbyte=DRIVER_OK"), "current", true)
	s.ingestJSON(rec(us+60e6, "sd 1:0:0:0: [sdb] Synchronize Cache(10) failed: Result: hostbyte=DID_ERROR driverbyte=DRIVER_OK"), "current", true)
	evs := s.View().Events // newest first
	want := []string{"", "", "Cortex re-attached this disk", "Cortex re-attached this disk"}
	if len(evs) != 4 {
		t.Fatalf("events = %+v", evs)
	}
	for i, e := range evs {
		if e.Expected != want[i] {
			t.Errorf("%d %q: expected %q, want %q", i, e.Message, e.Expected, want[i])
		}
	}
	if len(notes) != 2 {
		t.Fatalf("announced %q", notes)
	}
}
