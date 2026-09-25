// internal/disks/health.go - SMART for discovery, rate-limited. The disks card
// ticks every 15 s; smartctl goes through sudo and talks to every drive, so a
// report is reused for smartTTL before the drive is asked again.
package disks

import (
	"context"
	"errors"
	"sync"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/smart"
)

const smartTTL = 60 * time.Second

type smartEntry struct {
	at  time.Time
	rep smart.Report
	err error
}

// smartCache keys by device path plus serial, so a kernel rename to a
// different disk never serves the old disk's report.
type smartCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	read    func(context.Context, string) (smart.Report, error)
	now     func() time.Time
	entries map[string]smartEntry
}

func newSmartCache(ttl time.Duration, read func(context.Context, string) (smart.Report, error)) *smartCache {
	return &smartCache{ttl: ttl, read: read, now: time.Now, entries: map[string]smartEntry{}}
}

// errAsleep means the disk is spun down and has never been read since start.
var errAsleep = errors.New("disk is spun down")

// get returns the cached report or reads a fresh one. A sleeping disk is never
// read (smartctl would spin it up): its last report is served as is, however
// old, so a spindown policy can actually let the disk sleep.
func (c *smartCache) get(ctx context.Context, dev, serial string, sleeping bool) (smart.Report, time.Time, error) {
	key := dev + "|" + serial
	c.mu.Lock()
	e, ok := c.entries[key]
	c.mu.Unlock()
	if ok && (sleeping || c.now().Sub(e.at) < c.ttl) {
		return e.rep, e.at, e.err
	}
	if sleeping {
		return smart.Report{}, c.now(), errAsleep
	}
	rep, err := c.read(ctx, dev)
	e = smartEntry{at: c.now(), rep: rep, err: err}
	c.mu.Lock()
	c.entries[key] = e
	c.mu.Unlock()
	return e.rep, e.at, e.err
}

// has reports whether a report for the disk is cached, however old.
func (c *smartCache) has(dev, serial string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.entries[dev+"|"+serial]
	return ok
}

// healthFrom turns a SMART report (or the failure to get one) into the card's
// health summary.
func healthFrom(r smart.Report, err error, at time.Time) types.DiskHealth {
	h := types.DiskHealth{Status: "UNKNOWN", CheckedAt: at.UTC().Format(time.RFC3339)}
	if errors.Is(err, errAsleep) {
		h.Error = "disk is spun down; SMART is read when it next wakes"
		return h
	}
	if err != nil {
		h.Error = "smartctl could not read this device (no SMART pass-through, or no medium)"
		return h
	}
	switch {
	case r.Healthy == nil:
	case *r.Healthy:
		h.Status = "PASSED"
	default:
		h.Status = "FAILED"
	}
	h.TempC, h.PowerOnHours = r.TempC, r.PowerOnHours
	h.Reallocated, h.Pending, h.MediaErrors = r.Reallocated, r.Pending, r.MediaErrors
	h.CrcErrors, h.CrcTracked = r.CRCErrors, r.HasCRC
	if r.Protocol == "NVMe" {
		h.Reallocated = 0 // the parser mirrors media errors there; show them once
	}
	h.PercentUsed, h.AvailableSpare = r.PercentUsed, r.SpareAvail
	h.Firmware, h.RotationRPM = r.Firmware, r.RotationRPM
	return h
}

// applySmartLink fills the inner disk link (SATA version/speed) that only
// smartctl can see, including through a USB bridge.
func applySmartLink(l *types.DiskLink, r smart.Report) {
	if r.SataVersion != "" {
		l.Interface = r.SataVersion
		l.IfSpeed = r.SataSpeedCur
		l.IfMaxSpeed = r.SataSpeedMax
	}
	if l.Transport == "SATA" && r.SataVersion != "" {
		l.Standard = r.SataVersion
		l.Speed = r.SataSpeedCur
		l.MaxSpeed = r.SataSpeedMax
	}
}
