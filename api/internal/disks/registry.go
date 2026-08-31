// internal/disks/registry.go - the disk registry: user names, notes, tags and
// bay bindings keyed by disk identity, joined with what is attached right now.
// Pure state + rules; discovery and persistence live in discover.go/service.go.
package disks

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/types"
)

// Live is one attached disk as discovery saw it this tick.
type Live struct {
	Kernel     string // "sda"
	Model      string
	SmartModel string // model as SMART reports it (bridges may split it; see seagateSATA)
	Serial     string
	WWN        string
	SizeBytes  int64
	Bus        string
	LinkMbps   int
	Rotational bool
	ByPath     string
	ByID       []string
	Mounts     []string
	Link       types.DiskLink
	Health     types.DiskHealth
	PowerState string // hdparm -C, rotational disks only
}

// Identity is the stable key for a physical disk: WWN when the device reports
// one, else model+serial. Kernel names are never used, they move between boots.
// "" means the disk cannot be identified (no WWN, no serial).
func Identity(model, serial, wwn string) string {
	if w := strings.ToLower(strings.TrimSpace(wwn)); w != "" {
		return "wwn:" + w
	}
	if s := strings.TrimSpace(serial); s != "" {
		return "sn:" + strings.TrimSpace(model) + ":" + s
	}
	return ""
}

// ShortID is the URL-safe handle the API uses for an identity.
func ShortID(identity string) string {
	sum := sha256.Sum256([]byte(identity))
	return hex.EncodeToString(sum[:])[:12]
}

// record is what the registry persists per identity.
type record struct {
	Identity       string   `json:"identity"`
	Alias          string   `json:"alias"`
	Notes          string   `json:"notes"`
	Tags           []string `json:"tags"`
	Model          string   `json:"model"`
	Serial         string   `json:"serial"`
	WWN            string   `json:"wwn"`
	SizeBytes      int64    `json:"sizeBytes"`
	FirstSeen      string   `json:"firstSeen"`
	LastSeen       string   `json:"lastSeen"`
	LastKernelName string   `json:"lastKernelName"`
	Power          string   `json:"power,omitempty"` // "" = always-on
	IdleMin        int      `json:"idleMin,omitempty"`
	// SATA link CRC errors (SMART 199): the baseline (first seen, or reset by
	// the user once the link was fixed), the last count read and when it last
	// rose. CrcBaseAt "" means no baseline yet.
	CrcBase   int    `json:"crcBase,omitempty"`
	CrcBaseAt string `json:"crcBaseAt,omitempty"`
	CrcLast   int    `json:"crcLast,omitempty"`
	CrcRiseAt string `json:"crcRiseAt,omitempty"`
	// SATA speed cap Cortex last set on the drive (see types.DiskSataCap).
	SataCap    string `json:"sataCap,omitempty"`
	SataCapAt  string `json:"sataCapAt,omitempty"`
	SataCapErr string `json:"sataCapErr,omitempty"`
	SataCapOut string `json:"sataCapOut,omitempty"`
	// CmdTimeout is the kernel command timeout Cortex keeps (seconds, 0 =
	// not managed; see types.DiskCmdTimeout).
	CmdTimeout int `json:"cmdTimeout,omitempty"`
}

type bay struct {
	No     int    `json:"no"`
	Label  string `json:"label"`
	ByPath string `json:"byPath"`
}

// snapshot is the persisted registry document.
type snapshot struct {
	Disks []record `json:"disks"`
	Bays  []bay    `json:"bays"`
	// Bridges is the mode chosen per USB bridge model (see types.UsbBridge).
	Bridges map[string]string `json:"bridges,omitempty"`
}

// Patch is a user edit to one disk. Nil fields are left unchanged.
type Patch struct {
	Alias *string   `json:"alias"`
	Notes *string   `json:"notes"`
	Tags  *[]string `json:"tags"`
	BayNo *int      `json:"bayNo"` // 0 unbinds
	// Power is "always-on" or "spindown"; IdleMin applies to spindown.
	Power   *string `json:"power"`
	IdleMin *int    `json:"idleMin"`
	// ResetLinkErrors marks the SATA link as fixed: the current CRC count
	// becomes the new baseline, so only new errors flag the disk.
	ResetLinkErrors bool `json:"resetLinkErrors"`
	// CmdTimeout sets the kernel command timeout in seconds (0 = leave it to
	// the kernel; else 30-600).
	CmdTimeout *int `json:"cmdTimeout"`
}

var (
	ErrNotFound   = errors.New("disk not found")
	ErrNotPresent = errors.New("disk is not attached")
)

