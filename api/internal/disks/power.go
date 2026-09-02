// internal/disks/power.go - per-disk power policy. A 24/7 disk keeps
// spinning (no standby timer, APM at its no-spindown maximum); a backup disk
// may spin down after a chosen idle time. The policy is applied with hdparm on
// every rotational disk when it appears, when its policy changes, and again
// periodically, because a bridge reset or power cycle drops the settings.
// Nothing here reads or writes disk data: hdparm -B/-S/-C are ATA power
// commands only.
package disks

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"cortex/api/lib/sudo"
)

// Power policies.
const (
	PolicyAlwaysOn = "always-on"
	PolicySpindown = "spindown"
	// PolicyManual (bypass) sends no power command at all: for a disk or USB
	// bridge that rejects hdparm, or one whose power is handled elsewhere.
	PolicyManual = "manual"
)

// noPassThrough is the status of a disk whose bridge rejected the power
// command. It is not retried: such a bridge never starts accepting it.
const noPassThrough = "the disk or its USB bridge rejected the power command (no ATA pass-through)"

// DefaultIdleMin is the spindown idle time when none was chosen.
const DefaultIdleMin = 20

// idleChoices are the idle times hdparm -S can express exactly.
var idleChoices = []int{10, 20, 30, 60, 120}

// Re-apply intervals. An always-on disk is spinning anyway, so re-asserting is
// free; a spindown disk is only re-applied when its policy or node changes,
// because the command itself may wake it. A failed apply retries slowly, and
// one the bridge rejected (no ATA pass-through) is not retried until the
// policy or the node changes.
const (
	reassertEvery = time.Hour
	retryEvery    = 10 * time.Minute
	hdparmTimeout = 10 * time.Second
)

// ValidIdle reports whether m is one of the offered idle times.
func ValidIdle(m int) bool {
	for _, c := range idleChoices {
		if c == m {
			return true
		}
	}
	return false
}

// standbyCode encodes minutes for hdparm -S: 1-240 count 5 s units (up to
// 20 min), 241-251 count 30 min units.
func standbyCode(min int) int {
	if min <= 20 {
		return min * 12
	}
	return 240 + min/30
}

// HdparmArgs is the hdparm argv (after "hdparm") for a policy. Always-on: APM
// 254 (max performance, the drive never spins itself down) and standby timer
// off. Spindown: APM 127 (the highest level that permits spin-down) and the
// standby timer at the chosen idle time.
func HdparmArgs(policy string, idleMin int, dev string) []string {
	if policy == PolicySpindown {
		return []string{"-B", "127", "-S", strconv.Itoa(standbyCode(idleMin)), dev}
	}
	return []string{"-B", "254", "-S", "0", dev}
}

// StandbyArgs is HdparmArgs without APM (-B): many drives (SMR desktop disks
// among them) have no APM feature, and hdparm then fails the whole command
// although the standby timer is accepted on its own.
func StandbyArgs(policy string, idleMin int, dev string) []string {
	return HdparmArgs(policy, idleMin, dev)[2:]
}

// runHdparm runs hdparm through sudo. Package var so tests stub it.
var runHdparm = func(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, hdparmTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "sudo", append([]string{"-n", "hdparm"}, args...)...).CombinedOutput()
	return []byte(sudo.Clean(out)), err
}

// drivePower asks a disk its power mode (ATA CHECK POWER MODE, which does not
// spin a sleeping disk up). "" when the disk or bridge does not answer.
var drivePower = func(ctx context.Context, dev string) string {
	out, err := runHdparm(ctx, "-C", dev)
	if err != nil {
		return ""
	}
	return parsePowerState(string(out))
}

// parsePowerState reads "drive state is:  standby" from hdparm -C output.
func parsePowerState(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if _, v, ok := strings.Cut(line, "drive state is:"); ok {
			v = strings.TrimSpace(v)
			if v == "unknown" {
				return ""
			}
			return v
		}
	}
	return ""
}

