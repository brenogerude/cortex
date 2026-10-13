package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"cortex/api/internal/types"
)

// rig is two fake pools (data and backup) in a temp dir.
type rig struct {
	dir, data, bak string
	s              *Service
	now            time.Time
	sigMu          sync.Mutex
	sigs           []string // signals sent, as STOP or CONT
}

func (r *rig) signals() string {
	r.sigMu.Lock()
	defer r.sigMu.Unlock()
	return strings.Join(r.sigs, ",")
}

func newRig(t *testing.T, stream StreamFunc) *rig {
	t.Helper()
	dir := t.TempDir()
	r := &rig{dir: dir, data: filepath.Join(dir, "mnt", "DATA"), bak: filepath.Join(dir, "mnt", "BACKUP"),
		now: time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)}
	for _, p := range []string{r.data, r.bak} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	real := stream == nil
	if real {
		stream = (&Detached{Dir: filepath.Join(dir, "runs"), Poll: 10 * time.Millisecond}).Stream
	}
	r.s = New(Deps{
		Stream:    stream,
		Roots:     func(context.Context) []string { return []string{r.data, r.bak} },
		LookPath:  func(n string) bool { _, err := exec.LookPath(n); return err == nil },
		Now:       func() time.Time { return r.now },
		Loc:       time.UTC,
		StateFile: filepath.Join(dir, "state", "backups.json"),
		ProcDir:   filepath.Join(dir, "no-proc"),
		// Never signal a real process group from a test.
		Signal: func(pgid int, sig syscall.Signal) error {
			r.sigMu.Lock()
			defer r.sigMu.Unlock()
			r.sigs = append(r.sigs, map[syscall.Signal]string{syscall.SIGSTOP: "STOP", syscall.SIGCONT: "CONT"}[sig])
			return nil
		},
	})
	if real {
		r.s.d.Signal = func(pgid int, sig syscall.Signal) error { return syscall.Kill(-pgid, sig) }
	} else {
		r.s.d.Probe = func(string) error { return nil } // a fake copy needs no disk check
	}
	return r
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

func (r *rig) job(mode string) types.BackupJobRequest {
	return types.BackupJobRequest{Name: "Photos", Sources: []string{filepath.Join(r.data, "Photos")},
		Target: filepath.Join(r.bak, "nightly"), Mode: mode, Pacing: types.BackupPacing{BwLimitKBps: 50000, IdleIO: true, Fsync: true},
		Schedule: types.BackupSchedule{Frequency: "weekly", Weekday: 0, Hour: 3}, Enabled: true}
}

// rsyncProgress2 reports whether the local rsync is 3.1+ (macOS ships
// openrsync, which has no --info=progress2).
func rsyncProgress2(t *testing.T) {
	out, err := exec.Command("rsync", "--version").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "rsync  version 3.") {
		t.Skip("needs rsync 3.x on PATH")
	}
}

