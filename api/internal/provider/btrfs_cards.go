// internal/provider/btrfs_cards.go
package provider

import (
	"context"
	"fmt"

	"cortex/api/internal/types"
	"cortex/api/lib/btrfs"
)

// collectScrub reports the last scrub of every mounted btrfs pool. One pool
// failing to report keeps the others; only "nothing readable" is an error.
func collectScrub(ctx context.Context) (any, error) {
	ctx = collectorCtx(ctx)
	mounts, err := btrfs.Mounts()
	if err != nil {
		return types.ScrubData{Scrubs: []types.ScrubStatus{}}, fmt.Errorf("scrub: %w", err)
	}
	out := make([]types.ScrubStatus, 0, len(mounts))
	var lastErr error
	for _, m := range mounts {
		s, err := btrfs.ScrubStatus(ctx, m)
		if err != nil {
			lastErr = err
			continue
		}
		out = append(out, types.ScrubStatus{
			Mount: s.Mount, Running: s.Running, LastStart: s.LastStart, DurationSec: s.DurationSec,
			ErrorsFound: s.ErrorsFound, ErrorsCorrected: s.ErrorsCorrected,
			Status: s.Status, BytesScrubbed: s.BytesScrubbed,
		})
	}
	if len(out) == 0 && lastErr != nil {
		return types.ScrubData{Scrubs: out}, fmt.Errorf("scrub: %w", lastErr)
	}
	return types.ScrubData{Scrubs: out}, nil
}

// collectSnapshots lists read-only snapshot subvolumes across every mounted
// btrfs pool, paths qualified by their pool mount.
func collectSnapshots(ctx context.Context) (any, error) {
	ctx = collectorCtx(ctx)
	mounts, err := btrfs.Mounts()
	if err != nil {
		return types.SnapshotsData{Snapshots: []types.Snapshot{}}, fmt.Errorf("snapshots: %w", err)
	}
	out := []types.Snapshot{}
	var lastErr error
	ok := 0
	for _, m := range mounts {
		snaps, err := btrfs.Snapshots(ctx, m)
		if err != nil {
			lastErr = err
			continue
		}
		ok++
		for _, s := range snaps {
			out = append(out, types.Snapshot{ID: s.ID, Gen: s.Gen, Path: s.Path})
		}
	}
	if ok == 0 && lastErr != nil {
		return types.SnapshotsData{Snapshots: out}, fmt.Errorf("snapshots: %w", lastErr)
	}
	return types.SnapshotsData{Count: len(out), Snapshots: out}, nil
}

// CollectSnapshots runs the snapshots card collector once (for a refresh after an action).
func CollectSnapshots(ctx context.Context) (any, error) { return collectSnapshots(ctx) }

// CollectScrub runs the scrub card collector once (for a refresh after an action).
func CollectScrub(ctx context.Context) (any, error) { return collectScrub(ctx) }
