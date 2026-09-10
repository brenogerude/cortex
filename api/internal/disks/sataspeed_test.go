package disks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cortex/api/internal/types"
)

// sataRig is one attached Seagate behind a USB bridge, with a fake
// openSeaChest that records its argv and fails the first try when told to.
func sataRig(t *testing.T, failPlain bool) (*Service, string, *[]string) {
	t.Helper()
	fakeHost(t)
	_ = os.MkdirAll(filepath.Join(sysClassBlock, "sda", "device", "scsi_generic", "sg0"), 0o755)
	var calls []string
	oldHave, oldRun := haveSeaChest, runSeaChest
	haveSeaChest = func() bool { return true }
	runSeaChest = func(_ context.Context, args ...string) (string, int, error) {
		calls = append(calls, strings.Join(args, " "))
		if failPlain && !strings.Contains(strings.Join(args, " "), "--forceATA") {
			return "Not supported", 4, errors.New("exit status 4")
		}
		return "Successfully set the PHY speed", 0, nil
	}
	t.Cleanup(func() { haveSeaChest, runSeaChest = oldHave, oldRun })
	s := NewService(nil, nil)
	// The bridge splits the name: lsblk sees only the tail, SMART the whole.
	live := []Live{{Kernel: "sda", Model: "003-2FH18L", SmartModel: "ST5000DM003-2FH18L", Serial: "WCJ1", SizeBytes: 5e12,
		Link: types.DiskLink{Interface: "SATA 3.1", IfSpeed: "6.0 Gb/s", BridgeID: "2109:0715", USBPort: "8-1.4", Driver: "usb-storage"}}}
	s.discover = func(context.Context) ([]Live, error) { return live, nil }
	v, _ := s.Collect(context.Background())
	d := v.(types.DisksData).Disks[0]
	return s, d.ID, &calls
}

func TestSataCapCapsASeagate(t *testing.T) {
	s, id, calls := sataRig(t, false)
	alias := s.reg.View().Disks[0].Alias
	cases := []struct {
		name string
		req  types.SataCapRequest
		want string
	}{
		{"bad limit", types.SataCapRequest{Limit: "2.0", Confirm: alias}, "limit must be"},
		{"no confirmation", types.SataCapRequest{Limit: "3.0"}, "type the disk's name"},
	}
	for _, c := range cases {
		if _, err := s.SetSataCap(context.Background(), id, c.req); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: err = %v", c.name, err)
		}
	}
	if len(*calls) != 0 {
		t.Fatalf("tool ran on a refused request: %v", *calls)
	}
	v, err := s.SetSataCap(context.Background(), id, types.SataCapRequest{Limit: "3.0", Confirm: alias})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(*calls, "|") != "-d /dev/sg0 --phySpeed 2" {
		t.Fatalf("calls = %v", *calls)
	}
	c := v.Disks[0].SataCap
	if !c.Supported || !c.Tool || c.Limit != "3.0" || c.SetAt == "" || c.Error != "" {
		t.Fatalf("cap = %+v", c)
	}
}

func TestSataCapRetriesWithForceATA(t *testing.T) {
	s, id, calls := sataRig(t, true)
	alias := s.reg.View().Disks[0].Alias
	if _, err := s.SetSataCap(context.Background(), id, types.SataCapRequest{Limit: "none", Confirm: alias}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(*calls, "|") != "-d /dev/sg0 --phySpeed 0|-d /dev/sg0 --forceATA --phySpeed 0" {
		t.Fatalf("calls = %v", *calls)
	}
}

func TestSataCapRefusesADiskInUse(t *testing.T) {
	s, id, calls := sataRig(t, false)
	_ = os.MkdirAll(filepath.Join(sysFsBtrfs, "352a", "devices", "sda"), 0o755) // member of a mounted pool
	alias := s.reg.View().Disks[0].Alias
	if _, err := s.SetSataCap(context.Background(), id, types.SataCapRequest{Limit: "3.0", Confirm: alias}); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("err = %v", err)
	}
	if len(*calls) != 0 {
		t.Fatal("tool ran on a disk in use")
	}
}