// TestBackupMirrorAndRestore runs real rsync end to end: an incremental
// copy keeps a file deleted at the source, a mirror drops it, and a restore
// brings a deleted file back to its original place, or into another folder.
func TestBackupMirrorAndRestore(t *testing.T) {
	rsyncProgress2(t)
	r := newRig(t, nil)
	src := filepath.Join(r.data, "Photos")
	write(t, filepath.Join(src, "2024", "a.jpg"), "A")
	write(t, filepath.Join(src, "b.jpg"), "B")

	d, err := r.s.Save(context.Background(), r.job("incremental"))
	if err != nil {
		t.Fatal(err)
	}
	id := d.Jobs[0].ID
	run := func() types.BackupRun {
		t.Helper()
		if _, err := r.s.RunNow(context.Background(), id); err != nil {
			t.Fatal(err)
		}
		r.s.wait()
		got := r.s.Data(context.Background()).Runs[0]
		if got.State != "ok" {
			t.Fatalf("run %s: %s\n%s", got.State, got.Error, strings.Join(got.Log, "\n"))
		}
		return got
	}
	first := run()
	copied := filepath.Join(r.bak, "nightly", "Photos")
	if read(t, filepath.Join(copied, "2024", "a.jpg")) != "A" || read(t, filepath.Join(copied, "b.jpg")) != "B" {
		t.Fatal("backup did not copy the tree into target/Photos")
	}
	if first.Percent != 100 || !strings.Contains(first.Command, "--bwlimit=50000 --fsync") {
		t.Fatalf("run = %+v", first)
	}

	// Incremental keeps what the source lost.
	if err := os.Remove(filepath.Join(src, "b.jpg")); err != nil {
		t.Fatal(err)
	}
	run()
	if !exists(filepath.Join(copied, "b.jpg")) {
		t.Fatal("incremental deleted a file from the backup")
	}

	// Restore it to its original place.
	if _, err := r.s.Restore(context.Background(), types.RestoreRequest{JobID: id, Paths: []string{filepath.Join(copied, "b.jpg")}}); err != nil {
		t.Fatal(err)
	}
	r.s.wait()
	if got := r.s.Data(context.Background()).Runs[0]; got.Kind != "restore" || got.State != "ok" {
		t.Fatalf("restore = %+v", got)
	}
	if read(t, filepath.Join(src, "b.jpg")) != "B" {
		t.Fatal("restore did not bring b.jpg back to Photos/")
	}

	// A folder restored into another folder keeps its name.
	other := filepath.Join(r.data, "restored")
	if _, err := r.s.Restore(context.Background(), types.RestoreRequest{JobID: id, Paths: []string{filepath.Join(copied, "2024")}, Destination: other}); err != nil {
		t.Fatal(err)
	}
	r.s.wait()
	if read(t, filepath.Join(other, "2024", "a.jpg")) != "A" {
		t.Fatal("restore to another folder missed 2024/a.jpg")
	}

	// Mirror drops what the source lost, and only inside its own copy.
	write(t, filepath.Join(r.bak, "nightly", "keep-me.txt"), "other data")
	if err := os.Remove(filepath.Join(src, "b.jpg")); err != nil {
		t.Fatal(err)
	}
	j := r.job("mirror")
	j.ID = id
	if _, err := r.s.Save(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	run()
	if exists(filepath.Join(copied, "b.jpg")) {
		t.Fatal("mirror kept a file deleted at the source")
	}
	if !exists(filepath.Join(r.bak, "nightly", "keep-me.txt")) {
		t.Fatal("mirror deleted something outside target/Photos")
	}
}

func TestValidateRefusesUnsafeJobs(t *testing.T) {
	r := newRig(t, func(context.Context, string, []string, func(string), func(int)) error { return nil })
	write(t, filepath.Join(r.data, "Photos", "x"), "x")
	write(t, filepath.Join(r.bak, "Photos", "y"), "y")
	write(t, filepath.Join(r.dir, "outside", "z"), "z")
	if err := os.Symlink(filepath.Join(r.dir, "outside"), filepath.Join(r.data, "escape")); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		edit func(j *types.BackupJobRequest)
		want string
	}{
		{"source off the pools", func(j *types.BackupJobRequest) { j.Sources = []string{"/etc"} }, "not on a mounted pool"},
		{"relative source", func(j *types.BackupJobRequest) { j.Sources = []string{"Photos"} }, "not an absolute path"},
		{"missing source", func(j *types.BackupJobRequest) { j.Sources = []string{filepath.Join(r.data, "nope")} }, "does not exist"},
		{"target inside source", func(j *types.BackupJobRequest) { j.Target = filepath.Join(r.data, "Photos", "bak") }, "inside the source"},
		{"source inside target", func(j *types.BackupJobRequest) {
			j.Sources = []string{filepath.Join(r.bak, "Photos")}
			j.Target = r.bak
		}, "inside the target"},
		{"two sources with one name", func(j *types.BackupJobRequest) {
			j.Sources = []string{filepath.Join(r.data, "Photos"), filepath.Join(r.bak, "Photos")}
			j.Target = filepath.Join(r.bak, "t")
		}, "both called"},
		{"symlink escape", func(j *types.BackupJobRequest) { j.Sources = []string{filepath.Join(r.data, "escape", "z")} }, "not on a mounted pool"},
		{"dot-dot escape", func(j *types.BackupJobRequest) { j.Sources = []string{r.data + "/../../outside"} }, "not on a mounted pool"},
		{"bad mode", func(j *types.BackupJobRequest) { j.Mode = "sync" }, "mode must be"},
		{"negative bandwidth", func(j *types.BackupJobRequest) { j.Pacing.BwLimitKBps = -1 }, "bandwidth"},
		{"rest longer than a day", func(j *types.BackupJobRequest) { j.Pacing.RestMinutes = 1441 }, "rest periods"},
		{"day 31", func(j *types.BackupJobRequest) { j.Schedule = types.BackupSchedule{Frequency: "monthly", Day: 31} }, "1-28"},
		{"daily", func(j *types.BackupJobRequest) { j.Schedule.Frequency = "daily" }, "frequency"},
		{"empty name", func(j *types.BackupJobRequest) { j.Name = " " }, "name"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			j := r.job("incremental")
			c.edit(&j)
			_, err := r.s.Save(context.Background(), j)
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
		})
	}
	if d := r.s.Data(context.Background()); len(d.Jobs) != 0 {
		t.Fatalf("a refused job was saved: %+v", d.Jobs)
	}
}

func TestArgvIsThrottled(t *testing.T) {
	p := Pacing{Ionice: true, Nice: true}
	got := strings.Join(BackupArgv(p, DefaultPacing, true, []string{"/mnt/A/x", "/mnt/A/y"}, "/mnt/B/t"), " ")
	want := "ionice -c3 nice -n 19 rsync -aH --numeric-ids --partial --no-inc-recursive --info=progress2,stats2,name1 -h --bwlimit=25600 --delete /mnt/A/x /mnt/A/y /mnt/B/t/"
	if got != want {
		t.Fatalf("backup argv\n got %s\nwant %s", got, want)
	}
	got = strings.Join(RestoreArgv(p, types.BackupPacing{Fsync: true}, true, []string{"/mnt/B/t/x/f"}, "/mnt/A/x"), " ")
	want = "nice -n 19 rsync -aH --numeric-ids --partial --no-inc-recursive --info=progress2,stats2,name1 -h --fsync --ignore-existing /mnt/B/t/x/f /mnt/A/x/"
	if got != want {
		t.Fatalf("restore argv\n got %s\nwant %s", got, want)
	}
	if strings.Contains(got, "--delete") {
		t.Fatal("a restore must never delete")
	}
}