// InvalidError carries a user-facing validation message.
type InvalidError struct{ Msg string }

func (e InvalidError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return InvalidError{Msg: fmt.Sprintf(format, a...)} }

const maxBay = 64

var tagRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,23}$`)

// Registry holds records and bays. Safe for concurrent use.
type Registry struct {
	mu       sync.Mutex
	disks    map[string]*record // identity -> record
	bays     map[int]*bay
	live     []Live // last observation, for edits between ticks
	observed bool   // false until the first Observe since process start
	bridges  map[string]string
}

// New returns an empty registry.
func New() *Registry {
	return &Registry{disks: map[string]*record{}, bays: map[int]*bay{}, bridges: map[string]string{}}
}

func (r *Registry) load(s snapshot) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range s.Disks {
		d := s.Disks[i]
		if d.Identity != "" {
			r.disks[d.Identity] = &d
		}
	}
	for i := range s.Bays {
		b := s.Bays[i]
		if b.No > 0 {
			r.bays[b.No] = &b
		}
	}
	for id, m := range s.Bridges {
		r.bridges[id] = m
	}
}

func (r *Registry) snapshotLocked() snapshot {
	s := snapshot{Disks: []record{}, Bays: []bay{}}
	for _, d := range r.disks {
		s.Disks = append(s.Disks, *d)
	}
	sort.Slice(s.Disks, func(i, j int) bool { return s.Disks[i].Identity < s.Disks[j].Identity })
	for _, b := range r.bays {
		s.Bays = append(s.Bays, *b)
	}
	sort.Slice(s.Bays, func(i, j int) bool { return s.Bays[i].No < s.Bays[j].No })
	if len(r.bridges) > 0 {
		s.Bridges = map[string]string{}
		for id, m := range r.bridges {
			s.Bridges[id] = m
		}
	}
	return s
}

// Live returns the last observation.
func (r *Registry) Live() []Live {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Live(nil), r.live...)
}

// BridgeModes returns the chosen mode per bridge model.
func (r *Registry) BridgeModes() map[string]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]string, len(r.bridges))
	for id, m := range r.bridges {
		out[id] = m
	}
	return out
}

// SetBridgeMode records a bridge model's mode. "auto" stays recorded, so the
// applier knows to take back what it set before.
func (r *Registry) SetBridgeMode(id, mode string) error {
	if !bridgeIDRe.MatchString(id) {
		return invalid("%q is not a USB vendor:product ID", id)
	}
	if mode != BridgeAuto && mode != BridgeUsbStorage {
		return invalid("mode must be %s or %s", BridgeAuto, BridgeUsbStorage)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.bridges[id] = mode
	return nil
}

// Observe records one discovery tick and returns the joined view plus whether
// the persisted document changed (a new disk, or identity facts that moved).
// LastSeen alone does not count as a change, so an idle tick writes nothing.
func (r *Registry) Observe(live []Live, now time.Time) (types.DisksData, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.live = live
	r.observed = true
	ts := now.UTC().Format(time.RFC3339)

	counts := map[string]int{}
	for _, l := range live {
		if id := Identity(l.Model, l.Serial, l.WWN); id != "" {
			counts[id]++
		}
	}
	changed := false
	for _, l := range live {
		id := Identity(l.Model, l.Serial, l.WWN)
		if id == "" || counts[id] > 1 {
			continue // unidentifiable or ambiguous: never auto-named
		}
		rec, ok := r.disks[id]
		if !ok {
			rec = &record{Identity: id, Alias: r.nextAliasLocked(), Tags: []string{}, FirstSeen: ts}
			r.disks[id] = rec
			changed = true
		}
		if rec.Model != l.Model || rec.Serial != l.Serial || rec.WWN != l.WWN ||
			rec.SizeBytes != l.SizeBytes || rec.LastKernelName != l.Kernel {
			rec.Model, rec.Serial, rec.WWN, rec.SizeBytes, rec.LastKernelName = l.Model, l.Serial, l.WWN, l.SizeBytes, l.Kernel
			changed = true
		}
		if observeCRC(rec, l.Health, ts) {
			changed = true
		}
		rec.LastSeen = ts
	}
	return r.viewLocked(counts), changed
}

// nextAliasLocked returns "Disk N" for the smallest N not already used.
func (r *Registry) nextAliasLocked() string {
	used := map[string]bool{}
	for _, d := range r.disks {
		used[strings.ToLower(d.Alias)] = true
	}
	for n := 1; ; n++ {
		a := fmt.Sprintf("Disk %d", n)
		if !used[strings.ToLower(a)] {
			return a
		}
	}
}

// viewLocked joins records, bays and the last observation.
func (r *Registry) viewLocked(counts map[string]int) types.DisksData {
	bayByPath := map[string]*bay{}
	for _, b := range r.bays {
		bayByPath[b.ByPath] = b
	}
	out := types.DisksData{Disks: []types.DiskEntry{}, Bays: []types.Bay{}, Bridges: []types.UsbBridge{}}
	seen := map[string]bool{}
	occupant := map[int]string{}

	for _, l := range r.live {
		id := Identity(l.Model, l.Serial, l.WWN)
		e := types.DiskEntry{
			Present: true, Device: "/dev/" + l.Kernel, Model: l.Model, Serial: l.Serial, WWN: l.WWN,
			SizeBytes: l.SizeBytes, Bus: l.Bus, LinkMbps: l.LinkMbps, Rotational: l.Rotational,
			ByPath: l.ByPath, ByID: nonNil(l.ByID), Mounts: nonNil(l.Mounts), Tags: []string{},
			Link: l.Link, Health: l.Health,
			Power: types.DiskPower{Policy: PolicyAlwaysOn, Supported: l.Rotational, State: l.PowerState},
		}
		switch {
		case id == "":
			e.Identity = "dev:" + l.Kernel
			e.ID = ShortID(e.Identity)
			e.Alias = l.Kernel
		case counts[id] > 1:
			e.Identity, e.Duplicate = id, true
			e.ID = ShortID(id + "#" + l.Kernel)
			e.Alias = l.Kernel
		default:
			rec := r.disks[id]
			e.Identity, e.ID = id, ShortID(id)
			e.Alias, e.Notes, e.Tags = rec.Alias, rec.Notes, nonNil(rec.Tags)
			e.FirstSeen, e.LastSeen = rec.FirstSeen, rec.LastSeen
			e.Power.Policy, e.Power.IdleMin = policyOf(rec)
			e.LinkErrors = linkErrorsOf(rec, l.Health)
			e.SataCap = sataCapOf(rec, l)
			e.CmdTimeout = types.DiskCmdTimeout{Chosen: rec.CmdTimeout, Current: cmdTimeoutOf(l.Kernel)}
			seen[id] = true
		}
		if b, ok := bayByPath[l.ByPath]; ok && l.ByPath != "" {
			e.BayNo, e.BayLabel = b.No, b.Label
			occupant[b.No] = e.ID
		}
		out.Disks = append(out.Disks, e)
	}
	for id, rec := range r.disks {
		if seen[id] {
			continue
		}
		out.Disks = append(out.Disks, types.DiskEntry{
			ID: ShortID(id), Identity: id, Alias: rec.Alias, Notes: rec.Notes, Tags: nonNil(rec.Tags),
			Model: rec.Model, Serial: rec.Serial, WWN: rec.WWN, SizeBytes: rec.SizeBytes,
			Mounts: []string{}, ByID: []string{}, FirstSeen: rec.FirstSeen, LastSeen: rec.LastSeen,
			Health: types.DiskHealth{Status: "UNKNOWN"},
			Power:  powerOf(rec),
		})
	}
	sort.Slice(out.Disks, func(i, j int) bool {
		a, b := out.Disks[i], out.Disks[j]
		if a.Present != b.Present {
			return a.Present
		}
		return a.Alias < b.Alias
	})
	for _, b := range r.bays {
		out.Bays = append(out.Bays, types.Bay{No: b.No, Label: b.Label, ByPath: b.ByPath, DiskID: occupant[b.No]})
	}
	sort.Slice(out.Bays, func(i, j int) bool { return out.Bays[i].No < out.Bays[j].No })
	return out
}

// policyOf returns a record's power policy with defaults filled in.
func policyOf(rec *record) (string, int) {
	if rec.Power == PolicyManual {
		return PolicyManual, 0
	}
	if rec.Power == PolicySpindown {
		idle := rec.IdleMin
		if !ValidIdle(idle) {
			idle = DefaultIdleMin
		}
		return PolicySpindown, idle
	}
	return PolicyAlwaysOn, 0
}

func powerOf(rec *record) types.DiskPower {
	p, idle := policyOf(rec)
	return types.DiskPower{Policy: p, IdleMin: idle}
}

func applyPowerPatch(next *record, p Patch) error {
	policy, idle := policyOf(next)
	if p.Power != nil {
		policy = *p.Power
	}
	if p.IdleMin != nil {
		idle = *p.IdleMin
	}
	switch policy {
	case PolicyAlwaysOn:
		next.Power, next.IdleMin = "", 0
	case PolicyManual:
		next.Power, next.IdleMin = PolicyManual, 0
	case PolicySpindown:
		if idle == 0 {
			idle = DefaultIdleMin
		}
		if !ValidIdle(idle) {
			return invalid("idle time must be one of %v minutes", idleChoices)
		}
		next.Power, next.IdleMin = PolicySpindown, idle
	default:
		return invalid("power policy must be %q, %q or %q", PolicyAlwaysOn, PolicySpindown, PolicyManual)
	}
	return nil
}

// powerTargets lists the attached rotational disks with the policy each should
// run. Unregistered or ambiguous disks run the always-on default.
func (r *Registry) powerTargets() []powerTarget {
	r.mu.Lock()
	defer r.mu.Unlock()
	counts := r.countsLocked()
	var out []powerTarget
	for _, l := range r.live {
		if !l.Rotational {
			continue
		}
		ident := Identity(l.Model, l.Serial, l.WWN)
		t := powerTarget{Dev: "/dev/" + l.Kernel, Serial: l.Serial, Policy: PolicyAlwaysOn, State: l.PowerState}
		switch {
		case ident == "":
			t.ID = ShortID("dev:" + l.Kernel)
		case counts[ident] > 1:
			t.ID = ShortID(ident + "#" + l.Kernel)
		default:
			t.ID = ShortID(ident)
			if rec := r.disks[ident]; rec != nil {
				t.Policy, t.IdleMin = policyOf(rec)
			}
		}
		out = append(out, t)
	}
	return out
}

// Observed reports whether discovery has run since process start. Until it
// has, "attached" cannot be answered, so callers that need it observe first.
func (r *Registry) Observed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.observed
}

// View returns the joined view from the last observation.
func (r *Registry) View() types.DisksData {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.viewLocked(r.countsLocked())
}

func (r *Registry) countsLocked() map[string]int {
	counts := map[string]int{}
	for _, l := range r.live {
		if id := Identity(l.Model, l.Serial, l.WWN); id != "" {
			counts[id]++
		}
	}
	return counts
}

// liveByIDLocked finds the attached disk behind an API id.
func (r *Registry) liveByIDLocked(id string) (Live, bool) {
	counts := r.countsLocked()
	for _, l := range r.live {
		ident := Identity(l.Model, l.Serial, l.WWN)
		var sid string
		switch {
		case ident == "":
			sid = ShortID("dev:" + l.Kernel)
		case counts[ident] > 1:
			sid = ShortID(ident + "#" + l.Kernel)
		default:
			sid = ShortID(ident)
		}
		if sid == id {
			return l, true
		}
	}
	return Live{}, false
}

// Device returns the current /dev path of an attached disk.
func (r *Registry) Device(id string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if l, ok := r.liveByIDLocked(id); ok {
		return "/dev/" + l.Kernel, nil
	}
	if r.recordByIDLocked(id) != nil {
		return "", ErrNotPresent
	}
	return "", ErrNotFound
}

func (r *Registry) recordByIDLocked(id string) *record {
	for ident, rec := range r.disks {
		if ShortID(ident) == id {
			return rec
		}
	}
	return nil
}

// Update applies a user edit. Only registered disks (identified, unambiguous)
// can be edited; a bay binding also needs the disk attached, since the bay is
// recorded as the port it is attached to right now.
func (r *Registry) Update(id string, p Patch) (types.DisksData, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec := r.recordByIDLocked(id)
	if rec == nil {
		return types.DisksData{}, ErrNotFound
	}
	next := *rec
	if p.Alias != nil {
		a := strings.TrimSpace(*p.Alias)
		if err := checkText("alias", a, 1, 40, false); err != nil {
			return types.DisksData{}, err
		}
		for ident, other := range r.disks {
			if ident != rec.Identity && strings.EqualFold(other.Alias, a) {
				return types.DisksData{}, invalid("alias %q is already used", a)
			}
		}
		next.Alias = a
	}
	if p.Notes != nil {
		n := strings.TrimSpace(*p.Notes)
		if err := checkText("notes", n, 0, 500, true); err != nil {
			return types.DisksData{}, err
		}
		next.Notes = n
	}
	if p.Tags != nil {
		tags, err := cleanTags(*p.Tags)
		if err != nil {
			return types.DisksData{}, err
		}
		next.Tags = tags
	}
	if p.Power != nil || p.IdleMin != nil {
		if err := applyPowerPatch(&next, p); err != nil {
			return types.DisksData{}, err
		}
	}
	if p.BayNo != nil {
		if err := r.bindBayLocked(id, *p.BayNo); err != nil {
			return types.DisksData{}, err
		}
	}
	if p.ResetLinkErrors {
		resetCRC(&next, time.Now().UTC().Format(time.RFC3339))
	}
	if p.CmdTimeout != nil {
		v := *p.CmdTimeout
		if v != 0 && (v < minCmdTimeout || v > maxCmdTimeout) {
			return types.DisksData{}, invalid("command timeout must be between %d and %d seconds (0 leaves it to the kernel)", minCmdTimeout, maxCmdTimeout)
		}
		next.CmdTimeout = v
	}
	*rec = next
	return r.viewLocked(r.countsLocked()), nil
}

func (r *Registry) bindBayLocked(id string, no int) error {
	if no < 0 || no > maxBay {
		return invalid("bay must be between 1 and %d (0 to unbind)", maxBay)
	}
	l, ok := r.liveByIDLocked(id)
	if !ok {
		return ErrNotPresent
	}
	if l.ByPath == "" {
		return invalid("this disk reports no physical port path, so it cannot be bound to a bay")
	}
	label := ""
	for n, b := range r.bays {
		if b.ByPath == l.ByPath {
			if n == no {
				return nil
			}
			label = b.Label
			delete(r.bays, n)
		}
	}
	if no == 0 {
		return nil
	}
	if b, ok := r.bays[no]; ok && b.Label != "" {
		label = b.Label
	}
	if label == "" {
		label = fmt.Sprintf("Bay %d", no)
	}
	r.bays[no] = &bay{No: no, Label: label, ByPath: l.ByPath}
	return nil
}

// RenameBay sets a bay's label.
func (r *Registry) RenameBay(no int, label string) (types.DisksData, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, ok := r.bays[no]
	if !ok {
		return types.DisksData{}, ErrNotFound
	}
	label = strings.TrimSpace(label)
	if err := checkText("label", label, 1, 40, false); err != nil {
		return types.DisksData{}, err
	}
	b.Label = label
	return r.viewLocked(r.countsLocked()), nil
}

// Forget removes a disk that is no longer attached from the registry.
func (r *Registry) Forget(id string) (types.DisksData, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec := r.recordByIDLocked(id)
	if rec == nil {
		return types.DisksData{}, ErrNotFound
	}
	if _, attached := r.liveByIDLocked(id); attached {
		return types.DisksData{}, invalid("an attached disk cannot be forgotten")
	}
	delete(r.disks, rec.Identity)
	return r.viewLocked(r.countsLocked()), nil
}

// Snapshot returns the persistable document.
func (r *Registry) Snapshot() any {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.snapshotLocked()
}

func checkText(field, v string, minLen, maxLen int, allowNewline bool) error {
	if len(v) < minLen {
		return invalid("%s is required", field)
	}
	if len(v) > maxLen {
		return invalid("%s must be at most %d characters", field, maxLen)
	}
	for _, c := range v {
		if c == '\n' && allowNewline {
			continue
		}
		if c < 0x20 || c == 0x7f {
			return invalid("%s contains a control character", field)
		}
	}
	return nil
}

func cleanTags(in []string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, t := range in {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" || seen[t] {
			continue
		}
		if !tagRe.MatchString(t) {
			return nil, invalid("tag %q: use lowercase letters, digits and dashes, up to 24 characters", t)
		}
		seen[t] = true
		out = append(out, t)
	}
	if len(out) > 10 {
		return nil, invalid("at most 10 tags")
	}
	sort.Strings(out)
	return out, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// liveAndAlias returns an attached disk's last observation and alias.
func (r *Registry) liveAndAlias(id string) (Live, string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec := r.recordByIDLocked(id)
	if rec == nil {
		return Live{}, "", ErrNotFound
	}
	l, ok := r.liveByIDLocked(id)
	if !ok {
		return Live{}, rec.Alias, invalid("%s is not attached", rec.Alias)
	}
	return l, rec.Alias, nil
}

// recordSataCap stores what Cortex last did to a drive's link speed.
func (r *Registry) recordSataCap(id, limit, at, errMsg, out string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec := r.recordByIDLocked(id)
	if rec == nil {
		return ErrNotFound
	}
	if errMsg == "" {
		rec.SataCap = limit
	}
	rec.SataCapAt, rec.SataCapErr, rec.SataCapOut = at, errMsg, out
	return nil
}
