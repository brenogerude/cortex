// internal/backup/procscan.go - finds rsync copies Cortex did not start: a
// copy run by hand over SSH, or by another tool, that reads or writes a pool.
// The page shows them so a second copy is not started on top of one (two
// copies at once are what saturate the USB bus). Read-only: /proc only.
package backup

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"cortex/api/internal/types"
)

// scanRsync lists rsync process groups whose arguments name a path on one
// of roots, leaving out ownPgid (the copy Cortex runs). One entry per group:
// a local rsync is two or three processes.
func scanRsync(procDir string, roots []string, ownPgid int) []types.ExternalCopy {
	out := []types.ExternalCopy{}
	ents, err := os.ReadDir(procDir)
	if err != nil {
		return out
	}
	seen := map[int]bool{}
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := filepath.Join(procDir, e.Name())
		raw, err := os.ReadFile(filepath.Join(dir, "cmdline"))
		if err != nil || len(raw) == 0 {
			continue
		}
		args := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
		if filepath.Base(args[0]) != "rsync" || !touchesRoot(args[1:], roots) {
			continue
		}
		pgid := pid
		if st, err := os.ReadFile(filepath.Join(dir, "stat")); err == nil {
			pgid = statPgrp(string(st), pid)
		}
		if pgid == ownPgid || seen[pgid] {
			continue
		}
		seen[pgid] = true
		ec := types.ExternalCopy{PID: pgid, Command: shellQuote(args)}
		if fi, err := os.Stat(dir); err == nil {
			ec.Since = fi.ModTime().UTC().Format(time.RFC3339)
		}
		out = append(out, ec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	return out
}

// touchesRoot reports whether an argument is a path on a root (local, or
// the path part of host:path).
func touchesRoot(args []string, roots []string) bool {
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			continue
		}
		if i := strings.Index(a, ":/"); i > 0 {
			a = a[i+1:]
		}
		if !filepath.IsAbs(a) {
			continue
		}
		if rootOf(filepath.Clean(a), roots) != "" {
			return true
		}
	}
	return false
}

// statPgrp reads the process group from /proc/<pid>/stat. The command name
// field may hold spaces and parentheses, so fields count from the last ')':
// state, ppid, pgrp.
func statPgrp(stat string, fallback int) int {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return fallback
	}
	f := strings.Fields(stat[i+1:])
	if len(f) < 3 {
		return fallback
	}
	if n, err := strconv.Atoi(f[2]); err == nil {
		return n
	}
	return fallback
}
