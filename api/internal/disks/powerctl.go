// internal/disks/powerctl.go - manual spin-down and wake. Spin-down is ATA
// STANDBY IMMEDIATE (hdparm -y): the platters stop, the disk stays attached and
// the next access spins it up again, so nothing is lost and no rescan is
// needed. A disk that is a member of a mounted pool is never stopped under
// it: the pool is unmounted first, and only after the user typed its name.
package disks

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"time"

	"cortex/api/internal/types"
)

// Power actions.
const (
	ActionStandby = "standby"
	ActionWake    = "wake"
)

// ErrPoolHeld means a target disk is in a mounted pool and the request did not
// carry the confirmation to unmount it.
var ErrPoolHeld = errors.New("disk is a member of a mounted pool")

// PoolGuard is the pools subsystem as the power actions need it. Holding fails
// closed: when it errors, nothing is spun down.
type PoolGuard struct {
	Holding func(ctx context.Context, devs []string) ([]types.PoolHold, error)
	Unmount func(ctx context.Context, uuid, confirm string) error
}

// SetPoolGuard wires the pool checks. Without it, spin-down is refused.
func (s *Service) SetPoolGuard(g PoolGuard) { s.guard = g }

// runSync flushes dirty pages before a spin-down so the flush does not wake
// the disk straight back up. Package var so tests stub it.
var runSync = func(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return exec.CommandContext(ctx, "sync").Run()
}

// wakeRead spins a disk up with a short read burst. Package var for tests.
var wakeRead = func(dev string) error { return readBurst(dev, 2*time.Second) }

// Power runs a power action on the given disks.
func (s *Service) Power(ctx context.Context, ids []string, r types.DiskPowerRequest) (types.DiskPowerResult, error) {
	s.ensureObserved()
	res := types.DiskPowerResult{Action: r.Action, DryRun: r.DryRun, Disks: []types.DiskPowerStep{}, Pools: []types.PoolHold{}, Unmounted: []string{}}
	if r.Action != ActionStandby && r.Action != ActionWake {
		return res, invalid("action must be %q or %q", ActionStandby, ActionWake)
	}
	if len(ids) == 0 {
		return res, invalid("no disks to act on")
	}
	view := s.decorate(s.reg.View())
	byID := map[string]types.DiskEntry{}
	for _, d := range view.Disks {
		byID[d.ID] = d
	}
	var devs []string
	for _, id := range ids {
		d, ok := byID[id]
		switch {
		case !ok:
			return res, ErrNotFound
		case !d.Present:
			return res, ErrNotPresent
		case !d.Power.Supported:
			return res, invalid("%s is not a spinning disk, so it cannot be spun down or up", d.Alias)
		}
		res.Disks = append(res.Disks, types.DiskPowerStep{ID: id, Alias: d.Alias, Device: d.Device})
		devs = append(devs, d.Device)
	}

	if r.Action == ActionStandby {
		if s.guard.Holding == nil {
			return res, errors.New("pool check unavailable")
		}
		holds, err := s.guard.Holding(ctx, devs)
		if err != nil {
			return res, fmt.Errorf("pool check: %w", err)
		}
		res.Pools = holds
		names := make([]string, 0, len(holds))
		for _, h := range holds {
			if h.Mount == "/" {
				return res, invalid("%s carries the system filesystem and cannot be spun down", strings.Join(devs, ", "))
			}
			names = append(names, h.Name)
		}
		res.Confirm = strings.Join(names, ", ")
	}
	if r.DryRun {
		return res, nil
	}
	if len(res.Pools) > 0 && r.Confirm != res.Confirm {
		return res, ErrPoolHeld
	}

	for _, h := range res.Pools {
		log.Printf("disks: power %s: unmount pool %s (%s) first", r.Action, h.Name, h.Mount)
		if err := s.guard.Unmount(ctx, h.UUID, h.Name); err != nil {
			res.Error = fmt.Sprintf("could not unmount pool %s: %v; no disk was spun down", h.Name, err)
			log.Printf("disks: power: %s", res.Error)
			return res, nil
		}
		res.Unmounted = append(res.Unmounted, h.Mount)
	}
	if r.Action == ActionStandby {
		if err := runSync(ctx); err != nil {
			log.Printf("disks: power: sync: %v", err)
		}
	}
	failed := 0
	for i := range res.Disks {
		st := &res.Disks[i]
		var err error
		if r.Action == ActionStandby {
			var out []byte
			out, err = runHdparm(ctx, "-y", st.Device)
			if err != nil {
				err = errors.New(hdparmError(out, err))
			}
		} else {
			dev, wake := st.Device, wakeRead
			go func() {
				if err := wake(dev); err != nil {
					log.Printf("disks: wake %s: %v", dev, err)
				}
			}()
		}
		log.Printf("disks: power %s %s (%s): err=%v", r.Action, st.Device, st.Alias, err)
		if err != nil {
			st.Error = err.Error()
			failed++
			continue
		}
		st.Done = true
	}
	if failed > 0 {
		res.Error = fmt.Sprintf("%d of %d disk(s) failed", failed, len(res.Disks))
	}
	// Show the new state now rather than on the next tick.
	if v, err := s.Collect(ctx); err == nil && s.publish != nil {
		s.publish(v.(types.DisksData))
	}
	return res, nil
}

// PowerBays runs a power action on every disk currently in a bay.
func (s *Service) PowerBays(ctx context.Context, r types.DiskPowerRequest) (types.DiskPowerResult, error) {
	s.ensureObserved()
	var ids []string
	for _, b := range s.reg.View().Bays {
		if b.DiskID != "" {
			ids = append(ids, b.DiskID)
		}
	}
	if len(ids) == 0 {
		return types.DiskPowerResult{Action: r.Action, Disks: []types.DiskPowerStep{}, Pools: []types.PoolHold{}, Unmounted: []string{}},
			invalid("no bay holds a disk right now")
	}
	return s.Power(ctx, ids, r)
}
