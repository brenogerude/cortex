// internal/pools/balance.go - balance control on a mounted pool: read the
// state and profiles, start a compact, full or converting balance, and pause,
// resume or cancel it. Every start runs in the kernel's background (--bg).
package pools

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"cortex/api/internal/types"
	"cortex/api/lib/btrfs"
)

// targets are the profiles of all offered for n disks.
func targets(all []string, n int) []string {
	out := []string{}
	for _, p := range all {
		if n >= btrfs.ProfileMinDevices(p) && (btrfs.ProfileMaxDevices(p) == 0 || n <= btrfs.ProfileMaxDevices(p)) {
			out = append(out, p)
		}
	}
	return out
}

// Balance reads a mounted pool's balance state and profiles.
func (s *Service) Balance(ctx context.Context, uuid string) (types.PoolBalance, error) {
	out := types.PoolBalance{Left: -1, Data: []string{}, Metadata: []string{}, System: []string{}, DataTargets: []string{}, MetadataTargets: []string{}}
	fs, err := s.mountedPool(ctx, uuid)
	if err != nil {
		return out, err
	}
	out.Mount, out.Devices = fs.Mount, len(fs.Devices)
	if text, err := s.d.Run(ctx, btrfs.BalanceStatusArgv(fs.Mount)); err == nil || text != "" {
		st := btrfs.ParseBalanceStatus(text)
		out.Running, out.Paused, out.Done, out.Total, out.Left, out.Detail = st.Running, st.Paused, st.Done, st.Total, st.Left, st.Detail
	}
	text, err := s.d.Run(ctx, btrfs.FilesystemDFArgv(fs.Mount))
	if err != nil {
		return out, fmt.Errorf("read profiles of %s: %w", Name(fs), err)
	}
	p := btrfs.ParseDF(text)
	if p.Data != nil {
		out.Data = p.Data
	}
	if p.Metadata != nil {
		out.Metadata = p.Metadata
	}
	if p.System != nil {
		out.System = p.System
	}
	out.DataTargets = targets(btrfs.DataProfiles, out.Devices)
	out.MetadataTargets = targets(btrfs.MetadataProfiles, out.Devices)
	return out, nil
}

// least is the fewest failed disks the given profiles survive together.
func least(ps []string) int {
	n := 99
	for _, p := range ps {
		n = min(n, btrfs.Survives(p))
	}
	if n == 99 {
		return 0
	}
	return n
}

