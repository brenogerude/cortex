package kernel

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"cortex/api/internal/types"
)

// TestRealMachine writes a real system's boot files, so it only runs inside
// the throwaway disk that real_test.sh makes; the script then starts a virtual
// machine from it.
func TestRealMachine(t *testing.T) {
	step := os.Getenv("CORTEX_TEST_STEP")
	if step == "" {
		t.Skip("only inside real_test.sh")
	}
	s := New(Deps{Storage: "/srv/kernel"})
	sh := func(c string) string {
		t.Helper()
		o, err := exec.Command("sudo", "-n", "sh", "-c", c).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", c, err, o)
		}
		return string(o)
	}
	ok := func(_ types.KernelData, err error) types.KernelData {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		s.Wait()
		d, err := s.Data(bg)
		if err != nil || d.Error != "" {
			t.Fatal(err, d.Error)
		}
		return d
	}
	switch step {
	case "trial":
		x, err := s.Driver(bg, "ixgbe")
		if err != nil || x.Description == "" || x.Builtin || len(x.Params) != 3 || x.Params[0].Name != "allow_unsupported_sfp" || x.Params[0].Type != "bool" {
			t.Fatalf("%+v %v", x, err)
		}
		if b, err := s.Driver(bg, "tcp_cubic"); err != nil || !b.Builtin || len(b.Params) == 0 {
			t.Fatalf("%+v %v", b, err)
		}
		ok(s.SetOption(bg, types.KernelOptionRequest{Driver: "ixgbe", Name: "allow_unsupported_sfp", Value: "1"}))
		if got := sh("d=$(mktemp -d); unmkinitramfs /boot/initrd.img-* $d; cat $(find $d -name zz-cortex.conf); rm -r $d"); !strings.Contains(got, "options ixgbe allow_unsupported_sfp=1") {
			t.Fatalf("the boot image has %q", got)
		}
		d := ok(s.SetFlag(bg, types.KernelFlagRequest{Flag: "dropped=1"}))
		if d.Boot != "grub" || !d.Trials || d.Trial == nil || !strings.Contains(sh("grub-editenv list"), "next_entry=cortex-trial") {
			t.Fatalf("%+v", d)
		}
		ok(s.SetFlag(bg, types.KernelFlagRequest{Flag: "dropped=1", Remove: true}))
		if env := sh("grub-editenv list"); strings.Contains(env, "next_entry") {
			t.Fatalf("still armed: %s", env)
		}
		ok(s.SetFlag(bg, types.KernelFlagRequest{Flag: "tried.flag=1"}))
	case "keep":
		if err := os.WriteFile("/srv/kernel/kernel.json", []byte(`{"flags":["kept.flag=1"]}`), 0o600); err != nil {
			t.Fatal(err)
		}
		s.Resume()
		d := ok(types.KernelData{}, nil)
		t.Logf("%+v", d)
	}
}
