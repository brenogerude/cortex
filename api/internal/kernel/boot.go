package kernel

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"cortex/api/lib/privfs"
)

const (
	// modprobeFile sorts last, so what is set here wins over other files.
	modprobeFile = "/etc/modprobe.d/zz-cortex.conf"
	grubConf     = "/etc/default/grub.d/99-cortex.cfg"
	grubScript   = "/etc/grub.d/43_cortex"
	grubCfg      = "/boot/grub/grub.cfg"
	grubEnv      = "/boot/grub/grubenv"
	trialEntry   = "cortex-trial"
	extlinuxConf = "/boot/extlinux/extlinux.conf"
	kernelLine   = "/etc/kernel/cmdline"
	staleImage   = "?"
)

// trialScript adds a copy of the system's own first entry with the flags on
// trial, so it follows kernel updates. savedefault would make it the default.
const trialScript = `#!/bin/sh
# Written by Cortex (Kernel page).
set -e
[ -n "$CORTEX_TRIAL" ] || exit 0
GRUB_CMDLINE_LINUX_DEFAULT="$CORTEX_BASE $CORTEX_TRIAL" /etc/grub.d/10_linux 2>/dev/null | awk '
done { next }
/^menuentry / { on = 1; print "menuentry \047Cortex trial start\047 $menuentry_id_option \047` + trialEntry + `\047 {"; next }
on && !/savedefault/ { print }
on && /^}/ { done = 1 }'
`

type loader struct {
	kind   string // grub, extlinux or ""
	trials bool
}

func (s *Service) loader(ctx context.Context) loader {
	switch {
	case s.exists(extlinuxConf):
		return loader{kind: "extlinux"}
	case !s.exists("/etc/default/grub") || !s.exists(grubCfg) || !s.exists("/usr/sbin/update-grub"):
		return loader{}
	}
	return loader{kind: "grub", trials: s.canTry(ctx)}
}

// canTry says whether GRUB can forget the trial as it starts it. It cannot
// write to these filesystems and devices, and would start it forever.
func (s *Service) canTry(ctx context.Context) bool {
	if !s.exists("/usr/sbin/grub-reboot") || !s.exists("/etc/grub.d/10_linux") {
		return false
	}
	out, err := s.d.Run(ctx, []string{"findmnt", "-n", "-o", "FSTYPE,SOURCE", "-T", s.at("/boot/grub")})
	f := strings.Fields(out)
	return err == nil && len(f) == 2 && slices.Contains([]string{"ext2", "ext3", "ext4", "vfat", "xfs"}, f[0]) &&
		strings.HasPrefix(f[1], "/dev/") && !strings.HasPrefix(f[1], "/dev/mapper/") && !strings.HasPrefix(f[1], "/dev/dm-") && !strings.HasPrefix(f[1], "/dev/md")
}

func renderOptions(os []option) string {
	if len(os) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("# Written by Cortex (Kernel page); edits here are overwritten.\n")
	for _, o := range os {
		fmt.Fprintf(&b, "options %s %s=%s\n", o.Driver, o.Name, o.Value)
	}
	return b.String()
}

// apply makes the system files say what st says. It does nothing where they
// already do.
func (s *Service) apply(ctx context.Context, st *state) error {
	if err := s.applyOptions(ctx, st); err != nil {
		return err
	}
	// After the image: making it may write extlinux.conf again.
	switch b := s.loader(ctx); b.kind {
	case "grub":
		return s.applyGrub(ctx, st)
	case "extlinux":
		return s.applyExtlinux(st)
	}
	return nil
}

// run runs a tool and answers with the last thing it said when it fails.
func (s *Service) run(ctx context.Context, argv ...string) (string, error) {
	out, err := s.d.Run(ctx, argv)
	if err == nil {
		return out, nil
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		return out, fmt.Errorf("%s: %s", argv[0], last)
	}
	return out, err
}

// put writes one of Cortex's own files, or removes it when text is empty; it
// says whether that changed anything.
func (s *Service) put(ctx context.Context, path, text string, mode os.FileMode) (bool, error) {
	old, err := os.ReadFile(s.at(path))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if (err == nil) == (text != "") && string(old) == text {
		return false, nil
	}
	if text == "" {
		return true, privfs.Remove(s.at(path))
	}
	if _, err := s.run(ctx, "mkdir", "-p", s.at(filepath.Dir(path))); err != nil {
		return false, err
	}
	return true, privfs.WriteFileAtomic(s.at(path), []byte(text), mode)
}

// applyOptions writes the driver options and makes the boot images again: a
// driver loaded from the image reads the copy in there.
func (s *Service) applyOptions(ctx context.Context, st *state) error {
	text := renderOptions(st.Options)
	changed, err := s.put(ctx, modprobeFile, text, 0o644)
	if err != nil {
		return err
	}
	if !changed && st.Image == text {
		return nil
	}
	if s.exists("/usr/sbin/update-initramfs") {
		if _, err := s.run(ctx, "update-initramfs", "-u", "-k", "all"); err != nil {
			return err
		}
	}
	st.Image = text
	return nil
}

