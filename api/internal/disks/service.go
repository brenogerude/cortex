// internal/disks/service.go - ties discovery, the registry and its durable copy
// together, and runs the hardware actions: locate (a bounded read burst so the
// bay's activity LED blinks) and the power policy (hdparm, see power.go).
// Nothing here writes disk data.
package disks

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math/rand"
	"os"
	"sync"
	"time"

	"cortex/api/internal/persist"
	"cortex/api/internal/types"
)

const dataset = "disk-registry"

// LocateDuration is how long a locate read burst runs.
const LocateDuration = 15 * time.Second

// ErrBusy means a locate is already running for that disk.
var ErrBusy = errors.New("locate already running")

// Service is the disks card provider and the registry's write path.
type Service struct {
	reg      *Registry
	ps       *persist.Store // nil in tests: nothing persisted
	publish  func(types.DisksData)
	discover func(context.Context) ([]Live, error)
	power    *powerApplier
	bridges  *bridgeApplier
	bootDone bool // the boot argument was brought in step since start
	guard    PoolGuard
	now      func() time.Time
	kernel   KernelLog // nil: no kernel log shown
	timeouts timeoutApplier

	locMu    sync.Mutex
	locating map[string]bool
}

// NewService loads the persisted registry (if any). publish pushes a fresh view
// to the store after an edit, so the UI updates without waiting for a tick.
func NewService(ps *persist.Store, publish func(types.DisksData)) *Service {
	s := &Service{reg: New(), ps: ps, publish: publish, discover: Discover, locating: map[string]bool{},
		power: newPowerApplier(), bridges: newBridgeApplier(""), now: time.Now}
	if ps != nil {
		if sm, ok, err := ps.ReadState(dataset); err == nil && ok {
			var snap snapshot
			if json.Unmarshal(sm.Data, &snap) == nil {
				s.reg.load(snap)
			}
		} else if err != nil {
			log.Printf("disks: load registry: %v", err)
		}
	}
	return s
}

// ID makes Service a card provider.
func (s *Service) ID() types.CardId { return types.CardDisks }

// Collect discovers attached disks, records them and returns the joined view.
func (s *Service) Collect(ctx context.Context) (any, error) {
	live, err := s.discover(ctx)
	if err != nil {
		return s.decorate(s.reg.View()), err
	}
	view, changed := s.reg.Observe(live, s.now())
	if changed {
		s.save()
	}
	s.power.sync(ctx, s.reg.powerTargets(), s.now())
	s.timeouts.sync(view.Disks)
	// The bridge modes are put back on every pass: the boot argument once per
	// start (and on each change), the live quirk and idle re-attaches always.
	s.bridges.sync(s.reg.BridgeModes(), live, !s.bootDone, s.now())
	s.bootDone = true
	return s.decorate(view), nil
}

// SetBootBackupDir is where a boot file is copied before Cortex changes it.
func (s *Service) SetBootBackupDir(dir string) { s.bridges.backupDir = dir }

// SetBridgeMode chooses a USB bridge model's mode and applies it now.
func (s *Service) SetBridgeMode(id, mode string) (types.DisksData, error) {
	s.ensureObserved()
	if err := s.reg.SetBridgeMode(id, mode); err != nil {
		return s.decorate(s.reg.View()), err
	}
	log.Printf("disks: bridge %s set to %s", id, mode)
	s.bridges.sync(s.reg.BridgeModes(), s.reg.Live(), true, s.now())
	return s.commit(s.reg.View(), nil)
}

// KernelLog is the source of the page's kernel events (kernlog.Service).
type KernelLog interface {
	View() types.KernelLog
	MarkSeen() error
	Expect(device, port, reason string, window time.Duration)
}

// MarkKernelSeen marks every kernel event so far as seen (they no longer
// flag a disk) and publishes the new view.
func (s *Service) MarkKernelSeen() (types.DisksData, error) {
	if s.kernel == nil {
		return s.decorate(s.reg.View()), invalid("the kernel log is not followed on this machine")
	}
	if err := s.kernel.MarkSeen(); err != nil {
		return s.decorate(s.reg.View()), err
	}
	v := s.decorate(s.reg.View())
	if s.publish != nil {
		s.publish(v)
	}
	return v, nil
}

// SetKernelLog shows the kernel's storage events on the page.
func (s *Service) SetKernelLog(k KernelLog) {
	s.kernel = k
	// The cache flush that fails and the USB reset of a disk Cortex
	// re-attaches on purpose are not faults.
	s.bridges.onDetach = func(kernel, port string) {
		k.Expect(kernel, port, "Cortex re-attached this disk to switch its USB driver", 30*time.Second)
	}
}

// Republish pushes the current view again without a discovery pass (the
// kernel just logged something new).
func (s *Service) Republish() {
	if s.publish != nil {
		s.publish(s.decorate(s.reg.View()))
	}
}

