package updates

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
)

// TestRealMachine updates a real system, so it only runs inside the throwaway
// container that real_test.sh makes.
func TestRealMachine(t *testing.T) {
	if os.Getenv("CORTEX_TEST_CONTAINER") == "" {
		t.Skip("only inside real_test.sh")
	}
	s := New(Deps{Dir: "/srv/updates", Poll: 200 * time.Millisecond})
	sh := func(c string) string {
		t.Helper()
		o, err := exec.Command("sudo", "-n", "sh", "-c", c).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", c, err, o)
		}
		return strings.TrimSpace(string(o))
	}
	ok := func(d types.UpdatesData, err error) types.UpdatesData {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		d = read(t, s)
		if d.Job != nil && d.Job.State != "ok" {
			t.Fatalf("job %+v", d.Job)
		}
		return d
	}
	d := ok(s.Check(bg))
	if len(d.Packages) < 10 || !slices.ContainsFunc(d.Packages, func(p types.UpdatePackage) bool { return p.Security }) || time.Since(must(time.Parse(time.RFC3339, d.Checked))) > time.Minute {
		t.Fatalf("%d packages, checked %s", len(d.Packages), d.Checked)
	}
	t.Logf("%s: %d packages, stale %v", d.System, len(d.Packages), d.Services)

	auto := sh("apt-mark showauto | sort")
	d = ok(s.Hold(bg, types.UpdatesHold{Name: "base-files", Held: true}))
	if slices.Contains(names(d), "base-files") {
		t.Fatal("base-files is not held")
	}
	// Every library a running service uses: the services show up as old.
	p, err := s.Preview(bg, types.UpdatesRequest{Names: names(d)})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("adds %v, removes %v", p.Added, p.Removed)
	d = ok(s.Update(bg, types.UpdatesRequest{Names: names(d), Remove: p.Removed}))
	if len(d.Packages) > 0 {
		t.Fatalf("left %v", names(d))
	}
	for _, n := range strings.Fields(auto) {
		if n != "" && !slices.Contains(p.Removed, n) && !slices.Contains(strings.Fields(sh("apt-mark showauto")), n) {
			t.Fatalf("%s became a manual package", n)
		}
	}
	if d.Runs[0].By != "cortex" || len(d.Runs[0].Updated) < 10 {
		t.Fatalf("%+v", d.Runs[0])
	}
	var units []string
	for _, u := range d.Services {
		t.Logf("old files in %s (%s)", u.Unit, u.Restart)
		if u.Restart == "safe" {
			units = append(units, u.Unit)
		}
	}
	if !slices.Contains(units, "cron.service") {
		t.Fatal("cron still runs the old C library and is not listed")
	}
	d = ok(s.RestartServices(bg, types.UpdatesRequest{Names: units}))
	for _, u := range d.Services {
		if slices.Contains(units, u.Unit) {
			t.Errorf("%s still runs old files", u.Unit)
		}
	}

	a := types.AutoSettings{On: true, Scope: "security", At: "03:15", Services: true, RestartAt: "04:30"}
	d = ok(s.SetAuto(bg, a))
	if !d.Auto.Set.On || !d.Auto.Installed || d.Auto.Next == "" {
		t.Fatalf("%+v\n%s", d.Auto, sh("systemctl list-timers --all; systemctl status apt-daily-upgrade.timer; systemctl show apt-daily-upgrade.timer --timestamp=unix | grep -i elapse; ls -la /var/lib/systemd/timers"))
	}
	if at := sh("date -d '" + d.Auto.Next + "' +%H:%M"); at != "03:15" {
		t.Fatalf("next at %s", at)
	}
	// The held package is the only one left: let it go, one at a time.
	ok(s.Hold(bg, types.UpdatesHold{Name: "base-files"}))
	dry := func() string { return sh("unattended-upgrade --dry-run --debug 2>&1") }
	out := dry()
	if !strings.Contains(out, "-security") || strings.Contains(out, "origin=*") {
		t.Fatalf("security only:\n%s", out)
	}
	a.Scope = "all"
	ok(s.SetAuto(bg, a))
	if out = dry(); !strings.Contains(out, "origin=*") || !strings.Contains(out, "Packages that will be upgraded: base-files") || !strings.Contains(out, "linux-(?!") {
		t.Fatalf("all:\n%s", out)
	}
	// The system does it by itself, the way its timer would.
	sh("systemctl start apt-daily-upgrade.service")
	if d = read(t, s); slices.Contains(names(d), "base-files") || d.Runs[0].By != "automatic" {
		t.Fatalf("after the automatic run: %v %+v\n%s", names(d), d.Runs[0], sh("tail -20 /var/log/unattended-upgrades/unattended-upgrades.log"))
	}
	a.On = false
	if d = ok(s.SetAuto(bg, a)); d.Auto.Set.On {
		t.Fatal("still on")
	}
	if sh("systemctl show apt-daily-upgrade.timer -p TimersCalendar") == "" || strings.Contains(sh("systemctl cat apt-daily-upgrade.timer"), "03:15") {
		t.Fatal("the hour is still set")
	}
}

func must(t time.Time, err error) time.Time {
	if err != nil {
		panic(err)
	}
	return t
}
