// api/lib/cron/cron_test.go
package cron

import (
	"strings"
	"testing"
	"time"
)

func TestParseSchedule(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		wantErr string
	}{
		{name: "GIVEN five plain fields: WHEN parsed -> THEN valid", in: "0 1 * * *"},
		{name: "GIVEN lists, ranges and steps: WHEN parsed -> THEN valid", in: "*/15 8-18/2 1,15 jan-jun mon-fri"},
		{name: "GIVEN Sunday as 7: WHEN parsed -> THEN valid", in: "0 0 * * 7"},
		{name: "GIVEN a macro: WHEN parsed -> THEN valid", in: "@daily"},
		{name: "GIVEN @reboot: WHEN parsed -> THEN valid", in: "@reboot"},
		{name: "GIVEN four fields: WHEN parsed -> THEN the field count is named", in: "0 1 * *", wantErr: "5 fields"},
		{name: "GIVEN minute 60: WHEN parsed -> THEN the field and range are named", in: "60 * * * *", wantErr: "minute: 60 is outside 0-59"},
		{name: "GIVEN a backwards range: WHEN parsed -> THEN refused", in: "0 5-1 * * *", wantErr: "runs backwards"},
		{name: "GIVEN step 0: WHEN parsed -> THEN refused", in: "*/0 * * * *", wantErr: "step"},
		{name: "GIVEN a word in the hour field: WHEN parsed -> THEN refused", in: "0 noon * * *", wantErr: "hour"},
		{name: "GIVEN an unknown macro: WHEN parsed -> THEN refused", in: "@sometimes", wantErr: "unknown shorthand"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseSchedule(tc.in)
			if tc.wantErr == "" && err != nil {
				t.Fatalf("err = %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestNext(t *testing.T) {
	loc := time.FixedZone("MST", -7*3600)
	from := time.Date(2026, 11, 15, 16, 52, 30, 0, loc) // a Sunday
	cases := []struct {
		name  string
		sched string
		want  string // "" = never
	}{
		{name: "GIVEN daily at 01:00: WHEN after 16:52 -> THEN tomorrow 01:00", sched: "0 1 * * *", want: "2026-11-16T01:00:00-07:00"},
		{name: "GIVEN every 10 minutes: WHEN at 16:52:30 -> THEN 17:00", sched: "*/10 * * * *", want: "2026-11-15T17:00:00-07:00"},
		{name: "GIVEN every minute: WHEN mid-minute -> THEN the next whole minute", sched: "* * * * *", want: "2026-11-15T16:53:00-07:00"},
		{name: "GIVEN weekdays 09:00: WHEN on Sunday -> THEN Monday", sched: "0 9 * * 1-5", want: "2026-11-16T09:00:00-07:00"},
		{name: "GIVEN day 1 OR Friday (both restricted): WHEN on the 15th -> THEN the next Friday", sched: "0 0 1 * fri", want: "2026-11-20T00:00:00-07:00"},
		{name: "GIVEN 31 February: WHEN computed -> THEN never", sched: "0 0 31 2 *", want: ""},
		{name: "GIVEN @reboot: WHEN computed -> THEN no time", sched: "@reboot", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sc, err := ParseSchedule(tc.sched)
			if err != nil {
				t.Fatal(err)
			}
			got, ok := sc.Next(from)
			if tc.want == "" {
				if ok {
					t.Fatalf("next = %v, want never", got)
				}
				return
			}
			if !ok || got.Format(time.RFC3339) != tc.want {
				t.Fatalf("next = %v (%v), want %s", got.Format(time.RFC3339), ok, tc.want)
			}
		})
	}
}

func TestParseLine(t *testing.T) {
	cases := []struct {
		name     string
		in       string
		withUser bool
		want     Line
	}{
		{name: "GIVEN a user job: WHEN parsed -> THEN schedule and verbatim command",
			in: "0   1 * * * /home/manager/sync.sh  --sync", want: Line{Kind: Job, Enabled: true, Schedule: "0 1 * * *", Command: "/home/manager/sync.sh  --sync"}},
		{name: "GIVEN a system job: WHEN parsed with user -> THEN the user field is split off",
			in: "17 *\t* * *\troot\tcd / && run-parts --report /etc/cron.hourly", withUser: true,
			want: Line{Kind: Job, Enabled: true, Schedule: "17 * * * *", User: "root", Command: "cd / && run-parts --report /etc/cron.hourly"}},
		{name: "GIVEN a macro job: WHEN parsed -> THEN one schedule field",
			in: "@reboot /usr/bin/thing", want: Line{Kind: Job, Enabled: true, Schedule: "@reboot", Command: "/usr/bin/thing"}},
		{name: "GIVEN a job Cortex disabled: WHEN parsed -> THEN a job, not enabled",
			in: DisabledPrefix + "*/30 * * * * /bin/x", want: Line{Kind: Job, Schedule: "*/30 * * * *", Command: "/bin/x"}},
		{name: "GIVEN a plain commented job: WHEN parsed -> THEN only a comment",
			in: "# 0 5 * * 1 tar -zcf /var/backups/home.tgz /home/", want: Line{Kind: Other}},
		{name: "GIVEN an env line: WHEN parsed -> THEN env", in: "MAILTO=admin", want: Line{Kind: Env}},
		{name: "GIVEN a schedule with no command: WHEN parsed -> THEN not a job", in: "0 1 * * *", want: Line{Kind: Other}},
		{name: "GIVEN an invalid schedule: WHEN parsed -> THEN not a job", in: "99 1 * * * /bin/x", want: Line{Kind: Other}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ParseLine(tc.in, tc.withUser); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestDescribe(t *testing.T) {
	cases := []struct{ in, want string }{
		{"0 1 * * *", "Every day at 01:00"},
		{"*/10 * * * *", "Every 10 minutes"},
		{"5 * * * *", "Every hour at minute 5"},
		{"0 9 * * 1-5", "Weekdays at 09:00"},
		{"47 6 * * 7", "Every Sunday at 06:47"},
		{"52 6 1 * *", "On day 1 of every month at 06:52"},
		{"@reboot", "At every boot"},
		{"5-55/10 * * * *", ""},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.in+": WHEN described -> THEN "+tc.want, func(t *testing.T) {
			if got := Describe(tc.in); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
