package updates

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
)

var bg = context.Background()

func machine(t *testing.T) (*FakeApt, *Service) {
	t.Helper()
	f := NewFakeApt()
	d := f.Deps(t.TempDir())
	d.Poll = time.Millisecond
	s := New(d)
	t.Cleanup(s.Wait)
	return f, s
}

func read(t *testing.T, s *Service) types.UpdatesData {
	t.Helper()
	s.Wait()
	d, err := s.Data(bg)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func names(d types.UpdatesData) []string {
	var l []string
	for _, p := range d.Packages {
		l = append(l, p.Name)
	}
	return l
}

func TestParseSim(t *testing.T) {
	out := `Calculating upgrade...
The following upgrades have been deferred due to phasing:
  fwupd libfwupd2
The following packages have been kept back:
  docker-ce
The following packages will be upgraded:
  libc6
Inst libc6 [2.39-0ubuntu8.2] (2.39-0ubuntu8.13 Ubuntu:24.04/noble-updates, Ubuntu:24.04/noble-security [arm64])
Inst gcc-14-base [14-2024] (14.2.0 Ubuntu:24.04/noble-updates [arm64]) [libstdc++6:arm64 libgcc-s1:arm64 ]
Inst linux-image-6.12.122+deb13-amd64 (6.12.122-1 Debian-Security:13/stable-security [amd64])
Inst libssl3t64 [3.5.1-1] (3.5.10-1~deb13u1 Debian-Security:13/stable-security [arm64])
Inst linux-image-vendor [1] (2 LP-PPA-rockchip:24.04/noble [arm64])
Remv oldlib [1.0]
Conf libc6 (2.39-0ubuntu8.13 Ubuntu:24.04/noble-updates [arm64])`
	s := parseSim(out)
	want := []types.UpdatePackage{
		{Name: "libc6", From: "2.39-0ubuntu8.2", To: "2.39-0ubuntu8.13", Source: "Ubuntu", Security: true},
		{Name: "gcc-14-base", From: "14-2024", To: "14.2.0", Source: "Ubuntu"},
		{Name: "libssl3t64", From: "3.5.1-1", To: "3.5.10-1~deb13u1", Source: "Debian", Security: true},
		{Name: "linux-image-vendor", From: "1", To: "2", Source: "LP-PPA-rockchip", Interrupts: "machine"},
	}
	if !slices.Equal(s.packages, want) {
		t.Fatalf("packages %+v", s.packages)
	}
	if !slices.Equal(s.added, []string{"linux-image-6.12.122+deb13-amd64"}) || !slices.Equal(s.removed, []string{"oldlib"}) ||
		!slices.Equal(s.phased, []string{"fwupd", "libfwupd2"}) || !slices.Equal(s.kept, []string{"docker-ce"}) {
		t.Fatalf("%+v", s)
	}
}

func TestInterrupts(t *testing.T) {
	testCases := []struct{ name, want string }{
		{"linux-image-amd64", "machine"}, {"linux-headers-6.1.0-1025-rockchip", "machine"}, {"firmware-realtek", "machine"},
		{"intel-microcode", "machine"}, {"dbus", "machine"}, {"linux-libc-dev", ""}, {"linux-base", ""}, {"libdbus-1-3", ""},
		{"docker-ce", "containers"}, {"containerd.io", "containers"}, {"docker-ce-cli", ""}, {"samba", "shares"}, {"samba-libs", ""},
	}
	for _, tc := range testCases {
		if got := interrupts(tc.name); got != tc.want {
			t.Errorf("GIVEN %s: WHEN classified -> THEN %q, got %q", tc.name, tc.want, got)
		}
	}
}

func TestNewerKernel(t *testing.T) {
	testCases := []struct{ name, running, boot, want string }{
		{"a newer one waits", "6.12.121+deb13-amd64", "vmlinuz-6.12.121+deb13-amd64 vmlinuz-6.12.122+deb13-amd64", "6.12.122+deb13-amd64"},
		{"numbers, not letters", "6.1.0-999-rockchip", "vmlinuz-6.1.0-1025-rockchip", "6.1.0-1025-rockchip"},
		{"only older ones", "6.12.122+deb13-amd64", "vmlinuz-6.12.121+deb13-amd64", ""},
		{"another kind", "6.1.0-1025-rockchip", "vmlinuz-6.8.0-90-generic vmlinuz", ""},
	}
	for _, tc := range testCases {
		if got := newerKernel(tc.running, tc.boot); got != tc.want {
			t.Errorf("GIVEN %s: WHEN compared -> THEN %q, got %q", tc.name, tc.want, got)
		}
	}
}

func TestStaleUnits(t *testing.T) {
	out := `/docker/4fd1
/init.scope
/machine.slice/libpod-1.scope
/system.slice/cortex-updates.service
/system.slice/docker-4fd1.scope
/system.slice/docker.service
/system.slice/ssh.service
/system.slice/ssh.service/sub
/system.slice/system-getty.slice/getty@tty1.service
/system.slice/systemd-logind.service
/user.slice/user-1000.slice/session-3.scope
/user.slice/user-1000.slice/user@1000.service/app.slice/dbus.service`
	var got []string
	for _, u := range staleUnits(out) {
		got = append(got, u.Restart+" "+u.Unit)
	}
	want := []string{"safe init.scope", "safe ssh.service", "careful docker.service", "careful getty@tty1.service", "machine systemd-logind.service", "session user.slice"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestParseHistory(t *testing.T) {
	text := fakeHistory + `
Start-Date: 2026-12-16  10:00:00
Commandline: apt-get -y -o DPkg::Lock::Timeout=600 install --only-upgrade curl
Upgrade: curl:amd64 (1, 2)
`
	runs := parseHistory(text, time.UTC)
	if len(runs) != 3 || runs[0].By != "cortex" || runs[0].Finished || runs[1].By != "automatic" || !runs[1].Finished || runs[2].By != "terminal" {
		t.Fatalf("%+v", runs)
	}
	if runs[1].When != "2026-12-15T04:00:12Z" || !slices.Equal(runs[1].Updated, []string{"login.defs", "passwd"}) || len(runs[2].Added) != 4 {
		t.Fatalf("%+v", runs)
	}
}

func TestUpdate(t *testing.T) {
	testCases := []struct {
		name     string
		req      types.UpdatesRequest
		wantErr  string
		wantGone bool
		keep     bool // apt is told to remove nothing
	}{
		{"GIVEN a waiting package: WHEN updated -> THEN it is taken", types.UpdatesRequest{Names: []string{"curl"}}, "", true, true},
		{"GIVEN nothing chosen: WHEN updated -> THEN refused", types.UpdatesRequest{}, "choose at least one", false, false},
		{"GIVEN a name with no update: WHEN updated -> THEN refused", types.UpdatesRequest{Names: []string{"-o=x"}}, "no update waiting", false, false},
		{"GIVEN an update that removes: WHEN not accepted -> THEN refused", types.UpdatesRequest{Names: []string{"samba"}}, "also remove samba-vfs-old", false, false},
		{"GIVEN an update that removes: WHEN accepted -> THEN it is taken", types.UpdatesRequest{Names: []string{"samba"}, Remove: []string{"samba-vfs-old"}}, "", true, false},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f, s := machine(t)
			var launched []string
			d := s.d.Launch
			s.d.Launch = func(ctx context.Context, log string, argv []string) error { launched = argv; return d(ctx, log, argv) }
			_, err := s.Update(bg, tc.req)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) || !errors.Is(err, ErrInvalid) || launched != nil {
					t.Fatalf("err %v, launched %v", err, launched)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := read(t, s)
			if got.Job == nil || got.Job.State != "ok" || slices.Contains(names(got), tc.req.Names[0]) == tc.wantGone {
				t.Fatalf("job %+v, left %v", got.Job, names(got))
			}
			if strings.Contains(launched[5], "--no-remove") != tc.keep || !slices.Equal(launched[6:], tc.req.Names) {
				t.Fatalf("launched %q", launched)
			}
			_ = f
		})
	}
}

func TestJob(t *testing.T) {
	t.Run("GIVEN a running job: WHEN another starts -> THEN busy, and the page shows it", func(t *testing.T) {
		f, s := machine(t)
		f.Delay = 20 * time.Millisecond
		if _, err := s.Check(bg); err != nil {
			t.Fatal(err)
		}
		d, err := s.Update(bg, types.UpdatesRequest{Names: []string{"curl"}})
		if !errors.Is(err, ErrBusy) || d.Job == nil || d.Job.Action != "check" || len(d.Packages) == 0 {
			t.Fatalf("%v %+v", err, d.Job)
		}
	})
	t.Run("GIVEN apt fails: WHEN it ends -> THEN its own words are the error", func(t *testing.T) {
		f, s := machine(t)
		f.Fail = "Unable to fetch some archives"
		if _, err := s.Check(bg); err != nil {
			t.Fatal(err)
		}
		d := read(t, s)
		if d.Job.State != "failed" || d.Job.Error != "Unable to fetch some archives" {
			t.Fatalf("%+v", d.Job)
		}
		if d, _ = s.Dismiss(bg, d.Job.ID); d.Job != nil {
			t.Fatal("still there")
		}
	})
	t.Run("GIVEN Cortex restarts during a job: WHEN it is back -> THEN it follows it to the end", func(t *testing.T) {
		f, s := machine(t)
		f.Delay = 15 * time.Millisecond
		if _, err := s.Update(bg, types.UpdatesRequest{Names: []string{"curl"}}); err != nil {
			t.Fatal(err)
		}
		d := f.Deps(s.d.Dir)
		d.Poll = time.Millisecond
		next := New(d)
		next.Resume()
		if v, err := next.Data(bg); err != nil || v.Job == nil || v.Job.State != "running" {
			t.Fatalf("%v %+v", err, v.Job)
		}
		if v := read(t, next); v.Job.State != "ok" || len(v.Job.Log) != 3 {
			t.Fatalf("%+v", v.Job)
		}
	})
	t.Run("GIVEN the machine restarted during a job: WHEN Cortex is back -> THEN it says it was interrupted", func(t *testing.T) {
		_, s := machine(t)
		if err := os.WriteFile(s.path("job.json"), []byte(`{"id":"a","action":"update","state":"running"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		s.Resume()
		if d := read(t, s); d.Job.State != "failed" || !strings.Contains(d.Job.Error, "interrupted") {
			t.Fatalf("%+v", d.Job)
		}
	})
}

func TestRestart(t *testing.T) {
	t.Run("GIVEN a library update: WHEN its services restart -> THEN Cortex goes last and the kernel still waits", func(t *testing.T) {
		_, s := machine(t)
		if _, err := s.Update(bg, types.UpdatesRequest{Names: []string{"libssl3t64", "linux-image-amd64"}}); err != nil {
			t.Fatal(err)
		}
		d := read(t, s)
		if !d.Restart.Needed || d.Restart.NewKernel != "6.12.122+deb13-amd64" {
			t.Fatalf("%+v", d.Restart)
		}
		if _, err := s.RestartServices(bg, types.UpdatesRequest{Names: []string{"cortex-core.service", "ssh.service", "cron.service"}}); err != nil {
			t.Fatal(err)
		}
		d = read(t, s)
		if !slices.Equal(d.Job.Names, []string{"ssh.service", "cron.service", "cortex-core.service"}) {
			t.Fatalf("%q", d.Job.Names)
		}
		if slices.ContainsFunc(d.Services, func(x types.StaleService) bool { return x.Restart == "safe" }) {
			t.Fatalf("%+v", d.Services)
		}
	})
	for _, n := range []string{"dbus.service", "user.slice", "nginx.service"} {
		t.Run("GIVEN "+n+": WHEN restarted on its own -> THEN refused", func(t *testing.T) {
			_, s := machine(t)
			if _, err := s.RestartServices(bg, types.UpdatesRequest{Names: []string{n}}); !errors.Is(err, ErrInvalid) {
				t.Fatal(err)
			}
		})
	}
}

func TestHold(t *testing.T) {
	_, s := machine(t)
	d, err := s.Hold(bg, types.UpdatesHold{Name: "docker-ce", Held: true})
	if err != nil || slices.Contains(names(d), "docker-ce") || !slices.Contains(d.Kept, types.KeptPackage{Name: "docker-ce", Reason: "held"}) || len(d.Kept) != 2 {
		t.Fatalf("%v %+v", err, d.Kept)
	}
	if _, err := s.Hold(bg, types.UpdatesHold{Name: "fwupd"}); !errors.Is(err, ErrInvalid) {
		t.Fatal("a phased package is not held")
	}
	if d, err = s.Hold(bg, types.UpdatesHold{Name: "docker-ce"}); err != nil || !slices.Contains(names(d), "docker-ce") {
		t.Fatalf("%v %+v", err, d.Kept)
	}
}

func TestAuto(t *testing.T) {
	base := types.AutoSettings{On: true, Scope: "security", At: "03:15", Kernel: true, RestartAt: "04:30"}
	testCases := []struct {
		name       string
		change     func(a *types.AutoSettings)
		has, hasNo []string
		invalid    bool
	}{
		{"GIVEN security only: WHEN on -> THEN only those archives", func(*types.AutoSettings) {}, []string{`Unattended-Upgrade "1"`, "label=Debian-Security", "archive=${distro_codename}-security", `Automatic-Reboot "false"`}, []string{`"origin=Debian";`, "origin=*", "linux-(?!"}, false},
		{"GIVEN the system: WHEN on -> THEN Debian and Ubuntu whole", func(a *types.AutoSettings) { a.Scope = "system" }, []string{`"origin=Debian";`, `"origin=Ubuntu";`}, []string{"origin=*"}, false},
		{"GIVEN every repository: WHEN on -> THEN all", func(a *types.AutoSettings) { a.Scope = "all" }, []string{`"origin=*";`}, nil, false},
		{"GIVEN no kernel: WHEN on -> THEN it is left out", func(a *types.AutoSettings) { a.Kernel = false }, []string{"linux-(?!libc-dev"}, nil, false},
		{"GIVEN a restart: WHEN on -> THEN at its time", func(a *types.AutoSettings) { a.Restart = true }, []string{`Automatic-Reboot "true"`, `Automatic-Reboot-Time "04:30"`}, nil, false},
		{"GIVEN a broken time: WHEN on -> THEN refused", func(a *types.AutoSettings) { a.At = "4:00\nX=1" }, nil, nil, true},
		{"GIVEN a broken scope: WHEN on -> THEN refused", func(a *types.AutoSettings) { a.Scope = "x" }, nil, nil, true},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f, s := machine(t)
			a := base
			tc.change(&a)
			_, err := s.SetAuto(bg, a)
			if tc.invalid {
				if !errors.Is(err, ErrInvalid) || f.files[autoConf] != "" {
					t.Fatalf("%v %q", err, f.files[autoConf])
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range tc.has {
				if !strings.Contains(f.files[autoConf], w) {
					t.Errorf("no %q in\n%s", w, f.files[autoConf])
				}
			}
			for _, w := range tc.hasNo {
				if strings.Contains(f.files[autoConf], w) {
					t.Errorf("%q in\n%s", w, f.files[autoConf])
				}
			}
			if !strings.Contains(f.files[timerConf], "OnCalendar=*-*-* 03:15\n") {
				t.Fatal(f.files[timerConf])
			}
			d := read(t, s)
			if !d.Auto.Set.On || !d.Auto.Managed || d.Auto.Next == "" || d.Auto.Set != a {
				t.Fatalf("%+v", d.Auto)
			}
			a.On = false
			if d, err = s.SetAuto(bg, a); err != nil || d.Auto.Set.On || f.files[timerConf] != "" || d.Auto.Set.Scope != a.Scope {
				t.Fatalf("%v %+v", err, d.Auto)
			}
		})
	}
}

func TestAfterAuto(t *testing.T) {
	run := "\nStart-Date: 2099-01-01  04:00:00\nCommandline: /usr/bin/unattended-upgrade\nUpgrade: libssl3t64:amd64 (1, 2)\nEnd-Date: 2099-01-01  04:00:09\n"
	testCases := []struct {
		name     string
		services bool
		ran      bool
		want     []string
	}{
		{"GIVEN an automatic run: WHEN seen -> THEN only the safe services restart", true, true, []string{"cron.service"}},
		{"GIVEN no new run: WHEN seen -> THEN nothing restarts", true, false, nil},
		{"GIVEN it is not wanted: WHEN seen -> THEN nothing restarts", false, true, nil},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f, s := machine(t)
			f.auto = true
			f.stale = append(f.stale, "/system.slice/docker.service")
			if _, err := s.SetAuto(bg, types.AutoSettings{On: true, Scope: "security", At: "04:00", RestartAt: "04:30", Services: tc.services}); err != nil {
				t.Fatal(err)
			}
			if tc.ran {
				f.files[historyFile] += run
			}
			if err := s.AfterAuto(bg); err != nil {
				t.Fatal(err)
			}
			d := read(t, s)
			if (d.Job == nil) != (tc.want == nil) || d.Job != nil && !slices.Equal(d.Job.Names, tc.want) {
				t.Fatalf("%+v", d.Job)
			}
		})
	}
}
