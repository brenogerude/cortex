package pools

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"cortex/api/internal/types"
)

const tankDF = "Data, RAID5: total=10.00GiB, used=8.00GiB\nSystem, RAID1: total=32.00MiB, used=16.00KiB\nMetadata, RAID1: total=1.00GiB, used=500.00MiB\n"

// balWorld is the three-disk raid5 tank with a settable balance status.
func balWorld(status string) *devWorld {
	w := newDevWorld()
	w.balance = status
	return w
}

func TestBalance(t *testing.T) {
	testCases := []struct {
		given, when, then string
		status            string
		check             func(t *testing.T, b types.PoolBalance)
	}{
		{"an idle three-disk raid5", "the balance is read", "profiles and targets for 3 disks show", "No balance found on '/mnt/tank'\n", func(t *testing.T, b types.PoolBalance) {
			if b.Running || b.Devices != 3 || b.Data[0] != "raid5" || b.Metadata[0] != "raid1" {
				t.Fatalf("got %+v", b)
			}
			if !slices.Equal(b.DataTargets, []string{"raid1", "raid1c3", "raid5"}) || !slices.Equal(b.MetadataTargets, []string{"raid1", "raid1c3"}) {
				t.Fatalf("targets %v %v", b.DataTargets, b.MetadataTargets)
			}
		}},
		{"a paused balance", "the balance is read", "it is paused with progress", "Balance on '/mnt/tank' is paused\n4 out of about 8 chunks balanced (5 considered),  50% left\n", func(t *testing.T, b types.PoolBalance) {
			if !b.Running || !b.Paused || b.Done != 4 || b.Total != 8 || b.Left != 50 {
				t.Fatalf("got %+v", b)
			}
		}},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			b, err := balWorld(tc.status).svc().Balance(context.Background(), "tank-uuid")
			if err != nil {
				t.Fatal(err)
			}
			tc.check(t, b)
		})
	}
}