func TestParseProgress(t *testing.T) {
	cases := []struct {
		line string
		ok   bool
		want Progress
	}{
		{"      1.23G  45%   12.34MB/s    0:01:02 (xfr#12, to-chk=10/345)", true, Progress{"1.23G", 45, "12.34MB/s"}},
		{"              0   0%    0.00kB/s    0:00:00 (xfr#0, to-chk=0/3)", true, Progress{"0", 0, "0.00kB/s"}},
		{"         32,768 100%   31.25MB/s    0:00:00 (xfr#2, to-chk=0/4)", true, Progress{"32,768", 100, "31.25MB/s"}},
		{"Number of files: 4 (reg: 2, dir: 2)", false, Progress{}},
		{"rsync: [sender] link_stat \"/x\" failed: No such file or directory (2)", false, Progress{}},
	}
	for _, c := range cases {
		got, ok := parseProgress(c.line)
		if ok != c.ok || got != c.want {
			t.Errorf("parseProgress(%q) = %+v %v, want %+v %v", c.line, got, ok, c.want, c.ok)
		}
	}
}

func TestNextSlot(t *testing.T) {
	at := func(s string) time.Time { v, _ := time.Parse("2006-01-02 15:04", s); return v }
	// 2026-11-17 is a Tuesday.
	cases := []struct {
		name     string
		sc       types.BackupSchedule
		ref      string
		afterRun bool
		want     string
	}{
		{"weekly later this week", types.BackupSchedule{Frequency: "weekly", Weekday: 6, Hour: 3}, "2026-11-17 10:00", false, "2026-11-21 03:00"},
		{"weekly same day, time passed", types.BackupSchedule{Frequency: "weekly", Weekday: 2, Hour: 3}, "2026-11-17 10:00", false, "2026-11-24 03:00"},
		{"weekly same day, time ahead", types.BackupSchedule{Frequency: "weekly", Weekday: 2, Hour: 23, Minute: 30}, "2026-11-17 10:00", false, "2026-11-17 23:30"},
		{"biweekly first run is next week slot", types.BackupSchedule{Frequency: "biweekly", Weekday: 6, Hour: 3}, "2026-11-17 10:00", false, "2026-11-21 03:00"},
		{"biweekly after a run skips a week", types.BackupSchedule{Frequency: "biweekly", Weekday: 6, Hour: 3}, "2026-11-21 03:00", true, "2026-12-05 03:00"},
		{"monthly this month", types.BackupSchedule{Frequency: "monthly", Day: 28, Hour: 2}, "2026-11-17 10:00", false, "2026-11-28 02:00"},
		{"monthly rolls the year", types.BackupSchedule{Frequency: "monthly", Day: 1, Hour: 2}, "2026-12-05 10:00", false, "2027-01-01 02:00"},
		{"manual never", types.BackupSchedule{Frequency: "manual"}, "2026-11-17 10:00", false, "0001-01-01 00:00"},
	}
	for _, c := range cases {
		got := nextSlot(c.sc, at(c.ref), c.afterRun, time.UTC)
		if got.Format("2006-01-02 15:04") != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got.Format("2006-01-02 15:04"), c.want)
		}
	}
}

// fakeRsync records argv and lets a test hold a run open.
type fakeRsync struct {
	mu    sync.Mutex
	argvs [][]string
	hold  chan struct{}
	lines []string
	err   error
}

