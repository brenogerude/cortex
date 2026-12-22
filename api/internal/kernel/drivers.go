package kernel

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"cortex/api/internal/types"
)

const sysModule = "/sys/module"

// driverName is how the kernel spells a module.
func driverName(n string) string { return strings.ReplaceAll(strings.TrimSpace(n), "-", "_") }

// loadedDrivers are the modules in use that show an option.
func (s *Service) loadedDrivers() []string {
	out := []string{}
	mods, _ := filepath.Glob(s.at(sysModule + "/*/initstate"))
	for _, m := range mods {
		if _, err := os.Stat(filepath.Join(filepath.Dir(m), "parameters")); err == nil {
			out = append(out, filepath.Base(filepath.Dir(m)))
		}
	}
	return out
}

// liveValue is what the running driver uses; false when it does not show it.
func (s *Service) liveValue(ctx context.Context, driver, name string) (string, bool) {
	path := s.at(filepath.Join(sysModule, driver, "parameters", name))
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrPermission) {
		o, rerr := s.d.Run(ctx, []string{"cat", path})
		b, err = []byte(o), rerr
	}
	return strings.TrimSpace(string(b)), err == nil
}

func (s *Service) optionState(ctx context.Context, o option) (live, state string) {
	if !s.exists(filepath.Join(sysModule, o.Driver)) {
		return "", "unloaded"
	}
	fresh := o.Boot == s.read(bootIDPath)
	live, ok := s.liveValue(ctx, o.Driver, o.Name)
	switch {
	case ok && sameValue(o.Value, live):
		return live, "active"
	case fresh:
		return live, "restart"
	case !ok:
		return "", "hidden"
	}
	return live, "differs"
}

// sameValue compares a value as written with one as the kernel prints it:
// 1 and Y, 0x10 and 16, and a list by the entries written.
func sameValue(want, live string) bool {
	if want == live {
		return true
	}
	if live == "Y" || live == "N" {
		on, ok := boolOf(want)
		return ok && on == (live == "Y")
	}
	w, l := strings.Split(want, ","), strings.Split(live, ",")
	if len(w) > len(l) {
		return false
	}
	if len(l) > 1 {
		for i := range w {
			if !sameValue(w[i], l[i]) {
				return false
			}
		}
		return true
	}
	a, aok := numberOf(want)
	b, bok := numberOf(live)
	return aok && bok && a == b
}

// Driver describes a driver of this machine's kernel and its options.
func (s *Service) Driver(ctx context.Context, name string) (types.KernelDriver, error) {
	return s.driver(ctx, name)
}

func (s *Service) driver(ctx context.Context, name string) (types.KernelDriver, error) {
	name = strings.TrimSpace(name)
	if !nameRe.MatchString(name) {
		return types.KernelDriver{}, invalid("write a driver's name")
	}
	out, err := s.d.Run(ctx, []string{"modinfo", "-0", name})
	d := parseModinfo(out)
	if err != nil || d.Name == "" {
		return types.KernelDriver{}, invalid("this kernel has no driver called %s", name)
	}
	d.Loaded = s.exists(filepath.Join(sysModule, d.Name))
	for i, p := range d.Params {
		d.Params[i].Live, _ = s.liveValue(ctx, d.Name, p.Name)
	}
	return d, nil
}

var (
	storageRe = regexp.MustCompile(`/(drivers/(ata|scsi|nvme|mmc|md|block|usb/storage|ufs|virtio)|fs)/`)
	parmRe    = regexp.MustCompile(`^([A-Za-z0-9_.-]+):(.*)$`)
	typeRe    = regexp.MustCompile(`^(?s:(.*?))\s*\(((?:array of )?(?:bool|invbool|byte|short|ushort|int|uint|long|ulong|hexint|ullong|charp|string))\)$`)
)

// parseModinfo reads `modinfo -0`: fields end in NUL and are either
// "key: value" or key=value, depending on the field and the version. A name
// that is an alias brings several drivers; the first counts.
func parseModinfo(out string) types.KernelDriver {
	d := types.KernelDriver{Params: []types.KernelParam{}}
	files := 0
	for _, f := range strings.Split(out, "\x00") {
		i := strings.IndexAny(f, ":=")
		if i < 0 {
			continue
		}
		key, v := strings.TrimSpace(f[:i]), strings.TrimSpace(f[i+1:])
		switch key {
		case "filename":
			if files++; files > 1 {
				return d
			}
			d.Builtin = v == "(builtin)"
			d.Storage = storageRe.MatchString(v)
		case "name":
			d.Name = driverName(v)
		case "description":
			if d.Description == "" {
				d.Description = v
			}
		case "parm":
			m := parmRe.FindStringSubmatch(v)
			if m == nil {
				continue
			}
			p := types.KernelParam{Name: m[1], Description: strings.TrimSpace(m[2])}
			if t := typeRe.FindStringSubmatch(p.Description); t != nil {
				p.Description, p.Type = strings.TrimSpace(t[1]), t[2]
			} else if typeRe.MatchString("(" + p.Description + ")") {
				p.Description, p.Type = "", p.Description
			}
			d.Params = append(d.Params, p)
		}
	}
	slices.SortFunc(d.Params, func(a, b types.KernelParam) int { return strings.Compare(a.Name, b.Name) })
	return d
}
