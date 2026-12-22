package kernel

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cortex/api/internal/types"
)

var bg = context.Background()

type rig struct {
	t *testing.T
	f *FakeMachine
	s *Service
	d Deps
}

func newRig(t *testing.T, extlinux bool) *rig {
	t.Helper()
	f, err := NewFakeMachine(t.TempDir(), extlinux)
	if err != nil {
		t.Fatal(err)
	}
	d := f.Deps(t.TempDir())
	return &rig{t, f, New(d), d}
}

func (r *rig) data() types.KernelData {
	r.t.Helper()
	r.s.Wait()
	d, err := r.s.Data(bg)
	if err != nil {
		r.t.Fatal(err)
	}
	return d
}

func (r *rig) ok(_ types.KernelData, err error) types.KernelData {
	r.t.Helper()
	if err != nil {
		r.t.Fatal(err)
	}
	d := r.data()
	if d.Error != "" {
		r.t.Fatal(d.Error)
	}
	return d
}

func (r *rig) boot() types.KernelData {
	r.t.Helper()
	r.s.Wait()
	if err := r.f.Boot(); err != nil {
		r.t.Fatal(err)
	}
	r.s = New(r.d)
	r.s.Resume()
	return r.data()
}

func (r *rig) flag(f string, remove bool) types.KernelData {
	r.t.Helper()
	return r.ok(r.s.SetFlag(bg, types.KernelFlagRequest{Flag: f, Remove: remove}))
}

func (r *rig) is(d types.KernelData, trial, flags string, restart bool) {
	r.t.Helper()
	var got []string
	for _, f := range d.Flags {
		got = append(got, f.Flag+":"+f.State)
	}
	have := ""
	if d.Trial != nil {
		have = d.Trial.State
	}
	if have != trial || strings.Join(got, " ") != flags || d.Restart != restart {
		r.t.Fatalf("trial %q flags %v restart %v, want %q %q %v", have, got, d.Restart, trial, flags, restart)
	}
}

func TestTrialKept(t *testing.T) {
	r := newRig(t, false)
	r.is(r.flag("pcie_aspm=off", false), "waiting", "pcie_aspm=off:trial", true)
	r.is(r.boot(), "running", "pcie_aspm=off:trying", false)
	if r.f.read(grubScript) != "" {
		t.Fatal("the trial entry outlived its start")
	}
	d := r.ok(r.s.EndTrial(bg, types.KernelTrialRequest{Keep: true}))
	r.is(d, "", "pcie_aspm=off:active", false)
	r.is(r.boot(), "", "pcie_aspm=off:active", false)
	// Taking it out is tried too.
	r.is(r.flag("pcie_aspm=off", true), "waiting", "pcie_aspm=off:leaving", true)
	r.is(r.boot(), "running", "pcie_aspm=off:leaving", false)
	r.is(r.ok(r.s.EndTrial(bg, types.KernelTrialRequest{Keep: true})), "", "", false)
	for _, f := range []string{grubConf, grubScript} {
		if _, err := os.Stat(r.f.at(f)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s is still there", f)
		}
	}
}

func TestTrialThatDoesNotComeUp(t *testing.T) {
	r := newRig(t, false)
	r.f.Broken = "bad=1"
	r.flag("bad=1", false)
	r.is(r.boot(), "failed", "bad=1:failed", false)
	r.is(r.boot(), "failed", "bad=1:failed", false)
	r.is(r.flag("bad=1", true), "", "", false)
}

