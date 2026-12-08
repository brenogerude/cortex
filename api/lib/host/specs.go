// api/lib/host/specs.go - what a machine is, as opposed to how busy it is:
// its OS, kernel, CPU, RAM and accelerators. Read once per process (none of
// it changes while Cortex runs) by one read-only shell pass over /etc, /proc
// and /sys.
package host

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"

	"cortex/api/internal/types"
)

// specsScript prints one "<key> <value>" line per fact; a source a host does
// not have prints nothing. The GPU, NPU and VPU lines name the kernel driver
// behind the device, the only name /sys gives without a PCI id database.
const specsScript = `sed -n 's/^PRETTY_NAME=//p' /etc/os-release 2>/dev/null | tr -d '"' | sed 's/^/os /'` +
	`; printf 'kernel %s\n' "$(cat /proc/sys/kernel/osrelease 2>/dev/null)"` +
	`; printf 'arch %s\n' "$(uname -m)"` +
	`; [ -r /proc/device-tree/model ] && printf 'board %s\n' "$(tr -d '\000' < /proc/device-tree/model)"` +
	`; [ -r /sys/class/dmi/id/sys_vendor ] && printf 'dmi-vendor %s\n' "$(cat /sys/class/dmi/id/sys_vendor)"` +
	`; [ -r /sys/class/dmi/id/product_family ] && printf 'dmi-family %s\n' "$(cat /sys/class/dmi/id/product_family)"` +
	`; [ -r /sys/class/dmi/id/product_version ] && printf 'dmi-family %s\n' "$(cat /sys/class/dmi/id/product_version)"` +
	`; [ -r /sys/class/dmi/id/product_name ] && printf 'dmi-product %s\n' "$(cat /sys/class/dmi/id/product_name)"` +
	`; [ -r /sys/class/dmi/id/chassis_type ] && printf 'chassis %s\n' "$(cat /sys/class/dmi/id/chassis_type)"` +
	`; [ -r /sys/class/dmi/id/board_name ] && printf 'dmi-board %s %s\n' "$(cat /sys/class/dmi/id/board_vendor 2>/dev/null)" "$(cat /sys/class/dmi/id/board_name)"` +
	`; [ -r /proc/device-tree/compatible ] && printf 'compatible %s\n' "$(tr '\000' ' ' < /proc/device-tree/compatible)"` +
	`; sed -n 's/^model name[[:space:]]*:[[:space:]]*/cpu /p; s/^CPU part[[:space:]]*:[[:space:]]*/cpu-part /p; s/^processor[[:space:]]*:.*/core/p' /proc/cpuinfo 2>/dev/null` +
	`; sed -n 's/^MemTotal:[[:space:]]*\([0-9]*\) kB/mem-kb \1/p' /proc/meminfo 2>/dev/null` +
	`; for c in /sys/class/drm/card[0-9]*; do [ -e "$c/device/driver" ] && printf 'drm %s\n' "$(basename "$(readlink "$c/device/driver")")"; done` +
	`; for d in /sys/class/devfreq/*gpu*; do [ -e "$d/device/driver" ] && printf 'drm %s\n' "$(basename "$(readlink "$d/device/driver")")"; done` +
	`; for d in /sys/class/devfreq/*npu*; do [ -e "$d/device/driver" ] && printf 'npu %s\n' "$(basename "$(readlink "$d/device/driver")")"; done` +
	`; for d in /sys/class/accel/accel[0-9]*; do [ -e "$d/device/driver" ] && printf 'npu %s\n' "$(basename "$(readlink "$d/device/driver")")"; done` +
	`; for d in /proc/mpp_service/*/; do [ -d "$d" ] && printf 'vpu %s\n' "$(basename "$d")"; done; true`

// Specs reads this machine's specs. An error means the shell could not run
// at all (a non-Linux host); the caller shows no specs.
func Specs(ctx context.Context) (types.HostSpecs, error) {
	out, err := exec.CommandContext(ctx, "sh", "-c", specsScript).Output()
	if err != nil {
		return types.HostSpecs{}, fmt.Errorf("host specs: %w", err)
	}
	return ParseSpecs(string(out)), nil
}

// armParts names the Arm cores by the "CPU part" id of /proc/cpuinfo: arm64
// kernels print no model name, only these ids.
var armParts = map[string]string{
	"0xd03": "Cortex-A53", "0xd04": "Cortex-A35", "0xd05": "Cortex-A55", "0xd07": "Cortex-A57",
	"0xd08": "Cortex-A72", "0xd09": "Cortex-A73", "0xd0a": "Cortex-A75", "0xd0b": "Cortex-A76",
	"0xd0d": "Cortex-A77", "0xd41": "Cortex-A78", "0xd44": "Cortex-X1", "0xd46": "Cortex-A510",
	"0xd47": "Cortex-A710", "0xd48": "Cortex-X2", "0xd4d": "Cortex-A715", "0xd4e": "Cortex-X3",
	"0xd80": "Cortex-A520", "0xd81": "Cortex-A720", "0xd82": "Cortex-X4",
}

// gpuNames reads a GPU kernel driver as the family it drives.
var gpuNames = map[string]string{
	"i915": "Intel graphics", "xe": "Intel graphics", "amdgpu": "AMD graphics", "radeon": "AMD graphics",
	"nouveau": "NVIDIA graphics", "nvidia": "NVIDIA graphics", "mali": "Arm Mali", "panthor": "Arm Mali",
	"panfrost": "Arm Mali", "bifrost": "Arm Mali", "lima": "Arm Mali", "v3d": "Broadcom VideoCore",
}

// npuNames reads an NPU kernel driver as the accelerator it drives.
var npuNames = map[string]string{
	"rknpu": "Rockchip NPU", "intel_vpu": "Intel NPU", "amdxdna": "AMD XDNA NPU",
}

