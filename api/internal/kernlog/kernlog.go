// Package kernlog follows the kernel log and keeps the storage events in it
// (disk I/O errors, USB link resets, filesystem errors, kernel crashes) so the
// Disks page and the backup log can show them, plus how the previous boot
// ended. Read-only: it only runs journalctl and reads sysfs and pstore.
//
// A failing disk logs the same few lines hundreds of times (one per failed
// command); repeats of one message shape on one disk within collapseWindow
// are one event with a count.
package kernlog

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/types"
)

const (
	maxEvents      = 300
	keepFor        = 7 * 24 * time.Hour
	collapseWindow = 10 * time.Minute
	history        = "24 hours ago" // read back on start
)

// Deps is what the service touches on the host.
type Deps struct {
	// Follow runs journalctl with args and hands over each output line until
	// ctx ends or the command exits.
	Follow func(ctx context.Context, args []string, line func(string)) error
	// Output runs journalctl with args and returns its output.
	Output func(ctx context.Context, args ...string) ([]byte, error)
	// DiskOf names the disk behind a kernel name right now (ID and alias).
	DiskOf func(kernel string) (id, alias string)
	// OnEvent is told about each new event (not each repeat of one).
	OnEvent func(types.KernelEvent)
	// BootID is this boot's ID (/proc/sys/kernel/random/boot_id).
	BootID func() string
	// PstoreDirs hold crash records the kernel saved across a reboot.
	PstoreDirs []string
	// SeenFile keeps the "marked as seen" time across restarts ("" = memory only).
	SeenFile string
	Now      func() time.Time
}

// Service keeps the recent events. See the package comment.
type Service struct {
	d Deps

	mu        sync.Mutex
	available bool
	events    []types.KernelEvent // oldest first
	shapes    []string            // collapse key of each event
	lastBoot  types.LastBoot
	seenAt    string
	expect    []expectation
}

// expectation is a disk Cortex is about to disturb on purpose.
type expectation struct {
	device, port, reason string
	until                time.Time
}

// Expect tells the service that messages about device (kernel name) or its
// USB port in the next window are Cortex's own doing, for reason.
func (s *Service) Expect(device, port, reason string, window time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.d.Now()
	keep := s.expect[:0]
	for _, e := range s.expect {
		if now.Before(e.until) {
			keep = append(keep, e)
		}
	}
	s.expect = append(keep, expectation{device, port, reason, now.Add(window)})
}

// expectedLocked is the reason a message was expected, "" when it was not.
func (s *Service) expectedLocked(ev types.KernelEvent, at time.Time) string {
	for _, e := range s.expect {
		if at.After(e.until) {
			continue
		}
		if (e.device != "" && ev.Device == e.device) || (e.port != "" && strings.Contains(ev.Message, "usb "+e.port+":")) {
			return e.reason
		}
	}
	return ""
}

// New returns a service that reads nothing until Run.
func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Follow == nil {
		d.Follow = followJournal
	}
	if d.Output == nil {
		d.Output = func(ctx context.Context, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, "journalctl", args...).Output()
		}
	}
	if d.BootID == nil {
		d.BootID = func() string {
			b, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
			return strings.TrimSpace(string(b))
		}
	}
	s := &Service{d: d}
	if d.SeenFile != "" {
		if b, err := os.ReadFile(d.SeenFile); err == nil {
			if t, err := time.Parse(time.RFC3339, strings.TrimSpace(string(b))); err == nil {
				s.seenAt = t.UTC().Format(time.RFC3339)
			}
		}
	}
	return s
}

// MarkSeen records that the user has seen every event so far: they stay
// listed but no longer flag a disk (a planned power cycle, a fixed cable).
func (s *Service) MarkSeen() error {
	ts := s.d.Now().UTC().Format(time.RFC3339)
	s.mu.Lock()
	s.seenAt = ts
	s.mu.Unlock()
	if s.d.SeenFile == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.d.SeenFile), 0o700); err != nil {
		return err
	}
	return os.WriteFile(s.d.SeenFile, []byte(ts+"\n"), 0o600)
}

// View is the Disks page's copy: events newest first.
func (s *Service) View() types.KernelLog {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := types.KernelLog{Available: s.available, Events: make([]types.KernelEvent, 0, len(s.events)), LastBoot: s.lastBoot, SeenAt: s.seenAt}
	cut := s.d.Now().Add(-keepFor)
	for i := len(s.events) - 1; i >= 0; i-- {
		if t, err := time.Parse(time.RFC3339, s.events[i].LastAt); err == nil && t.Before(cut) {
			continue
		}
		out.Events = append(out.Events, s.events[i])
	}
	if out.LastBoot.Crash == nil {
		out.LastBoot.Crash = []types.KernelEvent{}
	}
	return out
}