func TestBalanceActions(t *testing.T) {
	ctx := context.Background()
	idle := "No balance found on '/mnt/tank'\n"
	running := "Balance on '/mnt/tank' is running\n1 out of about 8 chunks balanced (2 considered),  88% left\n"
	paused := "Balance on '/mnt/tank' is paused\n"
	testCases := []struct {
		given, when, then string
		status            string
		setup             func(w *devWorld)
		do                func(s *Service) (types.PoolResult, error)
		wantErr           error
		msg               string
		want              []string
		warn              string
	}{
		{"an idle pool", "a compact runs without a typed name", "it repacks chunks up to the threshold", idle, nil,
			func(s *Service) (types.PoolResult, error) {
				return s.StartBalance(ctx, "tank-uuid", types.BalanceRequest{Kind: "compact", Usage: 20})
			}, nil, "", []string{"btrfs balance start --bg -dusage=20 -musage=20 /mnt/tank"}, "20%"},
		{"an idle pool", "a compact asks for 0 percent", "it is refused", idle, nil,
			func(s *Service) (types.PoolResult, error) {
				return s.StartBalance(ctx, "tank-uuid", types.BalanceRequest{Kind: "compact"})
			}, ErrInvalid, "1 to 100", nil, ""},
		{"an idle pool", "a full balance runs with the name", "every chunk is rewritten", idle, nil,
			func(s *Service) (types.PoolResult, error) {
				return s.StartBalance(ctx, "tank-uuid", types.BalanceRequest{Kind: "full", Confirm: "tank"})
			}, nil, "", []string{"btrfs balance start --bg --full-balance /mnt/tank"}, "hours"},
		{"an idle pool", "a full balance runs without the name", "it asks for the name", idle, nil,
			func(s *Service) (types.PoolResult, error) {
				return s.StartBalance(ctx, "tank-uuid", types.BalanceRequest{Kind: "full"})
			}, ErrInvalid, "confirm", nil, ""},
		{"a three-disk raid5", "data converts to raid1c3 and metadata to raid1c3", "both convert softly and redundancy goes up", idle, nil,
			func(s *Service) (types.PoolResult, error) {
				return s.StartBalance(ctx, "tank-uuid", types.BalanceRequest{Kind: "convert", Data: "raid1c3", Metadata: "raid1c3", Confirm: "tank"})
			}, nil, "", []string{"btrfs balance start --bg -dconvert=raid1c3,soft -mconvert=raid1c3,soft /mnt/tank"}, "Redundancy goes up"},
		{"a three-disk raid5", "data converts to single", "it is refused for the disk count", idle, nil,
			func(s *Service) (types.PoolResult, error) {
				return s.StartBalance(ctx, "tank-uuid", types.BalanceRequest{Kind: "convert", Data: "single", Confirm: "tank"})
			}, ErrInvalid, "cannot be single with 3 disks", nil, ""},
		{"a three-disk raid5", "data converts to raid6", "it is refused below 4 disks", idle, nil,
			func(s *Service) (types.PoolResult, error) {
				return s.StartBalance(ctx, "tank-uuid", types.BalanceRequest{Kind: "convert", Data: "raid6", Confirm: "tank"})
			}, ErrInvalid, "raid6", nil, ""},
		{"a raid5 pool", "it converts to its own profiles", "it is refused as a no-op", idle, nil,
			func(s *Service) (types.PoolResult, error) {
				return s.StartBalance(ctx, "tank-uuid", types.BalanceRequest{Kind: "convert", Data: "raid5", Metadata: "raid1", Confirm: "tank"})
			}, ErrConflict, "already uses", nil, ""},
		{"a raid1c3 pool", "metadata drops to raid1", "it warns that redundancy goes down", idle, func(w *devWorld) {
			w.df = "Data, RAID1C3: total=1GiB, used=1GiB\nMetadata, RAID1C3: total=1GiB, used=1MiB\n"
		}, func(s *Service) (types.PoolResult, error) {
			return s.StartBalance(ctx, "tank-uuid", types.BalanceRequest{Kind: "convert", Metadata: "raid1", DryRun: true})
		}, nil, "", nil, "Redundancy goes down: the pool survives 2 failed disk(s) now, 1 after"},
		{"a running balance", "another starts", "it is refused", running, nil,
			func(s *Service) (types.PoolResult, error) {
				return s.StartBalance(ctx, "tank-uuid", types.BalanceRequest{Kind: "compact", Usage: 10})
			}, ErrConflict, "already running", nil, ""},
		{"a running replace", "a balance starts", "it is refused", idle, func(w *devWorld) { w.replace = "10.0% done\n" },
			func(s *Service) (types.PoolResult, error) {
				return s.StartBalance(ctx, "tank-uuid", types.BalanceRequest{Kind: "compact", Usage: 10})
			}, ErrConflict, "replace", nil, ""},
		{"a running balance", "it is paused", "btrfs pauses it", running, nil,
			func(s *Service) (types.PoolResult, error) { return s.BalanceControl(ctx, "tank-uuid", "pause") },
			nil, "", []string{"btrfs balance pause /mnt/tank"}, ""},
		{"a paused balance", "it is resumed", "btrfs resumes it", paused, nil,
			func(s *Service) (types.PoolResult, error) { return s.BalanceControl(ctx, "tank-uuid", "resume") },
			nil, "", []string{"btrfs balance resume /mnt/tank"}, ""},
		{"a running balance", "it is resumed", "it is refused", running, nil,
			func(s *Service) (types.PoolResult, error) { return s.BalanceControl(ctx, "tank-uuid", "resume") },
			ErrConflict, "not paused", nil, ""},
		{"a paused balance", "it is cancelled", "btrfs cancels it", paused, nil,
			func(s *Service) (types.PoolResult, error) { return s.BalanceControl(ctx, "tank-uuid", "cancel") },
			nil, "", []string{"btrfs balance cancel /mnt/tank"}, ""},
		{"no balance", "it is cancelled", "it is refused", idle, nil,
			func(s *Service) (types.PoolResult, error) { return s.BalanceControl(ctx, "tank-uuid", "cancel") },
			ErrConflict, "no balance", nil, ""},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			w := balWorld(tc.status)
			if tc.setup != nil {
				tc.setup(w)
			}
			res, err := tc.do(w.svc())
			var got []string
			for _, c := range actions(w.ran) {
				if !strings.HasPrefix(c, "btrfs balance status") {
					got = append(got, c)
				}
			}
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) || !strings.Contains(err.Error(), tc.msg) || len(got) != 0 {
					t.Fatalf("err = %v ran = %v; want %v %q", err, got, tc.wantErr, tc.msg)
				}
				return
			}
			if err != nil || res.Error != "" || strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("err = %v res = %+v ran = %v want %v", err, res, got, tc.want)
			}
			if tc.warn != "" && !strings.Contains(strings.Join(res.Warnings, "\n"), tc.warn) {
				t.Fatalf("warnings %v lack %q", res.Warnings, tc.warn)
			}
		})
	}
}
