package pools

import (
	"context"
	"errors"
	"strings"
	"testing"

	"cortex/api/internal/types"
)

// tank (raid5 on /mnt/tank) members: sdx 6 TB with 1 TB used, sdy and sdz
// 6 TB on 8 TB disks with 1 TB used each. Per-world knobs change it.
type devWorld struct {
	*world
	show     string
	replace  string
	units    string
	journal  string
	statsOut string
	balance  string // `balance status` text
	df       string // `filesystem df` text
}

func newDevWorld() *devWorld {
	return &devWorld{
		world: newWorld(),
		show: "Label: 'tank'  uuid: tank-uuid\n" +
			"\tdevid    1 size 6000000000000 used 1000000000000 path /dev/sdx\n" +
			"\tdevid    2 size 6000000000000 used 1000000000000 path /dev/sdy\n" +
			"\tdevid    3 size 6000000000000 used 1000000000000 path /dev/sdz\n",
		replace:  "Never started\n",
		balance:  "No balance found on '/mnt/tank'\n",
		df:       tankDF,
		statsOut: "[/dev/sdx].read_io_errs 5\n[/dev/sdy].read_io_errs 0\n",
	}
}

func (w *devWorld) svc() *Service {
	s := w.world.svc()
	run := s.d.Run
	s.d.Run = func(ctx context.Context, argv []string) (string, error) {
		cmd := strings.Join(argv, " ")
		switch {
		case strings.HasPrefix(cmd, "btrfs filesystem show --raw"):
			return w.show, nil
		case strings.HasPrefix(cmd, "btrfs device stats /mnt"):
			return w.statsOut, nil
		case strings.HasPrefix(cmd, "btrfs replace status"):
			return w.replace, nil
		case strings.HasPrefix(cmd, "systemctl list-units"):
			return w.units, nil
		case strings.HasPrefix(cmd, "btrfs balance status"):
			return w.balance, nil
		case strings.HasPrefix(cmd, "btrfs filesystem df"):
			return w.df, nil
		case strings.HasPrefix(cmd, "journalctl"):
			return w.journal, nil
		case strings.HasPrefix(cmd, "blockdev --getsize64 /dev/sdx"):
			return "6000000000000\n", nil
		case strings.HasPrefix(cmd, "blockdev --getsize64"):
			return "8000000000000\n", nil
		}
		return run(ctx, argv)
	}
	return s
}

// reads are the commands Devices issues; actions are everything else.
func actions(ran []string) []string {
	var out []string
	for _, c := range ran {
		for _, p := range []string{"btrfs filesystem show", "btrfs filesystem df", "btrfs balance status", "btrfs device stats /mnt", "btrfs replace status", "systemctl list-units", "journalctl", "blockdev --getsize64", "lsblk", "find "} {
			if strings.HasPrefix(c, p) {
				c = ""
				break
			}
		}
		if c != "" {
			out = append(out, c)
		}
	}
	return out
}

func TestDevices(t *testing.T) {
	testCases := []struct {
		given, when, then string
		setup             func(w *devWorld)
		check             func(t *testing.T, got types.PoolDevices)
	}{
		{"three present members", "members are read", "sizes, disk size and errors are joined per devid", nil, func(t *testing.T, got types.PoolDevices) {
			if len(got.Devices) != 3 || got.Profile != "raid5" || got.Replace.Running {
				t.Fatalf("got %+v", got)
			}
			x, y := got.Devices[0], got.Devices[1]
			if x.Errors.Read != 5 || x.DiskBytes != 6e12 || y.DiskBytes != 8e12 || y.UsedBytes != 1e12 {
				t.Fatalf("x %+v y %+v", x, y)
			}
		}},
		{"a running replace and a missing member", "members are read", "progress and the missing flag show", func(w *devWorld) {
			w.replace = "12.5% done, 0 write errs, 0 uncorr. read errs\n"
			w.show = strings.Replace(w.show, "path /dev/sdz", "path <missing disk>", 1)
		}, func(t *testing.T, got types.PoolDevices) {
			if !got.Replace.Running || got.Replace.Percent != 12.5 || !got.Devices[2].Missing || got.Devices[2].Path != "" {
				t.Fatalf("got %+v", got)
			}
		}},
		{"a running and a failed remove unit", "members are read", "the member shows removing and the failure text", func(w *devWorld) {
			w.units = "cortex-devrm-tank-uuid-2.service loaded active running Remove\ncortex-devrm-tank-uuid-3.service loaded failed failed Remove\n"
			w.journal = "ERROR: error removing device '/dev/sdz': No space left on device\n"
		}, func(t *testing.T, got types.PoolDevices) {
			if !got.Devices[1].Removing || got.Devices[2].Removing || !strings.Contains(got.Devices[2].RemoveError, "No space left") {
				t.Fatalf("got %+v", got.Devices)
			}
		}},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			w := newDevWorld()
			if tc.setup != nil {
				tc.setup(w)
			}
			got, err := w.svc().Devices(context.Background(), "tank-uuid")
			if err != nil {
				t.Fatal(err)
			}
			tc.check(t, got)
		})
	}
}

