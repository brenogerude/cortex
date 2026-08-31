// internal/disks/registry_test.go
package disks

import (
	"context"
	"errors"
	"testing"
	"time"

	"cortex/api/internal/types"
)

var t0 = time.Date(2026, 11, 14, 4, 0, 0, 0, time.UTC)

func ptr[T any](v T) *T { return &v }

func byAlias(v types.DisksData) map[string]types.DiskEntry {
	m := map[string]types.DiskEntry{}
	for _, d := range v.Disks {
		m[d.Alias] = d
	}
	return m
}

func TestIdentity(t *testing.T) {
	cases := []struct{ model, serial, wwn, want string }{
		{"TOSHIBA", "X9A0", "0x5000039ABC", "wwn:0x5000039abc"},
		{"TOSHIBA", "X9A0", "", "sn:TOSHIBA:X9A0"},
		{"TOSHIBA", "", "", ""},
		{" M ", " S ", " ", "sn:M:S"},
	}
	for _, c := range cases {
		if got := Identity(c.model, c.serial, c.wwn); got != c.want {
			t.Errorf("Identity(%q,%q,%q) = %q, want %q", c.model, c.serial, c.wwn, got, c.want)
		}
	}
}

// A disk keeps its alias when the kernel renames it (sda -> sdc) across a
// reboot, and a new disk gets the next free "Disk N".
func TestObserveStableAliasAcrossRename(t *testing.T) {
	r := New()
	a := Live{Kernel: "sda", Model: "TOSHIBA", Serial: "A1", ByPath: "usb-port1"}
	b := Live{Kernel: "sdb", Model: "SEAGATE", Serial: "B2", ByPath: "usb-port2"}

	v, changed := r.Observe([]Live{a, b}, t0)
	if !changed {
		t.Fatal("first sight must persist")
	}
	got := byAlias(v)
	if got["Disk 1"].Serial != "A1" || got["Disk 2"].Serial != "B2" {
		t.Fatalf("auto aliases wrong: %+v", got)
	}

	a.Kernel, b.Kernel = "sdc", "sdd"
	v, _ = r.Observe([]Live{b, a}, t0.Add(time.Minute))
	got = byAlias(v)
	if got["Disk 1"].Device != "/dev/sdc" || got["Disk 2"].Device != "/dev/sdd" {
		t.Fatalf("alias did not follow identity across rename: %+v", got)
	}

	if _, changed := r.Observe([]Live{b, a}, t0.Add(2*time.Minute)); changed {
		t.Fatal("an idle tick must not rewrite the registry")
	}
}

func TestObserveMissingDiskStaysListed(t *testing.T) {
	r := New()
	a := Live{Kernel: "sda", Model: "M", Serial: "A1"}
	r.Observe([]Live{a}, t0)
	v, _ := r.Observe(nil, t0.Add(time.Hour))
	d := byAlias(v)["Disk 1"]
	if d.Present || d.Serial != "A1" || d.Device != "" {
		t.Fatalf("detached disk must stay listed as not present: %+v", d)
	}
}

func TestObserveDuplicateAndUnidentified(t *testing.T) {
	r := New()
	dup1 := Live{Kernel: "sda", Model: "BRIDGE", Serial: "000000"}
	dup2 := Live{Kernel: "sdb", Model: "BRIDGE", Serial: "000000"}
	anon := Live{Kernel: "sdc", Model: "X"}
	v, _ := r.Observe([]Live{dup1, dup2, anon}, t0)
	if len(r.disks) != 0 {
		t.Fatalf("ambiguous or unidentified disks must not be registered: %+v", r.disks)
	}
	dups := 0
	for _, d := range v.Disks {
		if d.Duplicate {
			dups++
		}
	}
	if dups != 2 || len(v.Disks) != 3 {
		t.Fatalf("want 2 duplicates of 3 listed, got %+v", v.Disks)
	}
}