func (f *fakeRsync) stream(ctx context.Context, _ string, argv []string, line func(string), started func(int)) error {
	f.mu.Lock()
	f.argvs = append(f.argvs, argv)
	f.mu.Unlock()
	if started != nil {
		started(4242)
	}
	for _, l := range f.lines {
		line(l)
	}
	if f.hold != nil {
		select {
		case <-f.hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return f.err
}

type exitErr int

func (e exitErr) Error() string { return "exit status" }
func (e exitErr) ExitCode() int { return int(e) }

func TestScheduledRunsOncePerSlot(t *testing.T) {
	f := &fakeRsync{}
	r := newRig(t, f.stream)
	write(t, filepath.Join(r.data, "Photos", "x"), "x")
	if _, err := r.s.Save(context.Background(), r.job("incremental")); err != nil {
		t.Fatal(err)
	}
	// Saved Tuesday 10:00, weekly on Sunday 03:00.
	if next := r.s.Data(context.Background()).Jobs[0].NextRun; next != "2026-11-22T03:00:00Z" {
		t.Fatalf("nextRun = %s", next)
	}
	ticks := func(at string) {
		r.now, _ = time.Parse(time.RFC3339, at)
		r.s.Tick(context.Background())
		r.s.wait()
	}
	ticks("2026-11-22T02:59:00Z")
	ticks("2026-11-22T03:00:30Z")
	ticks("2026-11-22T03:01:00Z")
	ticks("2026-11-28T12:00:00Z")
	if len(f.argvs) != 1 {
		t.Fatalf("runs = %d, want 1", len(f.argvs))
	}
	// Off for three slots: one catch-up run, then back on schedule.
	ticks("2026-12-20T09:00:00Z")
	ticks("2026-12-20T09:01:00Z")
	if len(f.argvs) != 2 {
		t.Fatalf("runs = %d, want 2 (one catch-up)", len(f.argvs))
	}
	d := r.s.Data(context.Background())
	if d.Jobs[0].NextRun != "2026-12-27T03:00:00Z" || d.Runs[0].Trigger != "schedule" {
		t.Fatalf("after catch-up: next %s, last %+v", d.Jobs[0].NextRun, d.Runs[0])
	}
}

func TestOneRunAtATimeAndCancel(t *testing.T) {
	f := &fakeRsync{hold: make(chan struct{}), lines: []string{"      1.00M  10%    1.00MB/s    0:00:09 (xfr#1, to-chk=9/10)"}}
	r := newRig(t, f.stream)
	write(t, filepath.Join(r.data, "Photos", "x"), "x")
	d, _ := r.s.Save(context.Background(), r.job("incremental"))
	id := d.Jobs[0].ID
	if _, err := r.s.RunNow(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.RunNow(context.Background(), id); !errors.Is(err, ErrBusy) {
		t.Fatalf("second run err = %v, want busy", err)
	}
	if _, err := r.s.Delete(context.Background(), id); !errors.Is(err, ErrBusy) {
		t.Fatalf("delete while running err = %v, want busy", err)
	}
	for i := 0; i < 100; i++ {
		if run := r.s.Data(context.Background()).Running; run != nil && run.Percent == 10 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if run := r.s.Data(context.Background()).Running; run == nil || run.Percent != 10 || run.Rate != "1.00MB/s" {
		t.Fatalf("running = %+v", run)
	}
	if _, err := r.s.Cancel(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.s.wait()
	if got := r.s.Data(context.Background()).Runs[0]; got.State != "cancelled" {
		t.Fatalf("state = %s", got.State)
	}
}

func TestFailureKeepsRsyncMessage(t *testing.T) {
	f := &fakeRsync{err: exitErr(11), lines: []string{`rsync: [receiver] write failed on "/mnt/B/x": No space left on device (28)`}}
	r := newRig(t, f.stream)
	write(t, filepath.Join(r.data, "Photos", "x"), "x")
	d, _ := r.s.Save(context.Background(), r.job("incremental"))
	_, _ = r.s.RunNow(context.Background(), d.Jobs[0].ID)
	r.s.wait()
	got := r.s.Data(context.Background()).Runs[0]
	if got.State != "failed" || !strings.Contains(got.Error, "disk full") || !strings.Contains(got.Error, "No space left") {
		t.Fatalf("run = %+v", got)
	}
	// Vanished files (24) are a warning, not a failure.
	f.err, f.lines = exitErr(24), nil
	_, _ = r.s.RunNow(context.Background(), d.Jobs[0].ID)
	r.s.wait()
	if got := r.s.Data(context.Background()).Runs[0]; got.State != "ok" {
		t.Fatalf("exit 24 run = %+v", got)
	}
}

func TestRestoreRefusesPathsOutsideTheBackup(t *testing.T) {
	r := newRig(t, (&fakeRsync{}).stream)
	write(t, filepath.Join(r.data, "Photos", "x"), "x")
	write(t, filepath.Join(r.bak, "nightly", "Photos", "x"), "x")
	write(t, filepath.Join(r.bak, "nightly", "stray"), "s")
	d, _ := r.s.Save(context.Background(), r.job("incremental"))
	id := d.Jobs[0].ID
	cases := []struct {
		name string
		req  types.RestoreRequest
		want string
	}{
		{"source file", types.RestoreRequest{Paths: []string{filepath.Join(r.data, "Photos", "x")}}, "not inside this job's backup"},
		{"the whole target", types.RestoreRequest{Paths: []string{filepath.Join(r.bak, "nightly")}}, "not inside this job's backup"},
		{"no original place", types.RestoreRequest{Paths: []string{filepath.Join(r.bak, "nightly", "stray")}}, "no original place"},
		{"into the backup", types.RestoreRequest{Paths: []string{filepath.Join(r.bak, "nightly", "Photos", "x")}, Destination: filepath.Join(r.bak, "nightly", "a")}, "inside the backup itself"},
		{"nothing picked", types.RestoreRequest{}, "at least one"},
	}
	for _, c := range cases {
		c.req.JobID = id
		if _, err := r.s.Restore(context.Background(), c.req); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}
}

func TestInterruptedRunIsRecordedOnRestart(t *testing.T) {
	f := &fakeRsync{hold: make(chan struct{})}
	r := newRig(t, f.stream)
	write(t, filepath.Join(r.data, "Photos", "x"), "x")
	d, _ := r.s.Save(context.Background(), r.job("incremental"))
	_, _ = r.s.RunNow(context.Background(), d.Jobs[0].ID)
	// A second service on the same state file is Cortex after a restart.
	s2 := New(Deps{Stream: f.stream, Roots: func(context.Context) []string { return []string{r.data, r.bak} },
		Now: func() time.Time { return r.now }, Loc: time.UTC, StateFile: filepath.Join(r.dir, "state", "backups.json")})
	got := s2.Data(context.Background())
	if len(got.Jobs) != 1 || got.Runs[0].State != "failed" || !strings.Contains(got.Runs[0].Error, "interrupted") {
		t.Fatalf("after restart: %+v", got.Runs)
	}
	close(f.hold)
	r.s.wait()
}

func TestBrowse(t *testing.T) {
	r := newRig(t, nil)
	write(t, filepath.Join(r.data, "b.txt"), "12345")
	write(t, filepath.Join(r.data, "A", "x"), "x")
	if err := os.Symlink("/etc", filepath.Join(r.data, "etc-link")); err != nil {
		t.Fatal(err)
	}
	got, err := r.s.Browse(context.Background(), r.data)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range got.Entries {
		names = append(names, e.Name)
	}
	if strings.Join(names, ",") != "A,b.txt,etc-link" || got.Parent != "" || got.Entries[1].Size != 5 || !got.Entries[2].Symlink {
		t.Fatalf("browse = %+v", got)
	}
	if _, err := r.s.Browse(context.Background(), filepath.Join(r.data, "etc-link")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("listing through a symlink out of the pool: err = %v", err)
	}
	if _, err := r.s.Browse(context.Background(), "/etc"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("listing /etc: err = %v", err)
	}
	sub, _ := r.s.Browse(context.Background(), filepath.Join(r.data, "A"))
	if sub.Parent != r.data || sub.Root != r.data {
		t.Fatalf("sub = %+v", sub)
	}
}

// TestRestPeriodsPauseAndResume: every copy period ends in SIGSTOP, every
// rest in SIGCONT, and the run shows it is resting meanwhile.
func TestRestPeriodsPauseAndResume(t *testing.T) {
	f := &fakeRsync{hold: make(chan struct{})}
	r := newRig(t, f.stream)
	r.s.d.Minute = 20 * time.Millisecond
	write(t, filepath.Join(r.data, "Photos", "x"), "x")
	j := r.job("incremental")
	j.Pacing = types.BackupPacing{RunMinutes: 1, RestMinutes: 2}
	d, _ := r.s.Save(context.Background(), j)
	_, _ = r.s.RunNow(context.Background(), d.Jobs[0].ID)
	sawResting := false
	for i := 0; i < 200 && !sawResting; i++ {
		if d := r.s.Data(context.Background()); d.Running != nil && d.Running.Resting && d.Running.RestUntil != "" && d.Status == "resting" {
			sawResting = true
		}
		time.Sleep(2 * time.Millisecond)
	}
	time.Sleep(150 * time.Millisecond)
	close(f.hold)
	r.s.wait()
	got := r.signals()
	if !sawResting || !strings.HasPrefix(got, "STOP,CONT,STOP,CONT") {
		t.Fatalf("resting seen %v, signals %s", sawResting, got)
	}
	if strings.Count(got, "STOP") != strings.Count(got, "CONT") {
		t.Fatalf("a pause was never resumed: %s", got)
	}
	if run := r.s.Data(context.Background()).Runs[0]; run.State != "ok" || run.Resting {
		t.Fatalf("run = %+v", run)
	}
}

// TestPauseOutlastsARest: a rest that ends while the user paused the copy
// does not wake it; Resume does, and Resume during a rest ends the rest.
func TestPauseOutlastsARest(t *testing.T) {
	f := &fakeRsync{hold: make(chan struct{})}
	r := newRig(t, f.stream)
	r.s.d.Minute = 30 * time.Millisecond
	write(t, filepath.Join(r.data, "Photos", "x"), "x")
	j := r.job("incremental")
	j.Pacing = types.BackupPacing{RunMinutes: 2, RestMinutes: 2}
	d, _ := r.s.Save(context.Background(), j)
	ctx := context.Background()
	_, _ = r.s.RunNow(ctx, d.Jobs[0].ID)
	time.Sleep(10 * time.Millisecond)

	if d, err := r.s.Pause(ctx); err != nil || d.Status != "paused" || !d.Running.Paused {
		t.Fatalf("pause: %v %+v", err, d.Running)
	}
	if got := r.signals(); got != "STOP" {
		t.Fatalf("after pause: %s", got)
	}
	time.Sleep(200 * time.Millisecond) // a whole rest starts and ends meanwhile
	if got := r.signals(); got != "STOP" {
		t.Fatalf("a rest woke a paused copy: %s", got)
	}
	if _, err := r.s.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	// Resume during a rest ends the rest, so CONT may follow a moment later.
	for i := 0; i < 100 && !strings.HasPrefix(r.signals(), "STOP,CONT"); i++ {
		time.Sleep(2 * time.Millisecond)
	}
	if got := r.signals(); !strings.HasPrefix(got, "STOP,CONT") {
		t.Fatalf("after resume: %s", got)
	}
	// Wait for the next rest, then resume to end it early.
	for i := 0; i < 100 && r.s.Data(ctx).Status != "resting"; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := r.s.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100 && r.s.Data(ctx).Status != "running"; i++ {
		time.Sleep(2 * time.Millisecond)
	}
	if st := r.s.Data(ctx).Status; st != "running" || !strings.HasPrefix(r.signals(), "STOP,CONT,STOP,CONT") {
		t.Fatalf("resume during a rest: status %s, signals %s", st, r.signals())
	}
	close(f.hold)
	r.s.wait()
	if _, err := r.s.Pause(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("pause when idle: %v", err)
	}
	if d := r.s.Data(ctx); d.Status != "idle" {
		t.Fatalf("status after the run: %s", d.Status)
	}
}

// TestLiveStream is tail -f: a subscriber gets each line as rsync prints it
// with rising sequence numbers, progress as run snapshots, and a done frame;
// one that joins late gets the tail.
func TestLiveStream(t *testing.T) {
	f := &fakeRsync{hold: make(chan struct{}), lines: []string{
		"Photos/", "Photos/2024/a.jpg",
		"      1.00M  50%    1.00MB/s    0:00:01 (xfr#1, to-chk=1/3)",
		"Photos/b.jpg",
	}}
	r := newRig(t, f.stream)
	write(t, filepath.Join(r.data, "Photos", "x"), "x")
	d, _ := r.s.Save(context.Background(), r.job("incremental"))
	run0, tail0, ch, cancel := r.s.Subscribe()
	defer cancel()
	if run0 != nil || len(tail0) != 0 {
		t.Fatalf("idle subscribe = %+v %v", run0, tail0)
	}
	_, _ = r.s.RunNow(context.Background(), d.Jobs[0].ID)
	var texts []string
	var lastSeq int64
	sawProgress := false
	deadline := time.After(3 * time.Second)
	for len(texts) < 5 {
		select {
		case e := <-ch:
			if e.Line != nil {
				if e.Line.Seq <= lastSeq {
					t.Fatalf("seq went back: %d after %d", e.Line.Seq, lastSeq)
				}
				lastSeq = e.Line.Seq
				texts = append(texts, e.Line.Text)
			}
			if e.Run != nil && e.Run.Percent == 50 {
				sawProgress = true
			}
		case <-deadline:
			t.Fatalf("lines so far: %q", texts)
		}
	}
	all := strings.Join(texts, "\n")
	if !strings.Contains(all, "backup of Photos started") || !strings.Contains(all, "Photos/2024/a.jpg") || strings.Contains(all, "50%") {
		t.Fatalf("lines = %q", texts)
	}
	_, late, _, cancel2 := r.s.Subscribe()
	cancel2()
	if len(late) < 5 {
		t.Fatalf("late tail = %v", late)
	}
	close(f.hold)
	for {
		select {
		case e := <-ch:
			if e.Done {
				if e.Run == nil || e.Run.State != "ok" || !sawProgress {
					t.Fatalf("done = %+v, progress seen %v", e.Run, sawProgress)
				}
				r.s.wait()
				return
			}
			if e.Run != nil && e.Run.Percent == 50 {
				sawProgress = true
			}
		case <-time.After(3 * time.Second):
			t.Fatal("no done frame")
		}
	}
}

func TestScanRsyncFindsOutsideCopies(t *testing.T) {
	proc := t.TempDir()
	mk := func(pid int, pgrp int, argv ...string) {
		d := filepath.Join(proc, strconv.Itoa(pid))
		_ = os.MkdirAll(d, 0o755)
		_ = os.WriteFile(filepath.Join(d, "cmdline"), []byte(strings.Join(argv, "\x00")+"\x00"), 0o644)
		_ = os.WriteFile(filepath.Join(d, "stat"), []byte(fmt.Sprintf("%d (rsync (x)) S 1 %d %d 0", pid, pgrp, pgrp)), 0o644)
	}
	mk(100, 100, "rsync", "-a", "/mnt/PROBOX/Photos", "/mnt/BACKUP/") // by hand
	mk(101, 100, "rsync", "-a", "/mnt/PROBOX/Photos", "/mnt/BACKUP/") // its receiver
	mk(200, 200, "/usr/bin/rsync", "-a", "/home/x", "/tmp/y")         // off the pools
	mk(300, 300, "rsync", "-a", "/mnt/PROBOX/a", "/mnt/BACKUP/a")     // Cortex's own
	mk(400, 400, "sleep", "/mnt/BACKUP")                              // not rsync
	mk(500, 500, "rsync", "-a", "nas:/mnt/BACKUP/x", "/srv/y")        // remote side on a pool
	_ = os.MkdirAll(filepath.Join(proc, "self"), 0o755)
	got := scanRsync(proc, []string{"/mnt/PROBOX", "/mnt/BACKUP"}, 300)
	if len(got) != 2 || got[0].PID != 100 || got[1].PID != 500 || !strings.Contains(got[0].Command, "/mnt/BACKUP/") || got[0].Since == "" {
		t.Fatalf("scan = %+v", got)
	}
}

// TestCancelAPausedCopy checks a cancel reaches a process group paused by a
// rest: SIGTERM alone would wait for a SIGCONT that never comes.
func TestCancelAPausedCopy(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		d := &Detached{Dir: t.TempDir(), Poll: 10 * time.Millisecond}
		done <- d.Stream(ctx, "r-0", []string{"sh", "-c", "sleep 30"}, func(string) {}, func(pgid int) {
			_ = syscall.Kill(-pgid, syscall.SIGSTOP)
			cancel()
		})
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a cancelled command reported success")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cancelling a paused command hung")
	}
}

// TestPreflightStopsBeforeRsync: a destination that rejects writes fails the
// run before rsync starts, with the reason; a disk that dies mid-copy gets
// the plain explanation instead of rsync's signal codes.
func TestPreflightStopsBeforeRsync(t *testing.T) {
	f := &fakeRsync{}
	r := newRig(t, f.stream)
	write(t, filepath.Join(r.data, "Photos", "x"), "x")
	d, _ := r.s.Save(context.Background(), r.job("incremental"))
	r.s.d.Probe = func(string) error { return errors.New("the disk rejected a 1 MiB test write") }
	_, _ = r.s.RunNow(context.Background(), d.Jobs[0].ID)
	r.s.wait()
	got := r.s.Data(context.Background()).Runs[0]
	if got.State != "failed" || !strings.HasPrefix(got.Error, "Not started: the disk rejected") || len(f.argvs) != 0 {
		t.Fatalf("run = %+v, rsync calls %d", got, len(f.argvs))
	}

	calls := 0
	r.s.d.Probe = func(string) error {
		calls++
		if calls == 1 {
			return nil // healthy at the start
		}
		return errors.New("mounted read-only")
	}
	f.err, f.lines = exitErr(10), []string{"rsync: [sender] write error: Broken pipe (32)"}
	_, _ = r.s.RunNow(context.Background(), d.Jobs[0].ID)
	r.s.wait()
	got = r.s.Data(context.Background()).Runs[0]
	if !strings.HasPrefix(got.Error, "The destination disk stopped accepting writes during the copy: mounted read-only") {
		t.Fatalf("error = %q", got.Error)
	}
	if e := explainFailure("rsync failed (exit 10): rsync error: received SIGUSR1 (code 19)", nil); !strings.HasPrefix(e, "rsync's writing side stopped") {
		t.Fatalf("explain = %q", e)
	}
}

func TestProbeSeesReadOnlyMount(t *testing.T) {
	dir := t.TempDir()
	old := mountsFile
	mountsFile = filepath.Join(dir, "mounts")
	t.Cleanup(func() { mountsFile = old })
	_ = os.WriteFile(mountsFile, []byte("/dev/sda "+dir+" btrfs ro,relatime 0 0\n"), 0o644)
	if err := Probe(filepath.Join(dir, "target")); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("err = %v", err)
	}
	_ = os.WriteFile(mountsFile, []byte("/dev/sda "+dir+" btrfs rw,relatime 0 0\n"), 0o644)
	if err := Probe(filepath.Join(dir, "target")); err != nil {
		t.Fatalf("rw probe: %v", err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "target")); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("created backup dir mode = %v (%v), want 0700", fi, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "target", ".cortex-write-check")); !os.IsNotExist(err) {
		t.Fatal("probe file left behind")
	}
}

// TestDetachedAttachesInsteadOfRestarting: a second Stream on a key that is
// already running (Cortex after a restart) follows the same command from the
// start of its log to its exit status, without starting it again.
func TestDetachedAttachesInsteadOfRestarting(t *testing.T) {
	dir := t.TempDir()
	count := filepath.Join(dir, "count")
	argv := []string{"sh", "-c", "echo run >> " + count + "; echo a; sleep 0.5; printf 'b\r'; echo c; exit 3"}
	first := &Detached{Dir: filepath.Join(dir, "runs"), Poll: 10 * time.Millisecond}
	go func() { _ = first.Stream(context.Background(), "r1-0", argv, func(string) {}, nil) }()
	for i := 0; i < 200 && !exists(filepath.Join(dir, "runs", "r1-0.log")); i++ {
		time.Sleep(5 * time.Millisecond)
	}
	second := &Detached{Dir: filepath.Join(dir, "runs"), Poll: 10 * time.Millisecond}
	var lines []string
	pg := 0
	err := second.Stream(context.Background(), "r1-0", argv, func(l string) { lines = append(lines, l) }, func(p int) { pg = p })
	if exitCode(err) != 3 || strings.Join(lines, ",") != "a,b,c" || pg <= 0 {
		t.Fatalf("err %v lines %q pgid %d", err, lines, pg)
	}
	if got := read(t, count); got != "run\n" {
		t.Fatalf("command ran %q times", got)
	}
	second.Forget("r1")
	if m, _ := filepath.Glob(filepath.Join(dir, "runs", "r1-*")); len(m) != 0 {
		t.Fatalf("files left: %v", m)
	}
}

// TestDetachedGone: a log whose process is gone and left no exit status (a
// reboot) ends the stream with ErrGone instead of waiting forever.
func TestDetachedGone(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "r2-0.log"), "half a line")
	write(t, filepath.Join(dir, "r2-0.pid"), "2147483000")
	d := &Detached{Dir: dir, Poll: 10 * time.Millisecond}
	var lines []string
	err := d.Stream(context.Background(), "r2-0", nil, func(l string) { lines = append(lines, l) }, nil)
	if !errors.Is(err, ErrGone) || strings.Join(lines, ",") != "half a line" {
		t.Fatalf("err %v lines %q", err, lines)
	}
}

