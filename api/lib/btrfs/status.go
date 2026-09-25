// api/lib/btrfs/status.go - read-only scrub status and snapshot listing per
// mounted btrfs pool. Like btrfs.go, commands run through `sudo -n` and degrade
// per pool: one unreadable pool never drops the others.
package btrfs

import (
	"context"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Scrub is one pool's last-known scrub state.
type Scrub struct {
	Mount           string
	Running         bool
	LastStart       string // RFC3339, "" if never scrubbed
	DurationSec     int
	ErrorsFound     int
	ErrorsCorrected int
	Status          string // "running", "finished", "aborted", "interrupted"; "" never scrubbed
	BytesScrubbed   int64  // data + metadata bytes read by the last (or running) scrub
}

// Snapshot is one read-only snapshot subvolume.
type Snapshot struct {
	ID   int
	Gen  int
	Path string // mount-qualified, e.g. /mnt/pool/.snapshots/2026-11-13_03-00-00
}

// Mounts returns one mount path per mounted btrfs pool (subvolume mounts of the
// same device collapse to the first one), sorted.
func Mounts() ([]string, error) {
	b, err := os.ReadFile("/proc/self/mounts")
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, m := range parseMounts(string(b)) {
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	sort.Strings(out)
	return out, nil
}

// ScrubStatus reads `btrfs scrub status -R` for one mount.
func ScrubStatus(ctx context.Context, mount string) (Scrub, error) {
	out, err := exec.CommandContext(ctx, "sudo", "-n", "btrfs", "scrub", "status", "-R", mount).Output()
	if err != nil && len(out) == 0 {
		return Scrub{Mount: mount}, err
	}
	s := parseScrub(string(out), time.Local)
	s.Mount = mount
	return s, nil
}

// Snapshots lists the snapshot subvolumes of one mount.
func Snapshots(ctx context.Context, mount string) ([]Snapshot, error) {
	out, err := exec.CommandContext(ctx, "sudo", "-n", "btrfs", "subvolume", "list", "-s", mount).Output()
	if err != nil && len(out) == 0 {
		return nil, err
	}
	return parseSnapshots(string(out), mount), nil
}

// ScrubStartArgv starts a background scrub; ScrubCancelArgv stops it and
// keeps its progress, so ScrubResumeArgv continues where it stopped.
func ScrubStartArgv(mount string) []string  { return []string{"btrfs", "scrub", "start", mount} }
func ScrubCancelArgv(mount string) []string { return []string{"btrfs", "scrub", "cancel", mount} }
func ScrubResumeArgv(mount string) []string { return []string{"btrfs", "scrub", "resume", mount} }

// parseScrub reads `btrfs scrub status -R`. The header carries start time,
// status and duration; the raw counters carry the error totals. A pool never
// scrubbed prints "no stats available" and yields zero values.
func parseScrub(text string, loc *time.Location) Scrub {
	var s Scrub
	for _, line := range strings.Split(text, "\n") {
		key, val, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		switch key {
		case "Scrub started":
			if t, err := time.ParseInLocation("Mon Jan _2 15:04:05 2006", val, loc); err == nil {
				s.LastStart = t.UTC().Format(time.RFC3339)
			}
		case "Status":
			s.Status = val
			s.Running = val == "running"
		case "data_bytes_scrubbed", "tree_bytes_scrubbed":
			n, _ := strconv.ParseInt(val, 10, 64)
			s.BytesScrubbed += n
		case "Duration":
			s.DurationSec = hmsSeconds(val)
		case "read_errors", "csum_errors", "verify_errors", "super_errors":
			// Detection classes only. corrected/uncorrectable describe what
			// happened to those same errors, so adding them would double count.
			s.ErrorsFound += atoi(val)
		case "corrected_errors":
			s.ErrorsCorrected = atoi(val)
		}
	}
	return s
}

// parseSnapshots reads `btrfs subvolume list -s`. Lines look like
// "ID 257 gen 1240 cgen 1240 top level 5 otime 2026-11-13 03:00:00 path .snapshots/x".
func parseSnapshots(text, mount string) []Snapshot {
	var out []Snapshot
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] != "ID" {
			continue
		}
		_, path, ok := strings.Cut(line, " path ")
		if !ok {
			continue
		}
		out = append(out, Snapshot{
			ID:   atoi(valueAfter(f, "ID")),
			Gen:  atoi(valueAfter(f, "gen")),
			Path: strings.TrimRight(mount, "/") + "/" + strings.TrimSpace(path),
		})
	}
	return out
}

// hmsSeconds converts "H:MM:SS" (hours may exceed 24) to seconds.
func hmsSeconds(v string) int {
	parts := strings.Split(v, ":")
	if len(parts) != 3 {
		return 0
	}
	return atoi(parts[0])*3600 + atoi(parts[1])*60 + atoi(parts[2])
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}