// ParseSpecs reads the output of specsScript (see there for each key).
func ParseSpecs(text string) types.HostSpecs {
	var s types.HostSpecs
	var parts []string
	var soc, dmiVendor, dmiFamily, dmiProduct, dmiBoard, chassis string
	gpus, npus, vpus := []string{}, []string{}, []string{}
	for _, line := range strings.Split(text, "\n") {
		key, val, _ := strings.Cut(strings.TrimSpace(line), " ")
		val = strings.TrimSpace(val)
		switch key {
		case "os":
			s.OS = val
		case "kernel":
			s.Kernel = val
		case "arch":
			s.Arch = val
		case "board":
			s.Board = val
		case "dmi-vendor":
			dmiVendor = val
		case "dmi-family":
			// The marketing name (ThinkCentre M720s) where a vendor files it;
			// a bare version number ("1.0") is not a name.
			if dmiFamily == "" && strings.ContainsAny(strings.ToLower(val), "abcdefghijklmnopqrstuvwxyz") && firstReal(val) != "" {
				dmiFamily = val
			}
		case "dmi-product":
			dmiProduct = val
		case "dmi-board":
			dmiBoard = val
		case "chassis":
			chassis = val
		case "compatible":
			if f := strings.Fields(val); len(f) > 0 {
				soc = socName(f[len(f)-1])
			}
		case "cpu":
			if s.CPU == "" {
				s.CPU = strings.Join(strings.Fields(val), " ")
			}
		case "cpu-part":
			parts = append(parts, armParts[strings.ToLower(val)])
		case "core":
			s.Cores++
		case "mem-kb":
			kb, _ := strconv.ParseInt(val, 10, 64)
			s.MemBytes = kb * 1024
		case "drm":
			if n, ok := gpuNames[val]; ok {
				gpus = appendNew(gpus, n+" ("+val+")")
			}
		case "npu":
			n := npuNames[val]
			if n == "" {
				n = "NPU"
			}
			npus = appendNew(npus, n+" ("+val+")")
		case "vpu":
			vpus = appendNew(vpus, val)
		}
	}
	if s.CPU == "" {
		s.CPU = armCPU(soc, parts)
	}
	s.Form = chassisForm(chassis)
	if s.Board != "" {
		s.Form = "board" // the device tree names it: a single-board computer
	}
	if s.Board == "" {
		if name := firstReal(dmiFamily, dmiProduct); name != "" {
			s.Board = strings.TrimSpace(vendorCase(firstReal(dmiVendor)) + " " + name)
		} else {
			s.Board = firstReal(dmiBoard)
		}
	}
	s.GPU = strings.Join(gpus, ", ")
	s.NPU = strings.Join(npus, ", ")
	if len(vpus) > 0 {
		s.VPU = fmt.Sprintf("Rockchip MPP (%d engines)", len(vpus))
	}
	return s
}

// chassisForm reads an SMBIOS chassis type number (DMI chassis_type) as the
// machine's shape; an unknown or unset type says nothing.
func chassisForm(t string) string {
	switch t {
	case "3", "4", "5", "6", "7", "13", "15", "16", "24", "35", "36":
		return "desktop" // desktop, tower, all-in-one, sealed, mini PC, stick PC
	case "8", "9", "10", "14", "30", "31", "32":
		return "laptop" // portable, laptop, notebook, sub-notebook, tablet, convertible, detachable
	case "17", "23", "25", "28", "29":
		return "server" // server chassis, rack mount, multi-system, blade
	}
	return ""
}

// armCPU names an Arm CPU by its SoC and core clusters, e.g. "Rockchip
// RK3588S (4x Cortex-A76 + 4x Cortex-A55)".
func armCPU(soc string, parts []string) string {
	count := map[string]int{}
	var order []string
	for _, p := range parts {
		if p == "" {
			continue
		}
		if count[p] == 0 {
			order = append(order, p)
		}
		count[p]++
	}
	sort.SliceStable(order, func(i, j int) bool { return order[i] > order[j] })
	clusters := make([]string, len(order))
	for i, p := range order {
		clusters[i] = fmt.Sprintf("%dx %s", count[p], p)
	}
	switch {
	case soc != "" && len(clusters) > 0:
		return soc + " (" + strings.Join(clusters, " + ") + ")"
	case soc != "":
		return soc
	}
	return strings.Join(clusters, " + ")
}

// socName reads the last device-tree compatible ("rockchip,rk3588s") as a
// name ("Rockchip RK3588S").
func socName(c string) string {
	vendor, part, ok := strings.Cut(c, ",")
	if !ok {
		return ""
	}
	if vendor != "" {
		vendor = strings.ToUpper(vendor[:1]) + vendor[1:]
	}
	return vendor + " " + strings.ToUpper(part)
}

// firstReal is the first DMI name a vendor actually filled in.
func firstReal(names ...string) string {
	for _, n := range names {
		n = strings.Join(strings.Fields(n), " ")
		l := strings.ToLower(n)
		if n == "" || strings.Contains(l, "to be filled") || strings.Contains(l, "default string") ||
			strings.Contains(l, "system product name") || strings.Contains(l, "not specified") {
			continue
		}
		return n
	}
	return ""
}

// vendorCase writes an all-caps vendor the way it is spelled ("LENOVO" ->
// "Lenovo"); short ones (HP, ASUS, MSI) stay as they are.
func vendorCase(v string) string {
	if len(v) <= 4 || strings.ToUpper(v) != v || strings.Contains(v, " ") {
		return v
	}
	return v[:1] + strings.ToLower(v[1:])
}

func appendNew(xs []string, x string) []string {
	for _, v := range xs {
		if v == x {
			return xs
		}
	}
	return append(xs, x)
}