// TestRunIsReattachedAfterRestart: with detached copies, a Cortex that starts
// while a run is in progress takes it back (pause included) instead of
// recording it as interrupted, and finishes it.
func TestRunIsReattachedAfterRestart(t *testing.T) {
	f := &fakeRsync{hold: make(chan struct{})}
	r := newRig(t, f.stream)
	write(t, filepath.Join(r.data, "Photos", "x"), "x")
	d, _ := r.s.Save(context.Background(), r.job("incremental"))
	_, _ = r.s.RunNow(context.Background(), d.Jobs[0].ID)
	if _, err := r.s.Pause(context.Background()); err != nil {
		t.Fatal(err)
	}
	s2 := New(Deps{Stream: f.stream, Detached: true, Roots: func(context.Context) []string { return []string{r.data, r.bak} },
		Now: func() time.Time { return r.now }, Loc: time.UTC, StateFile: filepath.Join(r.dir, "state", "backups.json"),
		Probe:  func(string) error { t.Error("a reattached run must not re-check the destination"); return nil },
		Signal: func(int, syscall.Signal) error { return nil }})
	got := s2.Data(context.Background())
	if got.Running == nil || got.Status != "paused" || got.Runs[0].State != "running" {
		t.Fatalf("after restart: status %s running %+v", got.Status, got.Running)
	}
	if _, err := s2.Resume(context.Background()); err != nil {
		t.Fatal(err)
	}
	close(f.hold)
	r.s.wait()
	s2.wait()
	if got := s2.Data(context.Background()); got.Running != nil || got.Runs[0].State != "ok" {
		t.Fatalf("after the copy: %+v", got.Runs[0])
	}
	b, _ := os.ReadFile(filepath.Join(r.dir, "state", "backups.json"))
	if strings.Contains(string(b), `"active"`) {
		t.Fatal("the finished run is still recorded as active")
	}
}

