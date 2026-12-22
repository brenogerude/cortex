package kernel

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"cortex/api/internal/types"
)

// Catalog is what the two dialogs offer, all of it read from the machine: its
// hardware and the drivers in use, every driver its kernel has, and the
// options of the parts built into the kernel.
func (s *Service) Catalog(ctx context.Context) types.KernelCatalog {
	return types.KernelCatalog{InUse: s.driversHere(ctx), Drivers: s.allDrivers(), Flags: s.builtinFlags()}
}

func (s *Service) modulesDir() string { return "/lib/modules/" + s.read(releasePath) }

// driversHere are the drivers with options that are loaded, or that a device
// without a driver would take, each with the hardware it runs.
func (s *Service) driversHere(ctx context.Context) []types.KernelDriverUse {
	devices := map[string][]string{} // driver: sysfs paths
	for _, d := range s.loadedDrivers() {
		devices[d] = nil
	}
	paths, _ := filepath.Glob(s.at("/sys/bus/*/devices/*"))
	for _, p := range paths {
		if m, err := os.Readlink(filepath.Join(p, "driver", "module")); err == nil {
			d := filepath.Base(m)
			if _, loaded := devices[d]; loaded {
				devices[d] = append(devices[d], p)
			}
			continue
		}
		bus := filepath.Base(filepath.Dir(filepath.Dir(p)))
		alias, err := os.ReadFile(filepath.Join(p, "modalias"))
		if err != nil || (bus != "pci" && bus != "usb") {
			continue
		}
		if _, err := os.Stat(filepath.Join(p, "driver")); err == nil {
			continue // run by a part of the kernel itself
		}
		out, err := s.d.Run(ctx, []string{"modprobe", "-R", strings.TrimSpace(string(alias))})
		if err != nil {
			continue
		}
		for _, d := range strings.Fields(out) {
			devices[driverName(d)] = append(devices[driverName(d)], p)
		}
	}
	if len(devices) == 0 {
		return []types.KernelDriverUse{}
	}
	names := s.deviceNames(ctx, devices)
	argv := []string{"modinfo", "-0"}
	for d := range devices {
		argv = append(argv, d)
	}
	slices.Sort(argv[2:])
	info, _ := s.d.Run(ctx, argv) // one it cannot find does not hide the others
	out := []types.KernelDriverUse{}
	for _, part := range strings.Split(info, "filename:")[1:] {
		d := parseModinfo("filename:" + part)
		paths, here := devices[d.Name]
		if !here || len(d.Params) == 0 {
			continue
		}
		u := types.KernelDriverUse{Name: d.Name, Description: d.Description, Devices: []string{}}
		for _, p := range paths {
			if n := names[p]; n != "" && !slices.Contains(u.Devices, n) {
				u.Devices = append(u.Devices, n)
			}
		}
		out = append(out, u)
	}
	slices.SortStableFunc(out, func(a, b types.KernelDriverUse) int {
		if (len(a.Devices) > 0) != (len(b.Devices) > 0) {
			return len(b.Devices) - len(a.Devices)
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

// deviceNames asks udev what the devices are called, by sysfs path.
func (s *Service) deviceNames(ctx context.Context, devices map[string][]string) map[string]string {
	real := map[string][]string{} // DEVPATH: the paths that lead to it
	argv := []string{"udevadm", "info", "--query=property"}
	root, _ := filepath.EvalSymlinks(s.at("/sys"))
	for _, paths := range devices {
		for _, p := range paths {
			r, err := filepath.EvalSymlinks(p)
			if err != nil {
				continue
			}
			argv = append(argv, p)
			dev := strings.TrimPrefix(r, root)
			real[dev] = append(real[dev], p)
		}
	}
	names := map[string]string{}
	if len(real) == 0 {
		return names
	}
	out, _ := s.d.Run(ctx, argv)
	for _, part := range strings.Split("\n"+out, "\nDEVPATH=")[1:] {
		dev, rest, _ := strings.Cut(part, "\n")
		prop := map[string]string{}
		for _, l := range strings.Split(rest, "\n") {
			k, v, _ := strings.Cut(l, "=")
			prop[k] = strings.TrimSpace(v)
		}
		model := first(prop["ID_MODEL_FROM_DATABASE"], strings.ReplaceAll(prop["ID_MODEL"], "_", " "))
		if model == "" {
			continue
		}
		vendor := first(prop["ID_VENDOR_FROM_DATABASE"], strings.ReplaceAll(prop["ID_VENDOR"], "_", " "))
		for _, p := range real[dev] {
			names[p] = strings.TrimSpace(vendor + " " + model)
		}
	}
	return names
}

func first(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// allDrivers are the names of every driver file of the running kernel.
func (s *Service) allDrivers() []string {
	out := []string{}
	for _, l := range strings.Split(s.read(s.modulesDir()+"/modules.dep"), "\n") {
		path, _, ok := strings.Cut(l, ":")
		if name, _, ko := strings.Cut(filepath.Base(path), ".ko"); ok && ko {
			out = append(out, driverName(name))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// builtinFlags are the options of the parts built into the kernel, which take
// them as boot flags. The kernel's other flags are listed nowhere on a machine.
func (s *Service) builtinFlags() []types.KernelParam {
	byName := map[string]*types.KernelParam{}
	for _, l := range strings.Split(s.read(s.modulesDir()+"/modules.builtin.modinfo"), "\x00") {
		key, v, _ := strings.Cut(l, "=")
		module, field, _ := strings.Cut(key, ".")
		name, text, ok := strings.Cut(v, ":")
		if !ok || (field != "parm" && field != "parmtype") {
			continue
		}
		flag := module + "." + name
		p := byName[flag]
		if p == nil {
			p = &types.KernelParam{Name: flag, Live: s.read(filepath.Join(sysModule, driverName(module), "parameters", name))}
			byName[flag] = p
		}
		if field == "parm" {
			p.Description = strings.TrimSpace(text)
		} else {
			p.Type = text
		}
	}
	out := []types.KernelParam{}
	for _, p := range byName {
		if checkFlag(p.Name) == nil {
			out = append(out, *p)
		}
	}
	slices.SortFunc(out, func(a, b types.KernelParam) int { return strings.Compare(a.Name, b.Name) })
	return out
}
