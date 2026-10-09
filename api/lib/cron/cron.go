// api/lib/cron/cron.go - crontab text: parse lines, validate and describe
// schedules, compute the next run, and the crontab(1) argv. Pure except for
// the argv builders, which the caller runs.
package cron

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"cortex/api/lib/sudo"
)

// ListArgv prints one user's crontab. crontab exits 1 with "no crontab for
// <user>" when the user has none.
func ListArgv(user string) []string { return []string{"crontab", "-l", "-u", user} }

// InstallArgv replaces one user's crontab with stdin. crontab checks the
// syntax and refuses a bad file, leaving the old one in place.
func InstallArgv(user string) []string { return []string{"crontab", "-u", user, "-"} }

// NoCrontab reports whether crontab -l failed only because the user has none.
func NoCrontab(out string) bool { return strings.Contains(out, "no crontab for") }

// DisabledPrefix comments out a job Cortex disabled, so it can be turned back
// on exactly as it was. Plain comments are never treated as jobs.
const DisabledPrefix = "#cortex-disabled# "

// Kind is what a crontab line holds.
type Kind int

const (
	Other Kind = iota // blank, comment, or anything cron would not run
	Env               // NAME=value
	Job               // schedule [user] command
)

// Line is one parsed crontab line.
type Line struct {
	Kind     Kind
	Enabled  bool   // Job only: false when commented out with DisabledPrefix
	Schedule string // Job only: the five fields or an @macro
	User     string // Job only, system crontabs only
	Command  string // Job only
}

var envRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\s*=`)

// ParseLine reads one line. withUser is true for /etc/crontab and
// /etc/cron.d, whose jobs carry a user field after the schedule.
func ParseLine(raw string, withUser bool) Line {
	s := strings.TrimSpace(raw)
	enabled := true
	if strings.HasPrefix(s, DisabledPrefix) {
		s, enabled = strings.TrimSpace(strings.TrimPrefix(s, DisabledPrefix)), false
	}
	if s == "" || (enabled && strings.HasPrefix(s, "#")) {
		return Line{Kind: Other}
	}
	if enabled && envRe.MatchString(s) {
		return Line{Kind: Env}
	}
	f := strings.Fields(s)
	n := 5
	if strings.HasPrefix(s, "@") {
		n = 1
	}
	if withUser {
		n++
	}
	if len(f) <= n {
		return Line{Kind: Other}
	}
	sched := strings.Join(f[:min(len(f), 5)], " ")
	if strings.HasPrefix(s, "@") {
		sched = f[0]
	}
	if _, err := ParseSchedule(sched); err != nil {
		return Line{Kind: Other}
	}
	l := Line{Kind: Job, Enabled: enabled, Schedule: sched}
	if withUser {
		l.User = f[n-1]
	}
	// The command is the rest of the line verbatim (inner spacing kept).
	rest := s
	for i := 0; i < n; i++ {
		rest = strings.TrimLeft(rest, " \t")
		if j := strings.IndexAny(rest, " \t"); j >= 0 {
			rest = rest[j:]
		}
	}
	l.Command = strings.TrimSpace(rest)
	return l
}

// FormatJob renders a user-crontab job line.
func FormatJob(schedule, command string, enabled bool) string {
	line := schedule + " " + command
	if !enabled {
		return DisabledPrefix + line
	}
	return line
}

// macros are Vixie cron's shorthands. @reboot has no time; it runs at boot.
var macros = map[string]string{
	"@yearly": "0 0 1 1 *", "@annually": "0 0 1 1 *", "@monthly": "0 0 1 * *",
	"@weekly": "0 0 * * 0", "@daily": "0 0 * * *", "@midnight": "0 0 * * *", "@hourly": "0 * * * *",
}

type spec struct {
	name     string
	min, max int
	names    []string // index = value, for month (from 1) and weekday (from 0)
}

var fields = []spec{
	{"minute", 0, 59, nil},
	{"hour", 0, 23, nil},
	{"day of month", 1, 31, nil},
	{"month", 1, 12, []string{"", "jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}},
	{"day of week", 0, 7, []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}},
}

// Schedule is a parsed schedule: one bit set per allowed value.
type Schedule struct {
	Reboot           bool
	sets             [5]uint64
	domStar, dowStar bool
}

// ParseSchedule validates five cron fields or an @macro. The error names the
// field and the problem, so it can be shown as-is.
func ParseSchedule(s string) (Schedule, error) {
	s = strings.TrimSpace(s)
	if s == "@reboot" {
		return Schedule{Reboot: true}, nil
	}
	if strings.HasPrefix(s, "@") {
		m, ok := macros[strings.ToLower(s)]
		if !ok {
			return Schedule{}, fmt.Errorf("unknown shorthand %s (use @hourly, @daily, @weekly, @monthly, @yearly or @reboot)", s)
		}
		s = m
	}
	parts := strings.Fields(s)
	if len(parts) != 5 {
		return Schedule{}, fmt.Errorf("a schedule has 5 fields (minute hour day-of-month month day-of-week), got %d", len(parts))
	}
	var sc Schedule
	for i, p := range parts {
		bits, err := parseField(p, fields[i])
		if err != nil {
			return Schedule{}, fmt.Errorf("%s: %w", fields[i].name, err)
		}
		sc.sets[i] = bits
	}
	if sc.sets[4]&(1<<7) != 0 { // 7 is Sunday too
		sc.sets[4] |= 1
	}
	sc.domStar = strings.HasPrefix(parts[2], "*")
	sc.dowStar = strings.HasPrefix(parts[4], "*")
	return sc, nil
}

func parseValue(v string, f spec) (int, error) {
	if n, err := strconv.Atoi(v); err == nil {
		if n < f.min || n > f.max {
			return 0, fmt.Errorf("%d is outside %d-%d", n, f.min, f.max)
		}
		return n, nil
	}
	for i, name := range f.names {
		if name != "" && strings.EqualFold(v, name) {
			return i, nil
		}
	}
	return 0, fmt.Errorf("%q is not a number", v)
}

func parseField(p string, f spec) (uint64, error) {
	var bits uint64
	for _, item := range strings.Split(p, ",") {
		rng, stepS, hasStep := strings.Cut(item, "/")
		step := 1
		if hasStep {
			n, err := strconv.Atoi(stepS)
			if err != nil || n < 1 || n > f.max {
				return 0, fmt.Errorf("step %q must be a number from 1 to %d", stepS, f.max)
			}
			step = n
		}
		lo, hi := f.min, f.max
		switch {
		case rng == "*":
		case strings.Contains(rng, "-"):
			a, b, _ := strings.Cut(rng, "-")
			var err error
			if lo, err = parseValue(a, f); err != nil {
				return 0, err
			}
			if hi, err = parseValue(b, f); err != nil {
				return 0, err
			}
			if lo > hi {
				return 0, fmt.Errorf("range %s runs backwards", rng)
			}
		default:
			v, err := parseValue(rng, f)
			if err != nil {
				return 0, err
			}
			lo, hi = v, v
			if hasStep {
				hi = f.max
			}
		}
		for v := lo; v <= hi; v += step {
			bits |= 1 << uint(v)
		}
	}
	return bits, nil
}

func (s Schedule) has(i, v int) bool { return s.sets[i]&(1<<uint(v)) != 0 }

// dayMatches applies cron's day rule: when both day fields are restricted a
// day matching either one runs; otherwise both must match.
func (s Schedule) dayMatches(t time.Time) bool {
	dom, dow := s.has(2, t.Day()), s.has(4, int(t.Weekday()))
	if !s.domStar && !s.dowStar {
		return dom || dow
	}
	return dom && dow
}

// Next is the first run strictly after `after`, in after's location. false
// for @reboot or a schedule that never fires (e.g. 30 February).
func (s Schedule) Next(after time.Time) (time.Time, bool) {
	if s.Reboot {
		return time.Time{}, false
	}
	loc := after.Location()
	start := after.Truncate(time.Minute).Add(time.Minute)
	day := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, loc)
	for d := 0; d < 366*5; d++ {
		t := day.AddDate(0, 0, d)
		if !s.has(3, int(t.Month())) || !s.dayMatches(t) {
			continue
		}
		for h := 0; h < 24; h++ {
			if !s.has(1, h) {
				continue
			}
			for m := 0; m < 60; m++ {
				if !s.has(0, m) {
					continue
				}
				c := time.Date(t.Year(), t.Month(), t.Day(), h, m, 0, 0, loc)
				if !c.Before(start) && c.Day() == t.Day() {
					return c, true
				}
			}
		}
	}
	return time.Time{}, false
}

var dayNames = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}

// Describe says a schedule in words for the common shapes, or "" when the
// raw fields say it better.
func Describe(schedule string) string {
	s := strings.TrimSpace(schedule)
	switch strings.ToLower(s) {
	case "@reboot":
		return "At every boot"
	case "@hourly":
		return "Every hour"
	case "@daily", "@midnight":
		return "Every day at 00:00"
	case "@weekly":
		return "Every Sunday at 00:00"
	case "@monthly":
		return "On the 1st of every month at 00:00"
	case "@yearly", "@annually":
		return "Every 1 January at 00:00"
	}
	f := strings.Fields(s)
	if len(f) != 5 {
		return ""
	}
	num := func(v string) (int, bool) { n, err := strconv.Atoi(v); return n, err == nil }
	min, minOK := num(f[0])
	hour, hourOK := num(f[1])
	at := fmt.Sprintf("%02d:%02d", hour, min)
	rest := strings.Join(f[2:], " ")
	switch {
	case s == "* * * * *":
		return "Every minute"
	case strings.HasPrefix(f[0], "*/") && f[1] == "*" && rest == "* * *":
		return "Every " + strings.TrimPrefix(f[0], "*/") + " minutes"
	case minOK && f[1] == "*" && rest == "* * *":
		return fmt.Sprintf("Every hour at minute %d", min)
	case minOK && strings.HasPrefix(f[1], "*/") && rest == "* * *":
		return fmt.Sprintf("Every %s hours at minute %d", strings.TrimPrefix(f[1], "*/"), min)
	case minOK && hourOK && rest == "* * *":
		return "Every day at " + at
	case minOK && hourOK && f[2] == "*" && f[3] == "*":
		if d, ok := num(f[4]); ok && d >= 0 && d <= 7 {
			return "Every " + dayNames[d] + " at " + at
		}
		if f[4] == "1-5" {
			return "Weekdays at " + at
		}
	case minOK && hourOK && f[3] == "*" && f[4] == "*":
		if d, ok := num(f[2]); ok {
			return fmt.Sprintf("On day %d of every month at %s", d, at)
		}
	}
	return ""
}

// RunInput runs argv (through sudo -n, like the other mutating adapters) with
// stdin, returning combined output.
func RunInput(ctx context.Context, argv []string, stdin string) (string, error) {
	cmd := exec.CommandContext(ctx, "sudo", append([]string{"-n"}, argv...)...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	text := sudo.Clean(out)
	if err != nil {
		return text, fmt.Errorf("%s: %w", strings.Join(argv, " "), err)
	}
	return text, nil
}
