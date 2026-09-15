// internal/kernlog/classify.go - which kernel messages matter for storage, and
// which disk each one is about.
package kernlog

import (
	"path/filepath"
	"regexp"
	"strings"
)

// Kinds and severities of an event.
const (
	KindDiskIO = "disk-io" // a read or write the disk (or its bridge) failed
	KindLink   = "link"    // the USB link reset, aborted or dropped
	KindFS     = "fs"      // the filesystem reported an error
	KindCrash  = "crash"   // the kernel itself failed (panic, oops, hang, OOM)

	SevBad  = "bad"
	SevWarn = "warn"
)

type rule struct {
	re       *regexp.Regexp
	kind     string
	severity string
}

// rules are tried in order; the first match wins. Built from what the server's
// own log shows when a disk misbehaves (see AGENTS.md hardware lessons).
var rules = []rule{
	{regexp.MustCompile(`Kernel panic|Internal error: Oops|Unable to handle kernel|\bBUG: |blocked for more than \d+ seconds|hard LOCKUP|soft lockup|Out of memory: Killed process`), KindCrash, SevBad},
	{regexp.MustCompile(`I/O error, dev |critical (target|medium) error|device offline error|Device offlined|FAILED Result: |Sense Key : |Medium Error|blk_update_request`), KindDiskIO, SevBad},
	{regexp.MustCompile(`BTRFS (error|critical)|BTRFS: error|EXT4-fs error|XFS .*(error|[Cc]orruption)`), KindFS, SevBad},
	{regexp.MustCompile(`BTRFS warning|EXT4-fs warning`), KindFS, SevWarn},
	{regexp.MustCompile(`uas_eh_abort_handler|uas_eh_device_reset_handler start|reset (SuperSpeed|high-speed|full-speed) USB device|USB disconnect|device not accepting address|device descriptor read.*error|Synchronize Cache.*failed|over-current|HC died|couldn't access mem fast enough|Set TR Deq Ptr cmd failed`), KindLink, SevWarn},
}

// classify returns the kind and severity of a storage-related message.
func classify(msg string) (kind, severity string, ok bool) {
	for _, r := range rules {
		if r.re.MatchString(msg) {
			return r.kind, r.severity, true
		}
	}
	return "", "", false
}

var (
	reDev  = regexp.MustCompile(`\[(sd[a-z]+)\]|\bdev (sd[a-z]+)\b|\(device (sd[a-z]+)[):]|/dev/(sd[a-z]+)\b`)
	rePort = regexp.MustCompile(`\busb (\d+-[\d.]+):`)
	reHost = regexp.MustCompile(`\bscsi host(\d+):|^sd (\d+):\d+:\d+:\d+:`)
	digits = regexp.MustCompile(`\d+`)
)

// sysBlock is where the kernel lists block devices (tests point it elsewhere).
var sysBlock = "/sys/block"

// deviceOf names the disk a message is about: by kernel name when the message
// says it, else through the USB port or SCSI host it names.
func deviceOf(msg string) string {
	if m := reDev.FindStringSubmatch(msg); m != nil {
		for _, g := range m[1:] {
			if g != "" {
				return g
			}
		}
	}
	if m := rePort.FindStringSubmatch(msg); m != nil {
		return blockUnder("/" + m[1] + "/")
	}
	if m := reHost.FindStringSubmatch(msg); m != nil {
		h := m[1] + m[2]
		return blockUnder("/host" + h + "/")
	}
	return ""
}

// blockUnder finds the sdX whose sysfs device path contains part.
func blockUnder(part string) string {
	m, _ := filepath.Glob(filepath.Join(sysBlock, "sd*"))
	for _, p := range m {
		real, err := filepath.EvalSymlinks(filepath.Join(p, "device"))
		if err != nil {
			continue
		}
		if strings.Contains(real+"/", part) {
			return filepath.Base(p)
		}
	}
	return ""
}

// shape is a message with its numbers blanked, so repeats of one failure
// (other sectors, tags, counters) collapse into one event.
func shape(msg string) string { return digits.ReplaceAllString(msg, "#") }
