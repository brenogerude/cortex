// internal/backup/rsync.go - the rsync command lines and the reading of
// rsync's progress output. Pure: nothing here runs a command.
package backup

import (
	"regexp"
	"strconv"
	"strings"

	"cortex/api/internal/types"
)

// Pacing is what a run is wrapped in so it never starves the server: the idle
// I/O class (when ionice exists and the job asks for it) and the lowest CPU
// priority.
type Pacing struct {
	Ionice bool // ionice is installed
	Nice   bool // nice is installed
}

func (p Pacing) prefix(idleIO bool) []string {
	var out []string
	if idleIO && p.Ionice {
		out = append(out, "ionice", "-c3")
	}
	if p.Nice {
		out = append(out, "nice", "-n", "19")
	}
	return out
}

// rsyncBase is shared by backups and restores:
//
//	-a                 permissions, owners, times, symlinks as symlinks
//	-H                 hard links stay hard links
//	--numeric-ids      owners by number, so a restore never remaps them
//	--partial          a cancelled big file resumes instead of restarting
//	--no-inc-recursive counts every file first, so the percentage is real
//	--info=progress2   one overall progress line (read by parseProgress)
//	--info=name1       each file name as it is copied (the live log)
//	--info=stats2      the closing summary, kept in the run log
//	-h                 human-readable sizes and rates
//	--bwlimit=N        the job's rate cap, KB/s
//	--fsync            each file flushed as it lands (job option)
func rsyncBase(pc types.BackupPacing) []string {
	argv := []string{"rsync", "-aH", "--numeric-ids", "--partial", "--no-inc-recursive",
		"--info=progress2,stats2,name1", "-h"}
	if pc.BwLimitKBps > 0 {
		argv = append(argv, "--bwlimit="+strconv.Itoa(pc.BwLimitKBps))
	}
	if pc.Fsync {
		argv = append(argv, "--fsync")
	}
	return argv
}

// BackupArgv copies every source into target. A source without a trailing
// slash lands in target/<its name>, which is what the restore side relies
// on. Mirror adds --delete, which only ever deletes inside those
// target/<name> copies, never anything else in target.
func BackupArgv(p Pacing, pc types.BackupPacing, mirror bool, sources []string, target string) []string {
	argv := append(p.prefix(pc.IdleIO), rsyncBase(pc)...)
	if mirror {
		argv = append(argv, "--delete")
	}
	argv = append(argv, sources...)
	return append(argv, strings.TrimSuffix(target, "/")+"/")
}

// RestoreArgv copies items (files or folders, no trailing slash) into dest.
// keepExisting skips files already at the destination. A restore never
// deletes anything.
func RestoreArgv(p Pacing, pc types.BackupPacing, keepExisting bool, items []string, dest string) []string {
	argv := append(p.prefix(pc.IdleIO), rsyncBase(pc)...)
	if keepExisting {
		argv = append(argv, "--ignore-existing")
	}
	argv = append(argv, items...)
	return append(argv, strings.TrimSuffix(dest, "/")+"/")
}

// progress2 lines look like
//
//	"    1.23G  45%   12.34MB/s    0:01:02 (xfr#12, to-chk=10/345)"
var progressRe = regexp.MustCompile(`^\s*([\d.,]+[A-Za-z]*)\s+(\d{1,3})%\s+([\d.,]+[A-Za-z]+/s)\s`)

// Progress is one parsed progress line.
type Progress struct {
	Done    string
	Percent int
	Rate    string
}

// parseProgress reads one --info=progress2 line.
func parseProgress(line string) (Progress, bool) {
	m := progressRe.FindStringSubmatch(line)
	if m == nil {
		return Progress{}, false
	}
	pct, _ := strconv.Atoi(m[2])
	return Progress{Done: m[1], Percent: min(pct, 100), Rate: m[3]}, true
}

// exitMessage explains the rsync exit codes a server actually hits.
func exitMessage(code int) string {
	switch code {
	case 1:
		return "rsync refused the options (exit 1)"
	case 3:
		return "a source or the destination could not be used (exit 3)"
	case 11:
		return "a file could not be written: is the destination disk full or read-only? (exit 11)"
	case 12:
		return "the transfer stream broke (exit 12)"
	case 20:
		return "cancelled (exit 20)"
	case 23:
		return "some files could not be copied; see the log (exit 23)"
	case 24:
		return "some source files vanished while copying (exit 24)"
	case 30:
		return "timed out waiting for the disk (exit 30)"
	}
	return "rsync failed (exit " + strconv.Itoa(code) + ")"
}

// shellQuote renders argv for the run's Command line (display only; argv is
// never handed to a shell).
func shellQuote(argv []string) string {
	out := make([]string, len(argv))
	for i, a := range argv {
		if a != "" && strings.IndexFunc(a, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./=,:+%@", r))
		}) < 0 {
			out[i] = a
			continue
		}
		out[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(out, " ")
}