// asleep reports whether a power state means the platters are stopped.
func asleep(state string) bool { return state == "standby" || state == "sleeping" }

// powerTarget is one attached rotational disk and the policy it should run.
type powerTarget struct {
	ID      string
	Dev     string
	Serial  string
	Policy  string
	IdleMin int
	State   string // hdparm -C at the last discovery
}

func (t powerTarget) key() string {
	return fmt.Sprintf("%s|%s|%s|%d", t.Dev, t.Serial, t.Policy, t.IdleMin)
}

// powerStatus is what the applier last did for one disk.
type powerStatus struct {
	key     string
	at      time.Time
	applied string
	err     string
}

// powerApplier remembers the last apply per disk so a policy is sent once per
// change, not once per tick.
type powerApplier struct {
	mu     sync.Mutex
	status map[string]powerStatus
}

func newPowerApplier() *powerApplier { return &powerApplier{status: map[string]powerStatus{}} }

func (a *powerApplier) due(t powerTarget, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.status[t.ID]
	switch {
	case ok && s.key != t.key():
		return true // a policy edit or a new node: send it even if asleep
	case asleep(t.State):
		// Spun down (by its timer or by hand): sending -S would wake it. The
		// policy goes out once the disk is spinning again.
		return false
	case !ok:
		return true
	case s.err == noPassThrough:
		return false
	case s.err != "":
		return now.Sub(s.at) >= retryEvery
	case t.Policy == PolicyAlwaysOn:
		return now.Sub(s.at) >= reassertEvery
	}
	return false
}

// sync applies every target that is due. Disks no longer attached drop out.
func (a *powerApplier) sync(ctx context.Context, targets []powerTarget, now time.Time) {
	live := map[string]bool{}
	for _, t := range targets {
		live[t.ID] = true
		if t.Policy == PolicyManual {
			a.mu.Lock()
			delete(a.status, t.ID) // bypass: nothing sent, nothing to report
			a.mu.Unlock()
			continue
		}
		if !a.due(t, now) {
			continue
		}
		args := HdparmArgs(t.Policy, t.IdleMin, t.Dev)
		out, err := runHdparm(ctx, args...)
		st := powerStatus{key: t.key(), at: now, applied: "hdparm " + strings.Join(args, " ")}
		if err != nil && hdparmError(out, err) == noPassThrough {
			// Pass-through may be fine and only APM missing: try the
			// standby timer alone before calling the bridge unsupported.
			alone := StandbyArgs(t.Policy, t.IdleMin, t.Dev)
			if o, e := runHdparm(ctx, alone...); e == nil {
				out, err = o, nil
				st.applied = "hdparm " + strings.Join(alone, " ") + " (no APM on this disk, -B skipped)"
			}
		}
		if err != nil {
			st.err = hdparmError(out, err)
		}
		log.Printf("disks: power %s (%s): %s err=%q", t.Dev, t.Policy, st.applied, st.err)
		a.mu.Lock()
		a.status[t.ID] = st
		a.mu.Unlock()
	}
	a.mu.Lock()
	for id := range a.status {
		if !live[id] {
			delete(a.status, id)
		}
	}
	a.mu.Unlock()
}

func (a *powerApplier) get(id string) (powerStatus, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.status[id]
	return s, ok
}

// hdparmError turns a failed run into one line a person can act on.
func hdparmError(out []byte, err error) string {
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		return "hdparm could not run: " + err.Error()
	}
	text := strings.ToLower(string(out))
	if strings.Contains(text, "bad/missing sense") || strings.Contains(text, "not supported") ||
		strings.Contains(text, "input/output error") || strings.Contains(text, "invalid") {
		return noPassThrough
	}
	last := ""
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			last = l
		}
	}
	if last == "" {
		return "hdparm failed: " + err.Error()
	}
	return "hdparm failed: " + last
}
