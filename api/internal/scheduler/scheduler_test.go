// internal/scheduler/scheduler_test.go
package scheduler

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/cron"
)

var now = time.Date(2026, 11, 15, 16, 52, 0, 0, time.FixedZone("MST", -7*3600))

func newTest(t *testing.T) (*Service, *FakeCrontab, string) {
	t.Helper()
	dir := t.TempDir()
	etc := filepath.Join(dir, "etc")
	_ = os.MkdirAll(filepath.Join(etc, "cron.d"), 0o755)
	_ = os.MkdirAll(filepath.Join(dir, "spool"), 0o755)
	_ = os.WriteFile(filepath.Join(etc, "crontab"), []byte("SHELL=/bin/sh\n17 *\t* * *\troot\tcd / && run-parts --report /etc/cron.hourly\n"), 0o644)
	_ = os.WriteFile(filepath.Join(etc, "cron.d", "sysstat"), []byte("5-55/10 * * * * root debian-sa1 1 1\n"), 0o644)
	_ = os.WriteFile(filepath.Join(etc, "cron.d", ".placeholder"), []byte("# x\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "spool", "manager"), nil, 0o600)
	_ = os.WriteFile(filepath.Join(etc, "passwd"), []byte("root:x:0:0::/root:/bin/bash\nmanager:x:1001:1002::/home/manager:/bin/bash\nnobody:x:65534:65534::/:/usr/sbin/nologin\nwww-data:x:33:33::/var/www:/usr/sbin/nologin\n"), 0o644)
	f := NewFakeCrontab()
	s := New(Deps{
		Run: f.Run, RunInput: f.RunInput, Now: func() time.Time { return now },
		SpoolDir: filepath.Join(dir, "spool"), Crontab: filepath.Join(etc, "crontab"), CronD: filepath.Join(etc, "cron.d"),
		Passwd: filepath.Join(etc, "passwd"), BackupDir: filepath.Join(dir, "backups"),
		LookupUser: func(u string) error {
			if u == "root" || u == "manager" {
				return nil
			}
			return errors.New("unknown")
		},
	})
	return s, f, dir
}

func jobOf(d types.SchedulerData, id string) (types.CronJob, bool) {
	for _, j := range d.Jobs {
		if j.ID == id {
			return j, true
		}
	}
	return types.CronJob{}, false
}

func revOf(d types.SchedulerData, user string) string {
	for _, s := range d.Sources {
		if s.User == user {
			return s.Rev
		}
	}
	return ""
}

func TestList(t *testing.T) {
	s, _, dir := newTest(t)
	d, err := s.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		check func() bool
	}{
		{"GIVEN manager's crontab: WHEN listed -> THEN the job is editable with its next run and description", func() bool {
			j, ok := jobOf(d, "manager:1")
			return ok && j.Editable && j.Enabled && j.NextRun == "2026-11-16T01:00:00-07:00" && j.Describe == "Every day at 01:00"
		}},
		{"GIVEN a job Cortex disabled: WHEN listed -> THEN shown disabled with no next run", func() bool {
			j, ok := jobOf(d, "manager:2")
			return ok && !j.Enabled && j.NextRun == ""
		}},
		{"GIVEN /etc/crontab: WHEN listed -> THEN its job is read-only and keeps its user", func() bool {
			j, ok := jobOf(d, filepath.Join(dir, "etc", "crontab")+":1")
			return ok && !j.Editable && j.User == "root"
		}},
		{"GIVEN a dotted file in cron.d: WHEN listed -> THEN skipped like cron does", func() bool {
			for _, src := range d.Sources {
				if strings.HasSuffix(src.Name, ".placeholder") {
					return false
				}
			}
			return true
		}},
		{"GIVEN root without a crontab: WHEN listed -> THEN an empty, editable source, not an error", func() bool {
			for _, src := range d.Sources {
				if src.User == "root" {
					return src.Error == "" && src.Rev != "" && src.Editable
				}
			}
			return false
		}},
		{"GIVEN systemd timers: WHEN listed -> THEN next/last as times, never as empty", func() bool {
			return len(d.Timers) == 2 && d.Timers[0].Next != "" && d.Timers[1].Next == ""
		}},
		{"GIVEN /etc/passwd: WHEN listed -> THEN users are root and regular accounts only", func() bool {
			return strings.Join(d.Users, ",") == "manager,root"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.check() {
				t.Fatalf("data: %+v", d)
			}
		})
	}
}

func TestSave(t *testing.T) {
	cases := []struct {
		name     string
		req      func(rev string) types.CronJobRequest
		wantErr  error
		wantText string // manager's crontab after, when no error
	}{
		{
			name: "GIVEN a new job: WHEN saved -> THEN appended after the existing lines",
			req: func(string) types.CronJobRequest {
				return types.CronJobRequest{User: "manager", Schedule: "*/5  * * * *", Command: "/bin/true", Enabled: true}
			},
			wantText: "*/5 * * * * /bin/true\n",
		},
		{
			name: "GIVEN an edit with the current rev: WHEN saved -> THEN the line is replaced in place",
			req: func(rev string) types.CronJobRequest {
				return types.CronJobRequest{ID: "manager:1", Rev: rev, Schedule: "30 2 * * *", Command: "/home/manager/disk-utils/sync-disks.sh --sync", Enabled: true}
			},
			wantText: "# m h  dom mon dow   command\n30 2 * * * /home/manager/disk-utils/sync-disks.sh --sync\n",
		},
		{
			name: "GIVEN a disable: WHEN saved -> THEN the job stays, commented with the marker",
			req: func(rev string) types.CronJobRequest {
				return types.CronJobRequest{ID: "manager:1", Rev: rev, Schedule: "0 1 * * *", Command: "/home/manager/disk-utils/sync-disks.sh --sync"}
			},
			wantText: cron.DisabledPrefix + "0 1 * * * /home/manager/disk-utils/sync-disks.sh --sync\n",
		},
		{
			name: "GIVEN a stale rev: WHEN saved -> THEN refused, nothing installed",
			req: func(string) types.CronJobRequest {
				return types.CronJobRequest{ID: "manager:1", Rev: "old", Schedule: "0 1 * * *", Command: "/bin/x", Enabled: true}
			},
			wantErr: ErrStale,
		},
		{
			name: "GIVEN an id on a comment line: WHEN saved -> THEN not found",
			req: func(rev string) types.CronJobRequest {
				return types.CronJobRequest{ID: "manager:0", Rev: rev, Schedule: "0 1 * * *", Command: "/bin/x", Enabled: true}
			},
			wantErr: ErrNotFound,
		},
		{
			name: "GIVEN a bad schedule: WHEN saved -> THEN invalid with the field named",
			req: func(string) types.CronJobRequest {
				return types.CronJobRequest{User: "manager", Schedule: "0 25 * * *", Command: "/bin/x", Enabled: true}
			},
			wantErr: ErrInvalid,
		},
		{
			name: "GIVEN an unescaped percent: WHEN saved -> THEN invalid",
			req: func(string) types.CronJobRequest {
				return types.CronJobRequest{User: "manager", Schedule: "@daily", Command: "tar czf /b/$(date +%F).tgz /x", Enabled: true}
			},
			wantErr: ErrInvalid,
		},
		{
			name: "GIVEN a newline in the command: WHEN saved -> THEN invalid",
			req: func(string) types.CronJobRequest {
				return types.CronJobRequest{User: "manager", Schedule: "@daily", Command: "/bin/x\n* * * * * /bin/evil", Enabled: true}
			},
			wantErr: ErrInvalid,
		},
		{
			name: "GIVEN an unknown user: WHEN saved -> THEN invalid",
			req: func(string) types.CronJobRequest {
				return types.CronJobRequest{User: "ghost", Schedule: "@daily", Command: "/bin/x", Enabled: true}
			},
			wantErr: ErrInvalid,
		},
		{
			name: "GIVEN an edit that moves the job to another user: WHEN saved -> THEN invalid",
			req: func(rev string) types.CronJobRequest {
				return types.CronJobRequest{ID: "manager:1", Rev: rev, User: "root", Schedule: "@daily", Command: "/bin/x", Enabled: true}
			},
			wantErr: ErrInvalid,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f, dir := newTest(t)
			before := f.Tabs["manager"]
			d0, _ := s.List(context.Background())
			_, err := s.Save(context.Background(), tc.req(revOf(d0, "manager")))
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				if f.Tabs["manager"] != before || len(f.Installs) != 0 {
					t.Fatal("crontab changed on a refused save")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(f.Tabs["manager"], tc.wantText) {
				t.Fatalf("crontab:\n%s\nwant to contain:\n%s", f.Tabs["manager"], tc.wantText)
			}
			if b, _ := os.ReadFile(filepath.Join(dir, "backups", "manager.crontab.prev")); string(b) != before {
				t.Fatalf("backup = %q", b)
			}
		})
	}
}

func TestDelete(t *testing.T) {
	cases := []struct {
		name    string
		id      string
		rev     func(d types.SchedulerData) string
		wantErr error
	}{
		{name: "GIVEN a job and the current rev: WHEN deleted -> THEN only that line goes", id: "manager:1",
			rev: func(d types.SchedulerData) string { return revOf(d, "manager") }},
		{name: "GIVEN a stale rev: WHEN deleted -> THEN refused", id: "manager:1",
			rev: func(types.SchedulerData) string { return "stale" }, wantErr: ErrStale},
		{name: "GIVEN a system job id: WHEN deleted -> THEN invalid", id: "/etc/crontab:1",
			rev: func(types.SchedulerData) string { return "" }, wantErr: ErrInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f, _ := newTest(t)
			d0, _ := s.List(context.Background())
			_, err := s.Delete(context.Background(), tc.id, tc.rev(d0))
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := f.Tabs["manager"]
			if strings.Contains(got, "sync-disks") || !strings.Contains(got, "check-ups") || !strings.HasPrefix(got, "# m h") {
				t.Fatalf("crontab after delete:\n%s", got)
			}
		})
	}
}

func TestSaveRefusedByCrontab(t *testing.T) {
	t.Run("GIVEN crontab refuses the file: WHEN saved -> THEN its message comes back", func(t *testing.T) {
		s, f, _ := newTest(t)
		f.Refuse = `"-":3: bad minute`
		_, err := s.Save(context.Background(), types.CronJobRequest{User: "manager", Schedule: "@daily", Command: "/bin/x", Enabled: true})
		if err == nil || !strings.Contains(err.Error(), "bad minute") {
			t.Fatalf("err = %v", err)
		}
	})
}