func TestUpdateValidation(t *testing.T) {
	cases := []struct {
		name    string
		patch   Patch
		wantErr string // "" ok, "invalid", "notfound"
		check   func(t *testing.T, d types.DiskEntry)
	}{
		{name: "rename", patch: Patch{Alias: ptr("  Parity  ")}, check: func(t *testing.T, d types.DiskEntry) {
			if d.Alias != "Parity" {
				t.Fatalf("alias = %q", d.Alias)
			}
		}},
		{name: "alias taken (case-insensitive)", patch: Patch{Alias: ptr("disk 2")}, wantErr: "invalid"},
		{name: "empty alias", patch: Patch{Alias: ptr(" ")}, wantErr: "invalid"},
		{name: "control char", patch: Patch{Alias: ptr("a\x01b")}, wantErr: "invalid"},
		{name: "tags cleaned and sorted", patch: Patch{Tags: ptr([]string{"Backup", "primary", "backup", ""})}, check: func(t *testing.T, d types.DiskEntry) {
			if len(d.Tags) != 2 || d.Tags[0] != "backup" || d.Tags[1] != "primary" {
				t.Fatalf("tags = %v", d.Tags)
			}
		}},
		{name: "bad tag", patch: Patch{Tags: ptr([]string{"no spaces"})}, wantErr: "invalid"},
		{name: "notes keep newlines", patch: Patch{Notes: ptr("bought 2024\nRMA once")}, check: func(t *testing.T, d types.DiskEntry) {
			if d.Notes != "bought 2024\nRMA once" {
				t.Fatalf("notes = %q", d.Notes)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := New()
			r.Observe([]Live{{Kernel: "sda", Model: "M", Serial: "A1"}, {Kernel: "sdb", Model: "M", Serial: "B2"}}, t0)
			id := ShortID("sn:M:A1")
			v, err := r.Update(id, tc.patch)
			var inv InvalidError
			switch tc.wantErr {
			case "invalid":
				if !errors.As(err, &inv) {
					t.Fatalf("want InvalidError, got %v", err)
				}
				return
			case "":
				if err != nil {
					t.Fatal(err)
				}
			}
			for _, d := range v.Disks {
				if d.ID == id {
					tc.check(t, d)
					return
				}
			}
			t.Fatal("edited disk missing from view")
		})
	}
	if _, err := New().Update("nope", Patch{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown id: want ErrNotFound, got %v", err)
	}
}

// A bay is bound to the port path, so a replacement disk on the same port shows
// up in the same bay without any edit.
func TestBayFollowsPortAcrossReplacement(t *testing.T) {
	r := New()
	old := Live{Kernel: "sda", Model: "M", Serial: "OLD", ByPath: "platform-usb-0:1:1.0-scsi-0:0:0:0"}
	r.Observe([]Live{old}, t0)
	v, err := r.Update(ShortID("sn:M:OLD"), Patch{BayNo: ptr(3)})
	if err != nil {
		t.Fatal(err)
	}
	if v.Bays[0].No != 3 || v.Bays[0].Label != "Bay 3" || v.Disks[0].BayLabel != "Bay 3" {
		t.Fatalf("bay not bound: %+v", v)
	}

	repl := Live{Kernel: "sda", Model: "M", Serial: "NEW", ByPath: old.ByPath}
	v, _ = r.Observe([]Live{repl}, t0.Add(time.Hour))
	got := byAlias(v)
	if got["Disk 2"].BayNo != 3 || got["Disk 1"].Present || got["Disk 1"].BayNo != 0 {
		t.Fatalf("replacement should inherit bay 3, old disk listed as gone: %+v", got)
	}
	if v.Bays[0].DiskID != ShortID("sn:M:NEW") {
		t.Fatalf("bay occupant = %q", v.Bays[0].DiskID)
	}
}

func TestBayErrors(t *testing.T) {
	r := New()
	r.Observe([]Live{{Kernel: "sda", Model: "M", Serial: "A1"}}, t0)
	id := ShortID("sn:M:A1")
	var inv InvalidError
	if _, err := r.Update(id, Patch{BayNo: ptr(1)}); !errors.As(err, &inv) {
		t.Fatalf("no port path: want InvalidError, got %v", err)
	}
	r.Observe(nil, t0.Add(time.Minute))
	if _, err := r.Update(id, Patch{BayNo: ptr(1)}); !errors.Is(err, ErrNotPresent) {
		t.Fatalf("detached: want ErrNotPresent, got %v", err)
	}
	if _, err := r.RenameBay(9, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rename unknown bay: want ErrNotFound, got %v", err)
	}
}

func TestForgetOnlyDetached(t *testing.T) {
	r := New()
	a := Live{Kernel: "sda", Model: "M", Serial: "A1"}
	r.Observe([]Live{a}, t0)
	id := ShortID("sn:M:A1")
	var inv InvalidError
	if _, err := r.Forget(id); !errors.As(err, &inv) {
		t.Fatalf("attached disk: want InvalidError, got %v", err)
	}
	r.Observe(nil, t0.Add(time.Minute))
	v, err := r.Forget(id)
	if err != nil || len(v.Disks) != 0 {
		t.Fatalf("forget detached: err=%v view=%+v", err, v)
	}
}

func TestSnapshotRoundTrip(t *testing.T) {
	r := New()
	r.Observe([]Live{{Kernel: "sda", Model: "M", Serial: "A1", ByPath: "p1"}}, t0)
	r.Update(ShortID("sn:M:A1"), Patch{Alias: ptr("Primary"), BayNo: ptr(1)})

	r2 := New()
	r2.load(r.Snapshot().(snapshot))
	v, _ := r2.Observe([]Live{{Kernel: "sdz", Model: "M", Serial: "A1", ByPath: "p1"}}, t0.Add(time.Hour))
	if d := byAlias(v)["Primary"]; d.BayNo != 1 || d.Device != "/dev/sdz" {
		t.Fatalf("registry did not survive reload: %+v", v)
	}
}

// After a restart the service must observe before answering an edit that needs
// the hardware, instead of reporting an attached disk as detached.
func TestServiceObservesBeforeFirstEdit(t *testing.T) {
	r := New()
	r.Observe([]Live{{Kernel: "sda", Model: "M", Serial: "A1", ByPath: "p1"}}, t0)
	restarted := New()
	restarted.load(r.Snapshot().(snapshot))
	s := &Service{reg: restarted, locating: map[string]bool{}, power: newPowerApplier(), now: time.Now, discover: func(context.Context) ([]Live, error) {
		return []Live{{Kernel: "sdb", Model: "M", Serial: "A1", ByPath: "p1"}}, nil
	}}
	v, err := s.Update(ShortID("sn:M:A1"), Patch{BayNo: ptr(2)})
	if err != nil {
		t.Fatalf("first edit after restart: %v", err)
	}
	if v.Disks[0].BayNo != 2 || v.Disks[0].Device != "/dev/sdb" {
		t.Fatalf("got %+v", v.Disks[0])
	}
}