// DiskOf names the attached disk a kernel name belongs to (ID and alias),
// as of the last discovery.
func (s *Service) DiskOf(kernel string) (id, alias string) {
	for _, d := range s.reg.View().Disks {
		if d.Present && d.Device == "/dev/"+kernel {
			return d.ID, d.Alias
		}
	}
	return "", ""
}

// decorate fills each attached disk's power status from the applier.
func (s *Service) decorate(v types.DisksData) types.DisksData {
	v.Kernel = types.KernelLog{Events: []types.KernelEvent{}, LastBoot: types.LastBoot{Crash: []types.KernelEvent{}}}
	if s.kernel != nil {
		v.Kernel = s.kernel.View()
	}
	s.timeouts.decorate(v.Disks)
	v.Bridges = s.bridges.view(s.reg.BridgeModes(), s.reg.Live(), v.Disks)
	for i := range v.Disks {
		p := &v.Disks[i].Power
		if !p.Supported {
			continue
		}
		if st, ok := s.power.get(v.Disks[i].ID); ok {
			p.Applied, p.Error = st.applied, st.err
			p.AppliedAt = st.at.UTC().Format(time.RFC3339)
		}
	}
	return v
}

// ensureObserved runs one discovery if none has run since start. After a
// restart the card is warm from disk but the registry has not seen the
// hardware yet, and edits that depend on it (bays, locate) would wrongly
// report the disk as detached until the first worker tick.
func (s *Service) ensureObserved() {
	if !s.reg.Observed() {
		_, _ = s.Collect(context.Background())
	}
}

// Update applies a user edit, persists it and publishes the new view.
func (s *Service) Update(id string, p Patch) (types.DisksData, error) {
	s.ensureObserved()
	return s.commit(s.reg.Update(id, p))
}

// RenameBay relabels a bay.
func (s *Service) RenameBay(no int, label string) (types.DisksData, error) {
	return s.commit(s.reg.RenameBay(no, label))
}

// Forget drops a detached disk from the registry.
func (s *Service) Forget(id string) (types.DisksData, error) {
	s.ensureObserved()
	return s.commit(s.reg.Forget(id))
}

func (s *Service) commit(v types.DisksData, err error) (types.DisksData, error) {
	if err != nil {
		return v, err
	}
	// A policy edit takes effect now, not on the next tick.
	s.power.sync(context.Background(), s.reg.powerTargets(), s.now())
	s.timeouts.sync(v.Disks)
	v = s.decorate(v)
	s.save()
	if s.publish != nil {
		s.publish(v)
	}
	return v, nil
}

func (s *Service) save() {
	if s.ps == nil {
		return
	}
	if err := s.ps.WriteState(dataset, time.Now(), s.reg.Snapshot()); err != nil {
		log.Printf("disks: save registry: %v", err)
	}
}

// Locate starts a read-only burst on the disk so its activity LED flickers.
// It returns at once; the burst stops after LocateDuration.
func (s *Service) Locate(id string) error {
	s.ensureObserved()
	dev, err := s.reg.Device(id)
	if err != nil {
		return err
	}
	s.locMu.Lock()
	if s.locating[id] {
		s.locMu.Unlock()
		return ErrBusy
	}
	s.locating[id] = true
	s.locMu.Unlock()

	go func() {
		defer func() {
			s.locMu.Lock()
			delete(s.locating, id)
			s.locMu.Unlock()
		}()
		if err := readBurst(dev, LocateDuration); err != nil {
			log.Printf("disks: locate %s: %v", dev, err)
		}
	}()
	return nil
}

// readBurst reads the raw device for d. Reads start at a random offset so the
// page cache is unlikely to already hold them (cached reads never reach the
// disk, and the LED would stay dark). O_RDONLY: the device is never written.
func readBurst(dev string, d time.Duration) error {
	f, err := os.OpenFile(dev, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil || size <= 0 {
		return err
	}
	const chunk = 1 << 20
	buf := make([]byte, chunk)
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		off := rand.Int63n(max(size-chunk, 1)) &^ (chunk - 1)
		if _, err := f.ReadAt(buf, off); err != nil && !errors.Is(err, io.EOF) {
			return err
		}
	}
	return nil
}

// Peek is the disk view of a process that does not own this host's disks (a
// storage daemon beside the master): the registry the owner saved, joined
// with a light discovery (see discoverLight). It saves, powers and
// re-attaches nothing.
func Peek(ctx context.Context, ps *persist.Store) types.DisksData {
	reg := New()
	if ps != nil {
		if sm, ok, err := ps.ReadState(dataset); err == nil && ok {
			var snap snapshot
			if json.Unmarshal(sm.Data, &snap) == nil {
				reg.load(snap)
			}
		}
	}
	live, err := discoverLight(ctx)
	if err != nil {
		return reg.View()
	}
	view, _ := reg.Observe(live, time.Now())
	return view
}
