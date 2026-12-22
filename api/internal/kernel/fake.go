package kernel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// FakeMachine is a machine that starts from GRUB or extlinux, its files in a
// folder, for the dev loop (SYSTEM_MOCK=1) and the tests.
type FakeMachine struct {
	mu      sync.Mutex
	Root    string
	Delay   time.Duration // of making the boot files
	Fail    string        // this command fails
	Broken  string        // a start with this flag does not come up
	FS      string        // of /boot/grub
	Argv    [][]string    // every command run
	boots   int
	exlinux bool
}

const fakeModinfo = "filename:       /lib/modules/6.12.122/kernel/drivers/net/ethernet/intel/ixgbe/ixgbe.ko.xz\x00license=GPL v2\x00" +
	"description=Intel(R) 10 Gigabit PCI Express Network Driver\x00name=ixgbe\x00" +
	"parm:           max_vfs:Maximum number of virtual functions to allocate per physical function - default is zero and maximum value is 63. (Deprecated) (uint)\x00" +
	"parm:           allow_unsupported_sfp:Allow unsupported and untested SFP+ modules on 82599-based adapters (bool)\x00" +
	"parm:           debug:Debug level (0=none,...,16=all) (int)\x00"

var fakeDrivers = map[string]string{
	"ixgbe": fakeModinfo,
	"e1000e": "filename:       /lib/modules/6.12.122/kernel/drivers/net/ethernet/intel/e1000e/e1000e.ko.xz\x00description=Intel(R) PRO/1000 Network Driver\x00name=e1000e\x00" +
		"parm:           copybreak:Maximum size of packet that is copied to a new buffer on receive (uint)\x00parm:           SmartPowerDownEnable:Enable PHY smart power down (array of int)\x00",
	"nvme_core": "filename:       /lib/modules/6.12.122/kernel/drivers/nvme/host/nvme-core.ko.xz\x00name=nvme_core\x00parm:           io_timeout:timeout in seconds for I/O (uint)\x00",
	"r8169":     "filename:       /lib/modules/6.12.122/kernel/drivers/net/ethernet/realtek/r8169.ko.xz\x00description=RealTek RTL-8169 Gigabit Ethernet driver\x00name=r8169\x00parm:           debug:Debug verbosity level (int)\x00",
	"tcp_cubic": "filename:       (builtin)\x00name=tcp_cubic\x00parm:           beta:beta for multiplicative increase (int)\x00",
}

const fakePCI = "/sys/devices/pci"

var fakeDevices = map[string]string{
	"0000:00:1f.6": "Ethernet Connection (7) I219-V",
	"0000:01:00.0": "82599ES 10-Gigabit SFI/SFP+ Network Connection",
	"0000:02:00.0": "RTL8111/8168/8411 PCI Express Gigabit Ethernet Controller",
}

