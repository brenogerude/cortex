// internal/backup/schedule.go - when a job runs on its own. Pure.
//
// A job remembers a reference time: the slot of its last scheduled run, or
// the moment its schedule was set. The next run is the first slot after
// that reference; a biweekly job that has run skips a week. A server that was
// off over a slot runs the job once when it is back, never once per missed
// slot.
package backup

import (
	"time"

	"cortex/api/internal/types"
)

// Frequencies a schedule can have.
var frequencies = map[string]bool{"manual": true, "weekly": true, "biweekly": true, "monthly": true}

// nextSlot is the first slot strictly after ref. afterRun marks ref as the
// slot of a run (a biweekly job then waits two weeks, not one). The zero
// time means no slot (manual).
func nextSlot(sc types.BackupSchedule, ref time.Time, afterRun bool, loc *time.Location) time.Time {
	r := ref.In(loc)
	at := func(y int, m time.Month, d int) time.Time {
		return time.Date(y, m, d, sc.Hour, sc.Minute, 0, 0, loc)
	}
	switch sc.Frequency {
	case "weekly", "biweekly":
		if sc.Frequency == "biweekly" && afterRun {
			r = r.AddDate(0, 0, 7)
		}
		c := at(r.Year(), r.Month(), r.Day())
		for i := 0; i < 8 && (int(c.Weekday()) != sc.Weekday || !c.After(r)); i++ {
			c = c.AddDate(0, 0, 1)
			c = at(c.Year(), c.Month(), c.Day()) // keep the hour across DST
		}
		return c
	case "monthly":
		c := at(r.Year(), r.Month(), sc.Day)
		if !c.After(r) {
			c = at(r.Year(), r.Month()+1, sc.Day)
		}
		return c
	}
	return time.Time{}
}

// lastDueSlot is the newest slot at or before now, starting from next (which
// is due). A server that was off over several slots runs once, and the
// reference moves to the newest of them.
func lastDueSlot(sc types.BackupSchedule, next, now time.Time, loc *time.Location) time.Time {
	for i := 0; i < 1000; i++ {
		n := nextSlot(sc, next, true, loc)
		if n.IsZero() || n.After(now) {
			break
		}
		next = n
	}
	return next
}