func TestTrialNobodyKept(t *testing.T) {
	r := newRig(t, false)
	r.flag("a=1", false)
	r.boot()
	if _, err := r.s.SetFlag(bg, types.KernelFlagRequest{Flag: "b=1"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a change during the trial: %v", err)
	}
	r.is(r.boot(), "expired", "a=1:failed", false)
}

func TestTrialDropped(t *testing.T) {
	r := newRig(t, false)
	r.flag("a=1", false)
	r.is(r.flag("a=1", true), "", "", false)
	if r.f.read(grubEnv) != "" || strings.Contains(r.f.read(grubCfg), "a=1") {
		t.Fatal("the dropped trial would still start")
	}
	r.flag("a=1", false)
	r.boot()
	d := r.ok(r.s.EndTrial(bg, types.KernelTrialRequest{}))
	r.is(d, "", "", true)
	if !slices.Contains(d.Elsewhere, types.KernelElsewhere{Text: "a=1", Where: "Until the restart"}) {
		t.Fatalf("%v", d.Elsewhere)
	}
	r.is(r.boot(), "", "", false)
}

func TestNoTrialWhereGrubCannotForgetIt(t *testing.T) {
	for _, fs := range []string{"btrfs /dev/sda2", "ext4 /dev/mapper/vg-boot", "ext4 /dev/md0", "ext4"} {
		r := newRig(t, false)
		r.f.FS = fs
		r.is(r.flag("a=1", false), "", "a=1:restart", true)
		if r.f.read(grubEnv) != "" {
			t.Fatalf("%s: a trial was armed", fs)
		}
		r.is(r.boot(), "", "a=1:active", false)
	}
}

func TestExtlinux(t *testing.T) {
	r := newRig(t, true)
	before := r.f.read(extlinuxConf)
	r.is(r.flag("a=1", false), "", "a=1:restart", true)
	for _, p := range []string{extlinuxConf, kernelLine} {
		if !strings.Contains(r.f.read(p), "root=UUID=1 rw usb-storage.quirks=2109:0715:u a=1\n") {
			t.Fatalf("%s: %q", p, r.f.read(p))
		}
	}
	d := r.boot()
	r.is(d, "", "a=1:active", false)
	if !slices.Contains(d.Elsewhere, types.KernelElsewhere{Text: "usb-storage.quirks=2109:0715:u", Where: "Disks page"}) {
		t.Fatalf("%v", d.Elsewhere)
	}
	// A new kernel wrote the file without it.
	if err := r.f.write(extlinuxConf, before); err != nil {
		t.Fatal(err)
	}
	r.s = New(r.d)
	r.s.Resume()
	r.data()
	if !strings.Contains(r.f.read(extlinuxConf), " a=1\n") {
		t.Fatal("the flag was not put back")
	}
	r.is(r.flag("a=1", true), "", "", true)
	if r.f.read(extlinuxConf) != before {
		t.Fatalf("%q", r.f.read(extlinuxConf))
	}
	if b, _ := filepath.Glob(filepath.Join(r.d.Storage, "backups/boot/extlinux.conf.*")); len(b) == 0 {
		t.Fatal("no copy of the file before")
	}
}

func TestOptions(t *testing.T) {
	r := newRig(t, false)
	set := func(name, value string, remove bool) types.KernelData {
		t.Helper()
		return r.ok(r.s.SetOption(bg, types.KernelOptionRequest{Driver: "ixgbe", Name: name, Value: value, Remove: remove}))
	}
	d := set("allow_unsupported_sfp", "1", false)
	if d.Options[0].State != "restart" || d.Options[0].Live != "N" || !d.Restart {
		t.Fatalf("%+v", d)
	}
	if got := r.f.read(modprobeFile); !strings.HasSuffix(got, "\noptions ixgbe allow_unsupported_sfp=1\n") {
		t.Fatalf("%q", got)
	}
	if !slices.ContainsFunc(r.f.Argv, func(a []string) bool { return strings.Join(a, " ") == "update-initramfs -u -k all" }) {
		t.Fatal("the boot images were not made again")
	}
	if d = r.boot(); d.Options[0].State != "active" || d.Restart {
		t.Fatalf("%+v", d)
	}
	n := len(r.f.Argv)
	r.boot()
	if slices.ContainsFunc(r.f.Argv[n:], func(a []string) bool { return a[0] == "update-initramfs" || a[0] == "update-grub" }) {
		t.Fatal("a plain restart rewrote the boot files")
	}
	if d = set("allow_unsupported_sfp", "", true); len(d.Options) > 0 || !d.Restart {
		t.Fatalf("%+v", d)
	}
	if d = r.boot(); d.Restart {
		t.Fatal("still waiting for a restart")
	}
}

func TestFailureIsUndone(t *testing.T) {
	testCases := []struct {
		name, fail string
		do         func(s *Service) error
	}{
		{"GIVEN no room for the image: WHEN an option is set -> THEN nothing changed", "update-initramfs", func(s *Service) error {
			_, err := s.SetOption(bg, types.KernelOptionRequest{Driver: "ixgbe", Name: "debug", Value: "1"})
			return err
		}},
		{"GIVEN a boot menu that fails: WHEN a flag is set -> THEN nothing changed", "update-grub", func(s *Service) error {
			_, err := s.SetFlag(bg, types.KernelFlagRequest{Flag: "a=1"})
			return err
		}},
		{"GIVEN a trial that cannot be armed: WHEN a flag is set -> THEN nothing changed", "grub-reboot", func(s *Service) error {
			_, err := s.SetFlag(bg, types.KernelFlagRequest{Flag: "a=1"})
			return err
		}},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, false)
			r.f.Fail = tc.fail
			if err := tc.do(r.s); err != nil {
				t.Fatal(err)
			}
			d := r.data()
			if !strings.Contains(d.Error, "no space left on device") || len(d.Options)+len(d.Flags) > 0 || d.Trial != nil || d.Restart {
				t.Fatalf("%+v", d)
			}
			for _, p := range []string{modprobeFile, grubConf, grubScript} {
				if r.f.read(p) != "" {
					t.Fatalf("%s was left", p)
				}
			}
		})
	}
}

