// lib/btrfs/balance.go - balance control (status, filtered start, pause,
// resume, cancel) and the block-group profiles a balance converts between.
package btrfs

import (
	"regexp"
	"strconv"
	"strings"
)

// Block-group profiles btrfs can convert to. Data may also be raid5/raid6;
// metadata stays off parity (btrfs advises against it).
var (
	DataProfiles     = []string{"single", "dup", "raid1", "raid1c3", "raid10", "raid5", "raid6"}
	MetadataProfiles = []string{"single", "dup", "raid1", "raid1c3", "raid1c4", "raid10"}
)

// ProfileMinDevices is the smallest member count each profile is offered
// for. raid5/raid6 follow the pool policy (MinDevices) rather than btrfs's own
// floor; raid10 uses the long-standing 4 so older kernels accept it.
func ProfileMinDevices(p string) int {
	switch p {
	case "single", "dup":
		return 1
	case "raid1":
		return 2
	case "raid1c3", "raid5":
		return 3
	case "raid1c4", "raid6", "raid10":
		return 4
	}
	return 0
}

// ProfileMaxDevices is 1 for single and dup (one-disk layouts here), 0 for
// no limit.
func ProfileMaxDevices(p string) int {
	if p == "single" || p == "dup" {
		return 1
	}
	return 0
}

// Survives is how many failed disks a profile tolerates (dup and single: 0).
func Survives(p string) int {
	switch p {
	case "raid1", "raid10", "raid5":
		return 1
	case "raid1c3", "raid6":
		return 2
	case "raid1c4":
		return 3
	}
	return 0
}

// BalanceStatus is `btrfs balance status` read for the UI.
type BalanceStatus struct {
	Running bool // running or paused
	Paused  bool
	Done    int // chunks balanced
	Total   int // about this many in all
	Left    int // percent left, -1 when unknown
	Detail  string
}

var balProgress = regexp.MustCompile(`(\d+) out of about (\d+) chunks balanced.*?(\d+)% left`)

// ParseBalanceStatus reads the full status: paused vs running and progress.
func ParseBalanceStatus(text string) BalanceStatus {
	st := BalanceStatus{Left: -1}
	st.Running, st.Detail = ParseBalance(text)
	st.Paused = strings.Contains(text, "is paused")
	if m := balProgress.FindStringSubmatch(text); m != nil {
		st.Done, _ = strconv.Atoi(m[1])
		st.Total, _ = strconv.Atoi(m[2])
		st.Left, _ = strconv.Atoi(m[3])
	}
	return st
}

// Profiles are the block-group profiles in use, lowercase ("raid5"). A kind
// holding two profiles (an interrupted convert) lists both.
type Profiles struct {
	Data, Metadata, System []string
}

var dfLine = regexp.MustCompile(`^(Data|Metadata|System),\s*([A-Za-z0-9]+):`)

// FilesystemDFArgv reads the profiles per block-group kind.
func FilesystemDFArgv(mount string) []string { return []string{"btrfs", "filesystem", "df", mount} }

// ParseDF reads `btrfs filesystem df` ("Data, RAID5: total=..., used=...").
// GlobalReserve is skipped.
func ParseDF(text string) Profiles {
	var p Profiles
	add := func(list []string, v string) []string {
		for _, x := range list {
			if x == v {
				return list
			}
		}
		return append(list, v)
	}
	for _, line := range strings.Split(text, "\n") {
		m := dfLine.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		v := strings.ToLower(m[2])
		switch m[1] {
		case "Data":
			p.Data = add(p.Data, v)
		case "Metadata":
			p.Metadata = add(p.Metadata, v)
		case "System":
			p.System = add(p.System, v)
		}
	}
	return p
}

// BalanceUsageArgv compacts chunks filled at most pct percent, returning the
// space they pin to unallocated. Quick at low percentages.
func BalanceUsageArgv(mount string, pct int) []string {
	u := strconv.Itoa(pct)
	return []string{"btrfs", "balance", "start", "--bg", "-dusage=" + u, "-musage=" + u, mount}
}

// BalanceFullArgv rewrites every chunk, keeping the profiles.
func BalanceFullArgv(mount string) []string {
	return []string{"btrfs", "balance", "start", "--bg", "--full-balance", mount}
}

// BalanceConvertArgv converts data and/or metadata ("" leaves it alone).
// soft skips chunks already in the target, so a restarted convert resumes;
// system chunks follow metadata (-f is needed to touch them explicitly).
func BalanceConvertArgv(mount, data, meta string) []string {
	argv := []string{"btrfs", "balance", "start", "--bg"}
	if data != "" {
		argv = append(argv, "-dconvert="+data+",soft")
	}
	if meta != "" {
		argv = append(argv, "-mconvert="+meta+",soft")
	}
	return append(argv, mount)
}

func BalancePauseArgv(mount string) []string  { return []string{"btrfs", "balance", "pause", mount} }
func BalanceResumeArgv(mount string) []string { return []string{"btrfs", "balance", "resume", mount} }
func BalanceCancelArgv(mount string) []string { return []string{"btrfs", "balance", "cancel", mount} }

// BalanceStatusArgv prints the current balance state.
func BalanceStatusArgv(mount string) []string { return []string{"btrfs", "balance", "status", mount} }