// StartBalance plans and starts a balance. A compact runs without a typed
// confirmation (it only repacks); full and convert need the pool name.
func (s *Service) StartBalance(ctx context.Context, uuid string, r types.BalanceRequest) (types.PoolResult, error) {
	res := types.PoolResult{DryRun: r.DryRun, Steps: []types.PoolStep{}, Warnings: []string{}}
	fs, err := s.mountedPool(ctx, uuid)
	if err != nil {
		return res, err
	}
	res.Confirm = Name(fs)
	b, err := s.Balance(ctx, uuid)
	if err != nil {
		return res, err
	}
	if b.Running {
		return res, fmt.Errorf("%w: a balance is already %s on %s", ErrConflict, map[bool]string{true: "paused", false: "running"}[b.Paused], Name(fs))
	}
	devs, err := s.Devices(ctx, uuid)
	if err != nil {
		return res, err
	}
	if devs.Replace.Running {
		return res, fmt.Errorf("%w: a disk replace is running on %s", ErrConflict, Name(fs))
	}
	for _, d := range devs.Devices {
		if d.Removing {
			return res, fmt.Errorf("%w: a disk is being removed from %s", ErrConflict, Name(fs))
		}
	}
	needConfirm := true
	switch r.Kind {
	case "compact":
		if r.Usage < 1 || r.Usage > 100 {
			return res, fmt.Errorf("%w: usage must be 1 to 100 percent", ErrInvalid)
		}
		needConfirm = false
		res.Warnings = append(res.Warnings, fmt.Sprintf("Chunks at most %d%% full are repacked, so their free space goes back to the pool. Low percentages finish in minutes.", r.Usage))
		res.Steps = append(res.Steps, types.PoolStep{Argv: btrfs.BalanceUsageArgv(fs.Mount, r.Usage), Note: fmt.Sprintf("repack chunks up to %d%% full in the background", r.Usage)})
	case "full":
		res.Warnings = append(res.Warnings, "Every chunk is rewritten and spread over all disks. Expect hours of heavy I/O; the pool stays usable but slow.")
		res.Steps = append(res.Steps, types.PoolStep{Argv: btrfs.BalanceFullArgv(fs.Mount), Note: "rewrite every chunk in the background, keeping the profiles"})
	case "convert":
		if r.Data == "" && r.Metadata == "" {
			return res, fmt.Errorf("%w: pick a new data or metadata profile", ErrInvalid)
		}
		if r.Data != "" && !slices.Contains(b.DataTargets, r.Data) {
			return res, fmt.Errorf("%w: data cannot be %s with %d disks (offered: %s)", ErrInvalid, r.Data, b.Devices, strings.Join(b.DataTargets, ", "))
		}
		if r.Metadata != "" && !slices.Contains(b.MetadataTargets, r.Metadata) {
			return res, fmt.Errorf("%w: metadata cannot be %s with %d disks (offered: %s)", ErrInvalid, r.Metadata, b.Devices, strings.Join(b.MetadataTargets, ", "))
		}
		same := func(cur []string, to string) bool { return to == "" || (len(cur) == 1 && cur[0] == to) }
		if same(b.Data, r.Data) && same(b.Metadata, r.Metadata) {
			return res, fmt.Errorf("%w: the pool already uses those profiles", ErrConflict)
		}
		newData, newMeta := b.Data, b.Metadata
		if r.Data != "" {
			newData = []string{r.Data}
		}
		if r.Metadata != "" {
			newMeta = []string{r.Metadata}
		}
		before, after := min(least(b.Data), least(b.Metadata)), min(least(newData), least(newMeta))
		res.Warnings = append(res.Warnings, "Converting rewrites every affected chunk. Expect many hours to days of heavy I/O; the pool stays usable but slow. Have a current backup and keep the server on a UPS.")
		switch {
		case after < before:
			res.Warnings = append(res.Warnings, fmt.Sprintf("Redundancy goes down: the pool survives %d failed disk(s) now, %d after the convert.", before, after))
		case after > before:
			res.Warnings = append(res.Warnings, fmt.Sprintf("Redundancy goes up: from %d to %d failed disk(s), at the cost of usable space.", before, after))
		}
		if r.Data == "raid5" || r.Data == "raid6" {
			res.Warnings = append(res.Warnings, writeHole)
		}
		if btrfs.Survives(r.Metadata) < btrfs.Survives(r.Data) && r.Metadata != "" && r.Data != "" {
			res.Warnings = append(res.Warnings, "Metadata survives fewer failed disks than data: losing metadata loses the pool. Match or exceed the data's redundancy.")
		}
		var parts []string
		if r.Data != "" {
			parts = append(parts, "data to "+r.Data)
		}
		if r.Metadata != "" {
			parts = append(parts, "metadata to "+r.Metadata)
		}
		res.Steps = append(res.Steps, types.PoolStep{Argv: btrfs.BalanceConvertArgv(fs.Mount, r.Data, r.Metadata), Note: "convert " + strings.Join(parts, " and ") + " in the background"})
	default:
		return res, fmt.Errorf("%w: kind must be compact, full or convert", ErrInvalid)
	}
	if r.DryRun {
		return res, nil
	}
	if needConfirm && r.Confirm != res.Confirm {
		return res, fmt.Errorf("%w: type the pool name %q to confirm", ErrInvalid, res.Confirm)
	}
	return s.execute(ctx, r.Kind+" balance on "+Name(fs), res, nil)
}

// BalanceControl pauses, resumes or cancels the pool's balance.
func (s *Service) BalanceControl(ctx context.Context, uuid, action string) (types.PoolResult, error) {
	none := types.PoolResult{Steps: []types.PoolStep{}}
	fs, err := s.mountedPool(ctx, uuid)
	if err != nil {
		return none, err
	}
	b, err := s.Balance(ctx, uuid)
	if err != nil {
		return none, err
	}
	var argv []string
	switch {
	case !b.Running:
		return none, fmt.Errorf("%w: no balance on %s", ErrConflict, Name(fs))
	case action == "pause" && b.Paused:
		return none, fmt.Errorf("%w: the balance is already paused", ErrConflict)
	case action == "resume" && !b.Paused:
		return none, fmt.Errorf("%w: the balance is not paused", ErrConflict)
	case action == "pause":
		argv = btrfs.BalancePauseArgv(fs.Mount)
	case action == "resume":
		argv = btrfs.BalanceResumeArgv(fs.Mount)
	case action == "cancel":
		argv = btrfs.BalanceCancelArgv(fs.Mount)
	default:
		return none, fmt.Errorf("%w: action must be pause, resume or cancel", ErrInvalid)
	}
	return s.runOne(ctx, action+" balance on "+Name(fs), types.PoolStep{Argv: argv, Note: action + " the balance"})
}