// Run reads how the previous boot ended, then follows this boot's kernel log
// (the last 24 hours first) until ctx ends, restarting journalctl if it dies.
func (s *Service) Run(ctx context.Context) {
	s.checkLastBoot(ctx)
	cursor := ""
	for ctx.Err() == nil {
		args := []string{"-k", "-b", "0", "-o", "json", "--no-pager", "-f"}
		if cursor != "" {
			args = append(args, "--after-cursor="+cursor)
		} else {
			args = append(args, "--since="+history)
		}
		err := s.d.Follow(ctx, args, func(l string) {
			if c := s.ingestJSON(l, "current", true); c != "" {
				cursor = c
			}
		})
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Printf("kernlog: journalctl: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
	}
}

// entry is the part of a journal JSON record Cortex reads.
type entry struct {
	Message  json.RawMessage `json:"MESSAGE"`
	Realtime string          `json:"__REALTIME_TIMESTAMP"`
	Cursor   string          `json:"__CURSOR"`
	Ident    string          `json:"SYSLOG_IDENTIFIER"`
}

// text decodes MESSAGE, which journald writes as a byte array when the
// message is not valid UTF-8.
func (e entry) text() string {
	var s string
	if json.Unmarshal(e.Message, &s) == nil {
		return s
	}
	var b []byte
	if json.Unmarshal(e.Message, &b) == nil {
		return string(b)
	}
	var ints []int
	if json.Unmarshal(e.Message, &ints) == nil {
		out := make([]byte, len(ints))
		for i, v := range ints {
			out[i] = byte(v)
		}
		return string(out)
	}
	return ""
}

func (e entry) at() time.Time {
	us, err := strconv.ParseInt(e.Realtime, 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.UnixMicro(us).UTC()
}

// ingestJSON takes one journal record; it returns the record's cursor.
func (s *Service) ingestJSON(line, boot string, live bool) string {
	var e entry
	if json.Unmarshal([]byte(line), &e) != nil {
		return ""
	}
	s.mu.Lock()
	s.available = true
	s.mu.Unlock()
	if ev, ok := s.event(e.text(), e.at(), boot); ok {
		s.add(ev, live)
	}
	return e.Cursor
}

// event classifies a message; ok is false for anything not storage-related.
func (s *Service) event(msg string, at time.Time, boot string) (types.KernelEvent, bool) {
	msg = strings.TrimSpace(msg)
	kind, sev, ok := classify(msg)
	if !ok {
		return types.KernelEvent{}, false
	}
	if at.IsZero() {
		at = s.d.Now().UTC()
	}
	ts := at.Format(time.RFC3339)
	ev := types.KernelEvent{At: ts, LastAt: ts, Count: 1, Kind: kind, Severity: sev, Message: msg, Boot: boot}
	if boot == "current" {
		ev.Device = deviceOf(msg)
		if ev.Device != "" && s.d.DiskOf != nil {
			ev.DiskID, ev.Disk = s.d.DiskOf(ev.Device)
		}
		s.mu.Lock()
		ev.Expected = s.expectedLocked(ev, at)
		s.mu.Unlock()
	}
	return ev, true
}

// add stores an event, folding it into a recent one of the same shape.
func (s *Service) add(ev types.KernelEvent, notify bool) {
	key := ev.Kind + "|" + ev.Device + "|" + shape(ev.Message) + "|" + ev.Expected
	at, _ := time.Parse(time.RFC3339, ev.At)
	s.mu.Lock()
	for i := len(s.events) - 1; i >= 0 && i >= len(s.events)-50; i-- {
		if s.shapes[i] != key {
			continue
		}
		last, _ := time.Parse(time.RFC3339, s.events[i].LastAt)
		if at.Sub(last) <= collapseWindow {
			s.events[i].Count++
			if ev.At > s.events[i].LastAt {
				s.events[i].LastAt = ev.At
			}
			s.mu.Unlock()
			return
		}
		break
	}
	s.events = append(s.events, ev)
	s.shapes = append(s.shapes, key)
	if len(s.events) > maxEvents {
		s.events, s.shapes = s.events[len(s.events)-maxEvents:], s.shapes[len(s.shapes)-maxEvents:]
	}
	s.mu.Unlock()
	if notify && ev.Expected == "" && s.d.OnEvent != nil && s.d.Now().Sub(at) < 5*time.Minute {
		s.d.OnEvent(ev)
	}
}

// cleanEnd matches what a normal shutdown writes last.
var cleanEnd = regexp.MustCompile(`Journal stopped|Reached target .*(Reboot|Power-Off|Power Off|Halt|Shutdown|Final Step)|systemd-shutdown|reboot: (Restarting system|Power down)`)

// bootList is one entry of journalctl --list-boots -o json.
type bootList struct {
	ID    string `json:"boot_id"`
	Last  int64  `json:"last_entry"`
	First int64  `json:"first_entry"`
}

// checkLastBoot works out whether the previous boot shut down cleanly and
// collects what its kernel logged that matters (crashes first).
func (s *Service) checkLastBoot(ctx context.Context) {
	lb := types.LastBoot{Crash: []types.KernelEvent{}}
	defer func() {
		lb.Crash = append(lb.Crash, s.pstore()...)
		if len(lb.Crash) > 0 && lb.Checked && lb.Clean && hasCrash(lb.Crash) {
			lb.Clean = false
			lb.Detail = "The previous boot logged a kernel crash."
		}
		s.mu.Lock()
		s.lastBoot = lb
		s.mu.Unlock()
	}()
	out, err := s.d.Output(ctx, "--list-boots", "-o", "json", "--no-pager")
	if err != nil {
		return
	}
	s.mu.Lock()
	s.available = true
	s.mu.Unlock()
	var boots []bootList
	if json.Unmarshal(out, &boots) != nil {
		return
	}
	cur := strings.ReplaceAll(s.d.BootID(), "-", "")
	// The RTC can be wrong at boot, so order by when each boot last wrote.
	sort.Slice(boots, func(i, j int) bool { return boots[i].Last < boots[j].Last })
	prev := ""
	for i := len(boots) - 1; i >= 0; i-- {
		if boots[i].ID != cur {
			prev = boots[i].ID
			lb.EndedAt = time.UnixMicro(boots[i].Last).UTC().Format(time.RFC3339)
			break
		}
	}
	if prev == "" {
		return
	}
	tail, err := s.d.Output(ctx, "-b", prev, "-n", "60", "-o", "json", "--no-pager")
	if err != nil {
		return
	}
	lb.Checked = true
	lb.Clean = false
	last := ""
	for _, l := range bytes.Split(tail, []byte("\n")) {
		var e entry
		if json.Unmarshal(l, &e) != nil {
			continue
		}
		m := e.text()
		last = m
		if cleanEnd.MatchString(m) {
			lb.Clean = true
		}
	}
	if lb.Clean {
		lb.Detail = "Shut down normally."
	} else {
		lb.Detail = "It stopped without a normal shutdown (power loss, hang, forced reset or crash)."
		if last != "" {
			lb.Detail += " Its last message: " + clip(last, 200)
		}
	}
	klog, err := s.d.Output(ctx, "-k", "-b", prev, "-n", "5000", "-o", "json", "--no-pager")
	if err != nil {
		return
	}
	var crash, other []types.KernelEvent
	for _, l := range bytes.Split(klog, []byte("\n")) {
		var e entry
		if json.Unmarshal(l, &e) != nil {
			continue
		}
		if ev, ok := s.event(e.text(), e.at(), "previous"); ok {
			if ev.Kind == KindCrash {
				crash = append(crash, ev)
			} else if ev.Severity == SevBad {
				other = append(other, ev)
			}
		}
	}
	if len(other) > 10 {
		other = other[len(other)-10:]
	}
	if len(crash) > 20 {
		crash = crash[len(crash)-20:]
	}
	lb.Crash = append(crash, other...)
}

func hasCrash(evs []types.KernelEvent) bool {
	for _, e := range evs {
		if e.Kind == KindCrash {
			return true
		}
	}
	return false
}

// pstore lists crash records the kernel saved (ramoops) in the last 30 days.
func (s *Service) pstore() []types.KernelEvent {
	var out []types.KernelEvent
	for _, dir := range s.d.PstoreDirs {
		_ = filepath.WalkDir(dir, func(p string, de os.DirEntry, err error) error {
			if err != nil || de.IsDir() {
				return nil
			}
			info, err := de.Info()
			if err != nil || s.d.Now().Sub(info.ModTime()) > 30*24*time.Hour {
				return nil
			}
			body, _ := os.ReadFile(p)
			ts := info.ModTime().UTC().Format(time.RFC3339)
			out = append(out, types.KernelEvent{At: ts, LastAt: ts, Count: 1, Kind: KindCrash, Severity: SevBad, Boot: "previous",
				Message: "Crash record saved by the kernel (" + filepath.Base(p) + "): " + lastLines(string(body), 3)})
			return nil
		})
	}
	return out
}

func lastLines(s string, n int) string {
	var keep []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			keep = append(keep, l)
		}
	}
	if len(keep) > n {
		keep = keep[len(keep)-n:]
	}
	return clip(strings.Join(keep, " / "), 400)
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// followJournal runs journalctl and streams its lines.
func followJournal(ctx context.Context, args []string, line func(string)) error {
	cmd := exec.CommandContext(ctx, "journalctl", args...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line(sc.Text())
	}
	_, _ = io.Copy(io.Discard, out)
	return cmd.Wait()
}

// Note formats an event as one line for a log ("kernel: D4 (sda): ...").
func Note(ev types.KernelEvent) string {
	who := ev.Device
	if ev.Disk != "" {
		who = ev.Disk + " (" + ev.Device + ")"
	}
	if who == "" {
		return "kernel: " + ev.Message
	}
	return "kernel: " + who + ": " + ev.Message
}