func (s *Service) applyGrub(ctx context.Context, st *state) error {
	waiting := st.Trial != nil && s.trialState(st.Trial) == "waiting"
	conf, script := "", ""
	var want []string
	if len(st.Flags) > 0 || waiting {
		conf = "# Written by Cortex (Kernel page); edits here are overwritten.\n" +
			"export CORTEX_BASE=\"$GRUB_CMDLINE_LINUX_DEFAULT\"\n" +
			"export CORTEX_TRIAL=\"\"\n"
		if len(st.Flags) > 0 {
			conf += "GRUB_CMDLINE_LINUX_DEFAULT=\"$CORTEX_BASE " + strings.Join(st.Flags, " ") + "\"\n"
			want = append(want, strings.Join(st.Flags, " "))
		}
	}
	if waiting {
		line := strings.TrimSpace(strings.Join(st.Trial.Flags, " ") + " " + trialPanic + " " + trialMark + st.Trial.ID)
		conf = strings.Replace(conf, "CORTEX_TRIAL=\"\"", "CORTEX_TRIAL=\""+line+"\"", 1)
		script = trialScript
		want = append(want, line, "'"+trialEntry+"'")
	}
	// A trial taken back must not start.
	env, _ := s.d.Run(ctx, []string{"grub-editenv", s.at(grubEnv), "list"})
	armed := slices.Contains(strings.Split(env, "\n"), "next_entry="+trialEntry)
	if armed && !waiting {
		if _, err := s.run(ctx, "grub-editenv", s.at(grubEnv), "unset", "next_entry"); err != nil {
			return err
		}
	}
	c1, err := s.put(ctx, grubConf, conf, 0o644)
	if err != nil {
		return err
	}
	c2, err := s.put(ctx, grubScript, script, 0o755)
	if err != nil {
		return err
	}
	if c1 || c2 || !s.grubHas(ctx, want) {
		if _, err := s.run(ctx, "update-grub"); err != nil {
			return err
		}
		if !s.grubHas(ctx, want) {
			return errors.New("update-grub did not take the flags: something else rewrites this machine's boot menu")
		}
	}
	if waiting && !armed {
		_, err = s.run(ctx, "grub-reboot", trialEntry)
	}
	return err
}

func (s *Service) grubHas(ctx context.Context, want []string) bool {
	if len(want) == 0 {
		return true
	}
	cfg, err := s.d.Run(ctx, []string{"cat", s.at(grubCfg)})
	return err == nil && !slices.ContainsFunc(want, func(w string) bool { return !strings.Contains(cfg, w) })
}

// applyExtlinux edits the command lines in place: this boot loader has no file
// of its own for Cortex. The rest of each line, the Disks page's argument
// included, stays.
func (s *Service) applyExtlinux(st *state) error {
	if len(st.Flags) == 0 && len(st.Written) == 0 {
		return nil
	}
	for _, path := range []string{extlinuxConf, kernelLine} {
		old, err := os.ReadFile(s.at(path))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		next, lines := setFlags(string(old), st.Written, st.Flags, path == extlinuxConf)
		if path == extlinuxConf && lines == 0 {
			return errors.New(path + " has no command line to write to")
		}
		if next == string(old) {
			continue
		}
		fi, err := os.Stat(s.at(path))
		if err != nil {
			return err
		}
		dir := filepath.Join(s.d.Storage, "backups", "boot")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("back up %s: %w", path, err)
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(path)+"."+time.Now().UTC().Format("20060102T150405Z")), old, 0o600); err != nil {
			return fmt.Errorf("back up %s: %w", path, err)
		}
		if err := privfs.WriteFileAtomic(s.at(path), []byte(next), fi.Mode().Perm()); err != nil {
			return fmt.Errorf("write %s: %w", path, err)
		}
	}
	st.Written = slices.Clone(st.Flags)
	return nil
}

// setFlags takes drop out of every kernel command line of a boot file and adds
// flags at the end: the append lines of extlinux.conf, or the first line of
// /etc/kernel/cmdline. It says how many lines it found.
func setFlags(text string, drop, flags []string, extlinux bool) (string, int) {
	lines := strings.Split(text, "\n")
	n := 0
	for i, l := range lines {
		body := strings.TrimLeft(l, " \t")
		head := l[:len(l)-len(body)]
		if extlinux {
			if len(body) < 7 || !strings.EqualFold(body[:6], "append") || !strings.ContainsAny(body[6:7], " \t") {
				continue
			}
			head, body = head+body[:7], body[7:]
		} else if i > 0 {
			break
		}
		n++
		toks := strings.Fields(body)
		if slices.Equal(toks, append(slices.DeleteFunc(slices.Clone(toks), func(t string) bool { return slices.Contains(flags, t) }), flags...)) &&
			!slices.ContainsFunc(toks, func(t string) bool { return slices.Contains(drop, t) && !slices.Contains(flags, t) }) {
			continue
		}
		toks = slices.DeleteFunc(toks, func(t string) bool { return slices.Contains(drop, t) || slices.Contains(flags, t) })
		lines[i] = head + strings.Join(append(toks, flags...), " ")
	}
	return strings.Join(lines, "\n"), n
}
