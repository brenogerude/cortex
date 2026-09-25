// api/lib/btrfs/btrfs.go - the ONLY place the btrfs CLI is named. Read-only
// subcommands (filesystem show/usage, device stats); no mutation. Runs the
// commands directly on the host, isolating the btrfs binary from core per the
// lib_boundary rule.
package btrfs

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strings"

	"cortex/api/internal/types"
)

// Section markers split the one-shot output. Per-mount blocks carry the mount
// path in the marker line so the parser can key them. A single batched command
// keeps the whole collection to one host invocation.
const (
	mShow    = "@@SHOW"
	mUsage   = "@@USAGE " // followed by the mount path
	mStats   = "@@STATS " // followed by the mount path
	mMounts  = "@@MOUNTS"
	mBalance = "@@BALANCE " // followed by the mount path
)

// script reads every btrfs source in one shell invocation. btrfs usage/stats
// need root, so they carry `sudo -n` (non-interactive); on a permission or
// missing-tool failure 2>/dev/null drops that block and the field degrades to
// zero rather than failing the whole frame. The while-loop emits one usage +
// stats pair per unique btrfs mount (deduplicated by source device).
const script = `echo ` + mMounts + `; cat /proc/self/mounts` +
	`; echo ` + mShow + `; sudo -n btrfs filesystem show --raw 2>/dev/null` +
	`; awk '$3=="btrfs"{print $1" "$2}' /proc/self/mounts | sort -u -k1,1 | while read DEV M; do` +
	` echo "` + mUsage + `$M"; sudo -n btrfs filesystem usage -b "$M" 2>/dev/null;` +
	` echo "` + mStats + `$M"; sudo -n btrfs device stats "$M" 2>/dev/null;` +
	` echo "` + mBalance + `$M"; sudo -n btrfs balance status "$M" 2>/dev/null;` +
	` done`

// List returns one Filesystem per btrfs pool: identity and devices from
// `filesystem show`, capacity and RAID profile from `filesystem usage`, and
// error counters from `device stats`. A nil slice with nil error means no btrfs
// filesystems are present.
func List(ctx context.Context) ([]types.Filesystem, error) {
	// Output returns stdout even on a nonzero exit (e.g. one mount's privileged
	// subcommand failed while others succeeded), so parse what came back first
	// and only surface the error when nothing at all was collected. This keeps a
	// partial pool inventory rather than dropping the whole frame.
	out, err := exec.CommandContext(ctx, "sh", "-c", script).Output()
	fss := assemble(split(string(out)))
	if len(fss) == 0 && err != nil {
		return nil, fmt.Errorf("btrfs list: %w", err)
	}
	return fss, nil
}

// raw is the unparsed text of each btrfs source, keyed per mount where relevant.
type raw struct {
	mounts string
	show   string
	usage  map[string]string // mount -> `filesystem usage` text
	stats  map[string]string // mount -> `device stats` text
	bal    map[string]string // mount -> `balance status` text
}

// split carves the combined output into its sections. The leading and @@SHOW
// blocks are single; the @@USAGE/@@STATS blocks repeat, each tagged with a
// mount path, and are collected into per-mount maps.
func split(out string) raw {
	r := raw{usage: map[string]string{}, stats: map[string]string{}, bal: map[string]string{}}
	var section, mount string
	var buf []string
	flush := func() {
		text := strings.TrimSpace(strings.Join(buf, "\n"))
		switch section {
		case mMounts:
			r.mounts = text
		case mShow:
			r.show = text
		case "usage":
			r.usage[mount] = text
		case "stats":
			r.stats[mount] = text
		case "balance":
			r.bal[mount] = text
		}
		buf = nil
	}
	for _, line := range strings.Split(out, "\n") {
		switch {
		case line == mMounts:
			flush()
			section = mMounts
		case line == mShow:
			flush()
			section = mShow
		case strings.HasPrefix(line, mUsage):
			flush()
			section, mount = "usage", strings.TrimSpace(strings.TrimPrefix(line, mUsage))
		case strings.HasPrefix(line, mStats):
			flush()
			section, mount = "stats", strings.TrimSpace(strings.TrimPrefix(line, mStats))
		case strings.HasPrefix(line, mBalance):
			flush()
			section, mount = "balance", strings.TrimSpace(strings.TrimPrefix(line, mBalance))
		default:
			buf = append(buf, line)
		}
	}
	flush()
	return r
}

// assemble joins the parsed sections into Filesystems. Each fs from `show` is
// matched to a mount by intersecting its devices with the btrfs mount table,
// then enriched with that mount's usage and stats.
func assemble(r raw) []types.Filesystem {
	mounts := parseMounts(r.mounts) // device -> mount
	shown := parseShow(r.show)

	out := make([]types.Filesystem, 0, len(shown))
	for _, s := range shown {
		mount := mountFor(s.devices, mounts)
		fs := types.Filesystem{
			Mount:   mount,
			UUID:    s.uuid,
			Label:   s.label,
			Devices: s.devices,
		}
		if b, ok := r.bal[mount]; ok {
			fs.BalanceRunning, fs.BalanceDetail = ParseBalance(b)
		}
		if u, ok := r.usage[mount]; ok {
			c := parseUsage(u)
			fs.TotalBytes, fs.UsedBytes, fs.FreeBytes = c.total, c.used, c.free
			fs.RaidProfile = c.raid
		}
		if st, ok := r.stats[mount]; ok {
			fs.DevErrors = parseStats(st)
		}
		out = append(out, fs)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Mount < out[j].Mount })
	return out
}

// mountFor returns the mount whose backing device is one of the fs devices, or
// "" if the pool is not currently mounted.
func mountFor(devices []string, deviceMounts map[string]string) string {
	for _, d := range devices {
		if m, ok := deviceMounts[d]; ok {
			return m
		}
	}
	return ""
}