// TestHistoryCleanup: one finished run can be removed, the run in progress
// cannot, and clearing keeps only the run in progress.
func TestHistoryCleanup(t *testing.T) {
	f := &fakeRsync{err: exitErr(11)}
	r := newRig(t, f.stream)
	write(t, filepath.Join(r.data, "Photos", "x"), "x")
	d, _ := r.s.Save(context.Background(), r.job("incremental"))
	id := d.Jobs[0].ID
	for i := 0; i < 2; i++ {
		_, _ = r.s.RunNow(context.Background(), id)
		r.s.wait()
	}
	runs := r.s.Data(context.Background()).Runs
	if len(runs) != 2 {
		t.Fatalf("runs = %d", len(runs))
	}
	got, err := r.s.DeleteRun(context.Background(), runs[1].ID)
	if err != nil || len(got.Runs) != 1 || got.Runs[0].ID != runs[0].ID {
		t.Fatalf("delete: %v %+v", err, got.Runs)
	}
	if _, err := r.s.DeleteRun(context.Background(), "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown run err = %v", err)
	}
	f.err, f.hold = nil, make(chan struct{})
	_, _ = r.s.RunNow(context.Background(), id)
	cur := r.s.Data(context.Background()).Running
	if _, err := r.s.DeleteRun(context.Background(), cur.ID); !errors.Is(err, ErrBusy) {
		t.Fatalf("deleting the running run err = %v", err)
	}
	got, _ = r.s.ClearHistory(context.Background())
	if len(got.Runs) != 1 || got.Runs[0].ID != cur.ID {
		t.Fatalf("clear kept %+v", got.Runs)
	}
	close(f.hold)
	r.s.wait()
	// Survives a restart.
	s2 := New(Deps{Stream: f.stream, Roots: func(context.Context) []string { return []string{r.data, r.bak} },
		StateFile: filepath.Join(r.dir, "state", "backups.json")})
	if n := len(s2.Data(context.Background()).Runs); n != 1 {
		t.Fatalf("after restart: %d runs", n)
	}
}