func TestRefused(t *testing.T) {
	flag := func(f string) func(*Service) error {
		return func(s *Service) error { _, err := s.SetFlag(bg, types.KernelFlagRequest{Flag: f}); return err }
	}
	opt := func(d, n, v string) func(*Service) error {
		return func(s *Service) error {
			_, err := s.SetOption(bg, types.KernelOptionRequest{Driver: d, Name: n, Value: v})
			return err
		}
	}
	testCases := []struct {
		given string
		do    func(*Service) error
		want  string
	}{
		{"root=", flag("root=/dev/sdb1"), "decides how the machine starts"},
		{"init=", flag("init=/bin/sh"), "decides how the machine starts"},
		{"two flags", flag("a=1 b=2"), "one flag"},
		{"a shell in a flag", flag("a=$(reboot)"), "one flag"},
		{"a quote", flag(`a="1`), "one flag"},
		{"nothing", flag(""), "one flag"},
		{"the Disks page's argument", flag("usb-storage.quirks=1:2:u"), "Disks page"},
		{"the trial's own mark", flag("cortex.trial=1"), "Cortex uses"},
		{"a flag of the system", flag("quiet"), "outside this page"},
		{"an option as a driver", opt("--help", "a", "1"), "driver's name"},
		{"a path as a driver", opt("/tmp/x.ko", "a", "1"), "driver's name"},
		{"no such driver", opt("nope", "a", "1"), "no driver called nope"},
		{"no such option", opt("ixgbe", "nope", "1"), "no option"},
		{"a word for a switch", opt("ixgbe", "allow_unsupported_sfp", "maybe"), "1 or 0"},
		{"a word for a number", opt("ixgbe", "debug", "high"), "a number"},
		{"a second line", opt("ixgbe", "debug", "1\ninstall x"), "without spaces"},
		{"a driver inside the kernel", opt("tcp_cubic", "beta", "700"), "tcp_cubic.beta=700"},
		{"the quirks of usb-storage", opt("usb-storage", "quirks", "1"), "Disks page"},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN set -> THEN refused", func(t *testing.T) {
			r := newRig(t, false)
			err := tc.do(r.s)
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%v", err)
			}
		})
	}
}

func TestSameValue(t *testing.T) {
	testCases := []struct {
		want, live string
		same       bool
	}{
		{"1", "Y", true}, {"on", "Y", true}, {"0", "Y", false}, {"0x10", "16", true}, {"16", "17", false},
		{"1,1", "1,1,0,0", true}, {"1,0", "1,1,0,0", false}, {"1,2,3", "1,2", false}, {"abc", "abc", true}, {"abc", "", false},
	}
	for _, tc := range testCases {
		if sameValue(tc.want, tc.live) != tc.same {
			t.Errorf("GIVEN %s: WHEN the kernel says %s -> THEN same is not %v", tc.want, tc.live, tc.same)
		}
	}
}

func TestSetFlagsKeepsTheRest(t *testing.T) {
	in := "default l0\nlabel l0\n\tAPPEND  root=UUID=1   rw old=1\nlabel l1\n\tfdtoverlays x\n\tappend root=UUID=2\n"
	got, n := setFlags(in, []string{"old=1"}, []string{"a=1", "b"}, true)
	want := "default l0\nlabel l0\n\tAPPEND root=UUID=1 rw a=1 b\nlabel l1\n\tfdtoverlays x\n\tappend root=UUID=2 a=1 b\n"
	if n != 2 || got != want {
		t.Fatalf("%d %q", n, got)
	}
	if again, _ := setFlags(got, []string{"a=1", "b"}, []string{"a=1", "b"}, true); again != got {
		t.Fatalf("%q", again)
	}
}

func TestCatalog(t *testing.T) {
	r := newRig(t, false)
	c := r.s.Catalog(bg)
	var in []string
	for _, d := range c.InUse {
		in = append(in, d.Name+"="+strings.Join(d.Devices, "+"))
	}
	want := []string{"e1000e=Intel Corporation Ethernet Connection (7) I219-V", "ixgbe=Intel Corporation 82599ES 10-Gigabit SFI/SFP+ Network Connection",
		"r8169=Realtek RTL8111/8168/8411 PCI Express Gigabit Ethernet Controller", "nvme_core="}
	if !slices.Equal(in, want) {
		t.Errorf("in use %q", in)
	}
	if !slices.Equal(c.Drivers, []string{"e1000e", "ixgbe", "nvme_core", "r8169"}) {
		t.Errorf("drivers %q", c.Drivers)
	}
	if !slices.Equal(c.Flags, []types.KernelParam{{Name: "pcie_aspm.policy", Type: "string"}, {Name: "workqueue.power_efficient", Type: "bool", Description: "Save power", Live: "N"}}) {
		t.Errorf("flags %+v", c.Flags)
	}
}

func TestElsewhereSkipsAbsentHardware(t *testing.T) {
	r := newRig(t, false)
	if err := r.f.write("/etc/modprobe.d/mine.conf", "options absent x=1\n"); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range r.data().Elsewhere {
		got = append(got, e.Text)
	}
	if want := []string{"root=UUID=1", "ro", "quiet", "absent x=1", "bonding max_bonds=0"}; !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}
