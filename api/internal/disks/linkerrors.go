// internal/disks/linkerrors.go - SATA link health from SMART attr 199
// (UDMA_CRC_Error_Count). The drive counts every transfer that arrived
// corrupted over the cable, connector or bay between it and the controller
// (here the USB bridge). The counter never resets, so it is judged against a
// baseline Cortex keeps: the count when the disk was first seen, or when the
// user marked the link as fixed. A rise means the link is corrupting data
// now: writes fail, and the bridge may drop the disk off the bus.
package disks

import "cortex/api/internal/types"

// observeCRC folds one reading into the record. It reports whether the
// persisted record changed (a new baseline, a new count).
func observeCRC(rec *record, h types.DiskHealth, ts string) bool {
	if !h.CrcTracked || h.Error != "" {
		return false // no fresh reading (asleep, unreadable, or no attr 199)
	}
	c := h.CrcErrors
	if rec.CrcBaseAt == "" {
		rec.CrcBase, rec.CrcBaseAt, rec.CrcLast = c, ts, c
		return true
	}
	if c == rec.CrcLast {
		return false
	}
	if c > rec.CrcLast {
		rec.CrcRiseAt = ts
	}
	if c < rec.CrcBase { // a different counter (drive swapped under the same identity, or reset by firmware)
		rec.CrcBase, rec.CrcBaseAt, rec.CrcRiseAt = c, ts, ""
	}
	rec.CrcLast = c
	return true
}

// resetCRC makes the last reading the new baseline.
func resetCRC(rec *record, ts string) {
	if rec.CrcBaseAt == "" {
		return
	}
	rec.CrcBase, rec.CrcBaseAt, rec.CrcRiseAt = rec.CrcLast, ts, ""
}

// linkErrorsOf is the card view of a record's link errors.
func linkErrorsOf(rec *record, h types.DiskHealth) types.DiskLinkErrors {
	if rec.CrcBaseAt == "" {
		return types.DiskLinkErrors{Tracked: h.CrcTracked, Count: h.CrcErrors}
	}
	return types.DiskLinkErrors{
		Tracked: true, Count: rec.CrcLast, Base: rec.CrcBase, BaseAt: rec.CrcBaseAt,
		Since: rec.CrcLast - rec.CrcBase, LastRiseAt: rec.CrcRiseAt,
	}
}