// A restore of the master's copy takes back the jobs only (this daemon's run
// history stays) and lands above the copy's version.
func TestSyncRestoresJobs(t *testing.T) {
	r := newRig(t, nil)
	ctx := context.Background()
	if err := os.MkdirAll(filepath.Join(r.data, "Photos"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.Save(ctx, r.job("incremental")); err != nil {
		t.Fatal(err)
	}
	sync := r.s.Sync()
	st, data, err := sync.Export()
	if err != nil || st.Version == 0 || !strings.Contains(string(data), `"Photos"`) {
		t.Fatalf("export: v%d %s %v", st.Version, data, err)
	}
	r.s.mu.Lock()
	r.s.st.Jobs = []job{}
	r.s.st.Runs = []types.BackupRun{{ID: "kept", State: "ok"}}
	r.s.mu.Unlock()
	st.Version = 50
	if err := sync.Import(ctx, st, data); err != nil {
		t.Fatal(err)
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if len(r.s.st.Jobs) != 1 || len(r.s.st.Runs) != 1 || r.s.st.Runs[0].ID != "kept" || r.s.st.Version != 51 {
		t.Fatalf("after restore: %d jobs, runs %+v, v%d", len(r.s.st.Jobs), r.s.st.Runs, r.s.st.Version)
	}
}