// NewFakeMachine makes one under root, or goes on with the one there.
func NewFakeMachine(root string, extlinux bool) (*FakeMachine, error) {
	f := &FakeMachine{Root: root, FS: "ext4 /dev/sda2", exlinux: extlinux}
	files := map[string]string{
		releasePath: "6.12.122+deb13-amd64\n",
		"/etc/modprobe.d/intel-microcode-blacklist.conf":            "blacklist microcode\n",
		"/usr/lib/modprobe.d/systemd.conf":                          "options bonding max_bonds=0\noptions dummy numdummies=0\n",
		"/usr/sbin/update-initramfs":                                "",
		sysModule + "/e1000e/initstate":                             "live\n",
		sysModule + "/e1000e/parameters/copybreak":                  "256\n",
		sysModule + "/nvme_core/initstate":                          "live\n",
		sysModule + "/nvme_core/parameters/io_timeout":              "30\n",
		"/usr/lib/modprobe.d/aliases.conf":                          "options snd-pcsp index=-2\n",
		sysModule + "/bonding/initstate":                            "live\n",
		sysModule + "/workqueue/parameters/power_efficient":         "N\n",
		"/lib/modules/6.12.122+deb13-amd64/modules.dep":             "kernel/net/ixgbe.ko.xz: kernel/drivers/mdio.ko.xz\nkernel/net/e1000e.ko.xz:\nkernel/nvme/nvme-core.ko.xz:\nkernel/net/r8169.ko.xz:\n",
		"/lib/modules/6.12.122+deb13-amd64/modules.builtin.modinfo": "workqueue.parmtype=power_efficient:bool\x00workqueue.parm=power_efficient:Save power\x00workqueue.license=GPL\x00pcie_aspm.parmtype=policy:string\x00",
		fakePCI + "/0000:00:1f.6/modalias":                          "pci:nic\n",
		fakePCI + "/0000:01:00.0/modalias":                          "pci:sfp\n",
		fakePCI + "/0000:02:00.0/modalias":                          "pci:new\n",
		fakePCI + "/0000:03:00.0/modalias":                          "pci:unknown\n",
		sysModule + "/ixgbe/initstate":                              "live\n",
		sysModule + "/ixgbe/parameters/allow_unsupported_sfp":       "N\n",
	}
	if extlinux {
		files[extlinuxConf] = "label l0\n\tlinux /boot/vmlinuz\n\tappend root=UUID=1 rw usb-storage.quirks=2109:0715:u\n"
		files[kernelLine] = "root=UUID=1 rw usb-storage.quirks=2109:0715:u\n"
	} else {
		files["/etc/default/grub"] = "GRUB_CMDLINE_LINUX_DEFAULT=\"quiet\"\n"
		files["/usr/sbin/update-grub"] = ""
		files["/usr/sbin/grub-reboot"] = ""
		files["/etc/grub.d/10_linux"] = ""
		files[grubCfg] = "linux /vmlinuz root=UUID=1 ro quiet\n"
		files[grubEnv] = ""
	}
	if _, err := os.Stat(f.at(releasePath)); err == nil {
		files = nil
	}
	for p, text := range files {
		if err := f.write(p, text); err != nil {
			return nil, err
		}
	}
	if files == nil {
		return f, nil
	}
	for dev, driver := range map[string]string{"0000:00:1f.6": "e1000e", "0000:01:00.0": "ixgbe"} {
		dir := f.at(fakePCI + "/" + dev + "/driver")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		if err := os.Symlink(f.at(sysModule+"/"+driver), dir+"/module"); err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(f.at("/sys/bus/pci"), 0o755); err != nil {
		return nil, err
	}
	if err := os.Symlink("../../devices/pci", f.at("/sys/bus/pci/devices")); err != nil {
		return nil, err
	}
	return f, f.Boot()
}

func (f *FakeMachine) at(p string) string { return filepath.Join(f.Root, p) }

func (f *FakeMachine) write(p, text string) error {
	if err := os.MkdirAll(filepath.Dir(f.at(p)), 0o755); err != nil {
		return err
	}
	return os.WriteFile(f.at(p), []byte(text), 0o644)
}

func (f *FakeMachine) read(p string) string {
	b, _ := os.ReadFile(f.at(p))
	return string(b)
}

// Boot restarts it: once with the entry GRUB was told to use, and, when that
// does not come up, again as someone cutting its power would.
func (f *FakeMachine) Boot() error {
	line := ""
	if f.exlinux {
		_, line, _ = strings.Cut(f.read(extlinuxConf), "append ")
		line, _, _ = strings.Cut(line, "\n")
	} else {
		for _, l := range strings.Split(f.read(grubCfg), "\n") {
			v, ok := strings.CutPrefix(l, "linux ")
			if !ok || (strings.Contains(v, trialMark) != (strings.TrimSpace(f.read(grubEnv)) == "next_entry="+trialEntry)) {
				continue
			}
			line = "BOOT_IMAGE=" + v
		}
		if err := f.write(grubEnv, ""); err != nil {
			return err
		}
		if f.Broken != "" && strings.Contains(line, f.Broken) {
			return f.Boot()
		}
	}
	f.boots++
	if err := f.write(cmdlinePath, line+"\n"); err != nil {
		return err
	}
	for _, m := range regexp.MustCompile(`(?m)^options (\S+) (\w+)=(\S+)$`).FindAllStringSubmatch(f.read(modprobeFile), -1) {
		v := m[3]
		if on, ok := boolOf(v); ok && m[2] == "allow_unsupported_sfp" {
			v = map[bool]string{true: "Y", false: "N"}[on]
		}
		if err := f.write(sysModule+"/"+m[1]+"/parameters/"+m[2], v+"\n"); err != nil {
			return err
		}
	}
	return f.write(bootIDPath, fmt.Sprintf("boot-%d-%d\n", time.Now().UnixNano(), f.boots))
}

func (f *FakeMachine) Deps(storage string) Deps {
	return Deps{Run: f.run, Root: f.Root, Storage: storage}
}

func (f *FakeMachine) run(_ context.Context, argv []string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Argv = append(f.Argv, argv)
	if argv[0] == f.Fail {
		return "working\nno space left on device", errors.New("exit status 1")
	}
	switch argv[0] {
	case "mkdir":
		return "", os.MkdirAll(argv[2], 0o755)
	case "cat":
		b, err := os.ReadFile(argv[1])
		return string(b), err
	case "systemctl":
		return "active\n", nil
	case "findmnt":
		return f.FS + "\n", nil
	case "modinfo":
		out, err := "", error(nil)
		for _, n := range argv[2:] {
			if t, ok := fakeDrivers[driverName(n)]; ok {
				out += t
			} else {
				out, err = "modinfo: ERROR: Module "+n+" not found.\n"+out, errors.New("exit status 1")
			}
		}
		return out, err
	case "modprobe":
		if argv[2] == "pci:new" {
			return "r8169\n", nil
		}
		return "", errors.New("exit status 1")
	case "udevadm":
		out := ""
		for _, p := range argv[3:] {
			dev := filepath.Base(p)
			out += "DEVPATH=/devices/pci/" + dev + "\nID_VENDOR_FROM_DATABASE=" + map[bool]string{true: "Realtek", false: "Intel Corporation"}[dev == "0000:02:00.0"] + "\nID_MODEL_FROM_DATABASE=" + fakeDevices[dev] + "\n"
		}
		return out, nil
	case "update-initramfs":
		time.Sleep(f.Delay)
	case "update-grub":
		time.Sleep(f.Delay)
		conf := f.read(grubConf)
		get := func(re string) string {
			if m := regexp.MustCompile(re).FindStringSubmatch(conf); m != nil {
				return " " + m[1]
			}
			return ""
		}
		cfg := "linux /vmlinuz root=UUID=1 ro quiet" + get(`\nGRUB_CMDLINE_LINUX_DEFAULT="\$CORTEX_BASE ([^"]*)"`) + "\n"
		if t := get(`CORTEX_TRIAL="([^"]+)"`); t != "" && f.read(grubScript) != "" {
			cfg += "menuentry 'Cortex trial start' $menuentry_id_option '" + trialEntry + "' {\nlinux /vmlinuz root=UUID=1 ro quiet" + t + "\n}\n"
		}
		return "", f.write(grubCfg, cfg)
	case "grub-reboot":
		return "", f.write(grubEnv, "next_entry="+argv[1]+"\n")
	case "grub-editenv":
		if argv[2] == "unset" {
			return "", f.write(grubEnv, "")
		}
		return f.read(grubEnv), nil
	}
	return "", nil
}