func TestDeviceActions(t *testing.T) {
	ctx := context.Background()
	four := "\tdevid    4 size 6000000000000 used 1000000000000 path /dev/sdw\n"
	testCases := []struct {
		given, when, then string
		setup             func(w *devWorld)
		do                func(s *Service) (types.PoolResult, error)
		wantErr           error
		msg               string
		want              []string
	}{
		{"a four-disk raid5", "a member is removed with the name typed", "the remove runs detached under systemd", func(w *devWorld) { w.show += four },
			func(s *Service) (types.PoolResult, error) {
				return s.RemoveDevice(ctx, "tank-uuid", types.PoolDeviceRequest{DevID: 2, Confirm: "tank"})
			}, nil, "", []string{
				"systemctl reset-failed cortex-devrm-tank-uuid-2.service",
				"systemd-run --unit=cortex-devrm-tank-uuid-2 --description=Remove a disk from tank btrfs device remove 2 /mnt/tank",
			}},
		{"a four-disk raid5 with a missing member", "the missing member is removed", "btrfs removes missing", func(w *devWorld) {
			w.show += four
			w.show = strings.Replace(w.show, "path /dev/sdz", "path <missing disk>", 1)
		}, func(s *Service) (types.PoolResult, error) {
			return s.RemoveDevice(ctx, "tank-uuid", types.PoolDeviceRequest{DevID: 3, Confirm: "tank"})
		}, nil, "", []string{
			"systemctl reset-failed cortex-devrm-tank-uuid-3.service",
			"systemd-run --unit=cortex-devrm-tank-uuid-3 --description=Remove a disk from tank btrfs device remove missing /mnt/tank",
		}},
		{"a three-disk raid5", "a member is removed", "it is refused below the minimum", nil,
			func(s *Service) (types.PoolResult, error) {
				return s.RemoveDevice(ctx, "tank-uuid", types.PoolDeviceRequest{DevID: 2, Confirm: "tank"})
			}, ErrInvalid, "at least 3 disks", nil},
		{"a four-disk raid5 nearly full", "a member is removed", "it is refused for lack of room", func(w *devWorld) {
			w.show = strings.ReplaceAll(w.show+four, "used 1000000000000", "used 5900000000000")
		}, func(s *Service) (types.PoolResult, error) {
			return s.RemoveDevice(ctx, "tank-uuid", types.PoolDeviceRequest{DevID: 2, Confirm: "tank"})
		}, ErrConflict, "unallocated", nil},
		{"a four-disk raid5", "a member is removed without the name", "it asks for the name", func(w *devWorld) { w.show += four },
			func(s *Service) (types.PoolResult, error) {
				return s.RemoveDevice(ctx, "tank-uuid", types.PoolDeviceRequest{DevID: 2})
			}, ErrInvalid, "confirm", nil},
		{"a remove already running", "another member is removed", "it is refused", func(w *devWorld) {
			w.show += four
			w.units = "cortex-devrm-tank-uuid-1.service loaded active running Remove\n"
		}, func(s *Service) (types.PoolResult, error) {
			return s.RemoveDevice(ctx, "tank-uuid", types.PoolDeviceRequest{DevID: 2, Confirm: "tank"})
		}, ErrConflict, "being removed", nil},
		{"a failing member and a blank disk", "it is replaced", "btrfs copies it in the background sparing the old disk", nil,
			func(s *Service) (types.PoolResult, error) {
				return s.ReplaceDevice(ctx, "tank-uuid", types.PoolDeviceRequest{DevID: 1, DiskID: "a", Confirm: "tank"})
			}, nil, "", []string{"btrfs replace start -f -r 1 /dev/sda /mnt/tank"}},
		{"a missing member", "it is replaced", "btrfs rebuilds it without -r", func(w *devWorld) {
			w.show = strings.Replace(w.show, "path /dev/sdx", "path <missing disk>", 1)
		}, func(s *Service) (types.PoolResult, error) {
			return s.ReplaceDevice(ctx, "tank-uuid", types.PoolDeviceRequest{DevID: 1, DiskID: "a", Confirm: "tank"})
		}, nil, "", []string{"btrfs replace start -f 1 /dev/sda /mnt/tank"}},
		{"a smaller new disk", "a member is replaced", "it is refused", func(w *devWorld) { w.disks[0].SizeBytes = 4e12 },
			func(s *Service) (types.PoolResult, error) {
				return s.ReplaceDevice(ctx, "tank-uuid", types.PoolDeviceRequest{DevID: 1, DiskID: "a", Confirm: "tank"})
			}, ErrInvalid, "smaller", nil},
		{"a replace already running", "a member is replaced", "it is refused", func(w *devWorld) { w.replace = "3.0% done\n" },
			func(s *Service) (types.PoolResult, error) {
				return s.ReplaceDevice(ctx, "tank-uuid", types.PoolDeviceRequest{DevID: 1, DiskID: "a", Confirm: "tank"})
			}, ErrConflict, "replace is running", nil},
		{"a member on a bigger disk", "it is grown", "btrfs resizes it to max", nil,
			func(s *Service) (types.PoolResult, error) {
				return s.GrowDevice(ctx, "tank-uuid", types.PoolDeviceRequest{DevID: 2})
			}, nil, "", []string{"btrfs filesystem resize 2:max /mnt/tank"}},
		{"a member already filling its disk", "it is grown", "it is refused", nil,
			func(s *Service) (types.PoolResult, error) {
				return s.GrowDevice(ctx, "tank-uuid", types.PoolDeviceRequest{DevID: 1})
			}, ErrConflict, "whole disk", nil},
		{"a member with read errors", "its errors are reset", "btrfs zeroes its counters", nil,
			func(s *Service) (types.PoolResult, error) {
				return s.ResetDeviceErrors(ctx, "tank-uuid", types.PoolDeviceRequest{DevID: 1})
			}, nil, "", []string{"btrfs device stats -z /dev/sdx"}},
		{"a running replace", "it is cancelled", "btrfs cancels it", nil,
			func(s *Service) (types.PoolResult, error) { return s.CancelReplace(ctx, "tank-uuid") },
			nil, "", []string{"btrfs replace cancel /mnt/tank"}},
		{"an unknown devid", "it is removed", "it is not found", func(w *devWorld) { w.show += four },
			func(s *Service) (types.PoolResult, error) {
				return s.RemoveDevice(ctx, "tank-uuid", types.PoolDeviceRequest{DevID: 9, Confirm: "tank"})
			}, ErrNotFound, "devid 9", nil},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			w := newDevWorld()
			if tc.setup != nil {
				tc.setup(w)
			}
			res, err := tc.do(w.svc())
			got := actions(w.ran)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) || !strings.Contains(err.Error(), tc.msg) || len(got) != 0 {
					t.Fatalf("err = %v, ran = %v; want %v %q and nothing run", err, got, tc.wantErr, tc.msg)
				}
				return
			}
			if err != nil || res.Error != "" || strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("err = %v res = %+v\nran:\n%s\nwant:\n%s", err, res, strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}
