// internal/disks/bridges.go - the USB bridge mode Cortex keeps per bridge
// model: the kernel's default (UAS when offered) or forced Bulk-Only
// (usb-storage, the "u" quirk). Cortex owns the whole setting, so a fresh
// install that loads the same disk registry puts it back on its own:
//
//   - live: the usb-storage "quirks" module parameter in sysfs (Cortex's
//     entries merged with any it did not write), then each idle disk of that
//     model still on UAS is re-attached (its USB port de- and re-authorized)
//     so it comes back on the forced driver;
//   - at boot: the usb-storage.quirks= kernel argument in the boot config
//     (extlinux.conf, and /etc/kernel/cmdline that regenerates it), so disks
//     mounted before Cortex starts come up in that mode too. The previous
//     file is kept under <storage>/backups/boot before each change.
//
// A disk whose filesystem is mounted (a pool member counts, even when
// /proc/mounts names another member) is never re-attached: that would pull it
// out from under the pool. It takes the mode at the next boot instead.
package disks

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/privfs"
)

// Bridge modes.
const (
	BridgeAuto       = "auto"
	BridgeUsbStorage = "usb-storage"
)

var bridgeIDRe = regexp.MustCompile(`^[0-9a-f]{4}:[0-9a-f]{4}$`)

// Package vars so tests can point them at fixture trees.
var (
	quirksParam   = "/sys/module/usb_storage/parameters/quirks"
	usbDevicesDir = "/sys/bus/usb/devices"
	sysFsBtrfs    = "/sys/fs/btrfs"
	bootFiles     = []string{"/boot/extlinux/extlinux.conf", "/etc/kernel/cmdline"}
	reattachPause = 3 * time.Second
	reattachEvery = 5 * time.Minute
)

const bootArg = "usb-storage.quirks="

// mergeQuirks rebuilds a quirks list: entries for the bridge models Cortex
// manages (every key of modes) are replaced by Cortex's choice; anything
// else already there is kept as it was.
func mergeQuirks(current string, modes map[string]string) string {
	var keep []string
	for _, e := range strings.Split(current, ",") {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		f := strings.SplitN(strings.ToLower(e), ":", 3)
		if len(f) >= 2 {
			if _, managed := modes[f[0]+":"+f[1]]; managed {
				continue
			}
		}
		keep = append(keep, e)
	}
	var ours []string
	for id, m := range modes {
		if m == BridgeUsbStorage {
			ours = append(ours, id+":u")
		}
	}
	sort.Strings(ours)
	return strings.Join(append(keep, ours...), ",")
}

// setBootArg sets (or, with an empty value, removes) usb-storage.quirks= on
// every kernel command line in a boot file: the "append" lines of
// extlinux.conf, or the single line of /etc/kernel/cmdline.
func setBootArg(text, value string, extlinux bool) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		indent := l[:len(l)-len(strings.TrimLeft(l, " \t"))]
		body := strings.TrimSpace(l)
		prefix := ""
		switch {
		case extlinux && strings.HasPrefix(body, "append "):
			prefix, body = "append ", strings.TrimPrefix(body, "append ")
		case !extlinux && i == 0 && body != "":
		default:
			continue
		}
		var toks []string
		for _, t := range strings.Fields(body) {
			if !strings.HasPrefix(t, bootArg) {
				toks = append(toks, t)
			}
		}
		if value != "" {
			toks = append(toks, bootArg+value)
		}
		lines[i] = indent + prefix + strings.Join(toks, " ")
	}
	return strings.Join(lines, "\n")
}

// fileArgValue reads the usb-storage.quirks= value of one boot file's
// kernel command line ("" when absent).
func fileArgValue(text string, extlinux bool) string {
	for i, l := range strings.Split(text, "\n") {
		body := strings.TrimSpace(l)
		if extlinux && !strings.HasPrefix(body, "append ") {
			continue
		}
		if !extlinux && i > 0 {
			break
		}
		for _, t := range strings.Fields(body) {
			if strings.HasPrefix(t, bootArg) {
				return strings.TrimPrefix(t, bootArg)
			}
		}
		if !extlinux {
			break
		}
	}
	return ""
}

func isExtlinux(path string) bool { return strings.HasSuffix(path, "extlinux.conf") }

// bootArgValue reads the value the boot config carries (the first boot file
// that exists) and whether any boot file exists to manage.
func bootArgValue() (string, bool) {
	for _, f := range bootFiles {
		if b, err := os.ReadFile(f); err == nil {
			return fileArgValue(string(b), isExtlinux(f)), true
		}
	}
	return "", false
}

// bridgeApplier applies modes to the host. Its state is what the last pass
// did, shown on the page.
type bridgeApplier struct {
	mu        sync.Mutex
	backupDir string
	reattach  map[string]time.Time // port -> last re-attach
	liveErr   string
	bootErr   string
	// onDetach is told just before a disk is detached on purpose (kernel
	// name, USB port), so the kernel's complaints about it are expected.
	onDetach func(kernel, port string)
}

func newBridgeApplier(backupDir string) *bridgeApplier {
	return &bridgeApplier{backupDir: backupDir, reattach: map[string]time.Time{}}
}

// applyLive merges Cortex's entries into the running kernel's quirks list.
func (a *bridgeApplier) applyLive(modes map[string]string) {
	b, err := os.ReadFile(quirksParam)
	if err != nil {
		a.liveErr = "this kernel exposes no usb-storage quirks parameter"
		return
	}
	cur := strings.TrimSpace(string(b))
	want := mergeQuirks(cur, modes)
	a.liveErr = ""
	if want == cur {
		return
	}
	// An empty write is a no-op for sysfs; a lone newline clears the list.
	if err := privfs.WriteFile(quirksParam, []byte(want+"\n"), 0o644); err != nil {
		a.liveErr = "could not set the usb-storage quirks: " + err.Error()
		return
	}
	log.Printf("disks: usb-storage quirks %q -> %q", cur, want)
}

// applyBoot keeps the boot argument of every boot file in step with the
// modes, each file merged on its own.
func (a *bridgeApplier) applyBoot(modes map[string]string) {
	a.bootErr = ""
	for _, f := range bootFiles {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		ext := isExtlinux(f)
		cur := fileArgValue(string(b), ext)
		want := mergeQuirks(cur, modes)
		next := setBootArg(string(b), want, ext)
		if want == cur || next == string(b) {
			continue
		}
		if err := a.writeBootFile(f, b, []byte(next)); err != nil {
			a.bootErr = err.Error()
			return
		}
		log.Printf("disks: %s: %s%s", f, bootArg, want)
	}
}

// writeBootFile backs the old file up, then replaces it atomically with the
// same permissions.
func (a *bridgeApplier) writeBootFile(path string, old, next []byte) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if a.backupDir != "" {
		dir := filepath.Join(a.backupDir, "boot")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("back up %s: %w", path, err)
		}
		name := filepath.Base(path) + "." + time.Now().UTC().Format("20060102T150405Z")
		if err := os.WriteFile(filepath.Join(dir, name), old, 0o600); err != nil {
			return fmt.Errorf("back up %s: %w", path, err)
		}
	}
	if err := privfs.WriteFileAtomic(path, next, fi.Mode().Perm()); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// inUse lists the disks (kernel names) holding a mounted filesystem: a
// mount source on the disk or one of its partitions, a member of a mounted
// btrfs (sysfs lists every member, /proc/mounts only one), or a disk with
// holders (md, LVM, dm-crypt).
func inUse(live []Live) map[string]bool {
	out := map[string]bool{}
	members := map[string]bool{}
	if fss, err := os.ReadDir(sysFsBtrfs); err == nil {
		for _, fs := range fss {
			devs, _ := os.ReadDir(filepath.Join(sysFsBtrfs, fs.Name(), "devices"))
			for _, d := range devs {
				members[d.Name()] = true
			}
		}
	}
	for _, l := range live {
		if len(l.Mounts) > 0 {
			out[l.Kernel] = true
			continue
		}
		parts, _ := filepath.Glob(filepath.Join(sysClassBlock, l.Kernel, l.Kernel+"*"))
		names := []string{l.Kernel}
		for _, p := range parts {
			names = append(names, filepath.Base(p))
		}
		for _, n := range names {
			holders, _ := os.ReadDir(filepath.Join(sysClassBlock, n, "holders"))
			if members[n] || len(holders) > 0 {
				out[l.Kernel] = true
			}
		}
	}
	return out
}

// reattachIdle re-attaches every idle disk of a forced bridge model that is
// still on UAS, at most once per port per reattachEvery.
func (a *bridgeApplier) reattachIdle(modes map[string]string, live []Live, busy map[string]bool, now time.Time) {
	for _, l := range live {
		if modes[l.Link.BridgeID] != BridgeUsbStorage || l.Link.Driver != "uas" || l.Link.USBPort == "" || busy[l.Kernel] {
			continue
		}
		port := l.Link.USBPort
		a.mu.Lock()
		last := a.reattach[port]
		if now.Sub(last) < reattachEvery {
			a.mu.Unlock()
			continue
		}
		a.reattach[port] = now
		a.mu.Unlock()
		auth := filepath.Join(usbDevicesDir, port, "authorized")
		if a.onDetach != nil {
			a.onDetach(l.Kernel, port)
		}
		log.Printf("disks: re-attaching %s (%s) so it binds usb-storage instead of uas", port, l.Kernel)
		if err := privfs.WriteFile(auth, []byte("0"), 0o644); err != nil {
			log.Printf("disks: re-attach %s: %v", port, err)
			continue
		}
		time.Sleep(reattachPause)
		if err := privfs.WriteFile(auth, []byte("1"), 0o644); err != nil {
			log.Printf("disks: re-attach %s: %v", port, err)
		}
	}
}

// sync applies modes: the live kernel parameter, the boot argument when
// boot is set, and idle re-attaches. Nothing is touched while no bridge mode
// was ever chosen.
func (a *bridgeApplier) sync(modes map[string]string, live []Live, boot bool, now time.Time) {
	if a == nil || len(modes) == 0 {
		return
	}
	a.mu.Lock()
	a.applyLive(modes)
	if boot {
		a.applyBoot(modes)
	}
	a.mu.Unlock()
	a.reattachIdle(modes, live, inUse(live), now)
}

// view lists every bridge model behind an attached disk, plus any model
// with a chosen mode, with what has taken effect.
func (a *bridgeApplier) view(modes map[string]string, live []Live, disks []types.DiskEntry) []types.UsbBridge {
	if a == nil {
		return []types.UsbBridge{}
	}
	a.mu.Lock()
	liveErr, bootErr := a.liveErr, a.bootErr
	a.mu.Unlock()
	busy := inUse(live)
	byKernel := map[string]types.DiskEntry{}
	for _, d := range disks {
		byKernel[strings.TrimPrefix(d.Device, "/dev/")] = d
	}
	quirks := ""
	if b, err := os.ReadFile(quirksParam); err == nil {
		quirks = strings.TrimSpace(string(b))
	}
	bootVal, bootOK := bootArgValue()
	got := map[string]*types.UsbBridge{}
	for _, l := range live {
		id := l.Link.BridgeID
		if !bridgeIDRe.MatchString(id) {
			continue
		}
		b, ok := got[id]
		if !ok {
			b = &types.UsbBridge{ID: id, Name: l.Link.Bridge, Ports: []types.UsbBridgePort{}}
			got[id] = b
		}
		d := byKernel[l.Kernel]
		b.Ports = append(b.Ports, types.UsbBridgePort{Port: l.Link.USBPort, Driver: l.Link.Driver,
			DiskID: d.ID, Alias: d.Alias, InUse: busy[l.Kernel]})
	}
	for id := range modes {
		if _, ok := got[id]; !ok && bridgeIDRe.MatchString(id) {
			got[id] = &types.UsbBridge{ID: id, Ports: []types.UsbBridgePort{}}
		}
	}
	out := make([]types.UsbBridge, 0, len(got))
	for id, b := range got {
		b.Mode = modes[id]
		if b.Mode == "" {
			b.Mode = BridgeAuto
		}
		forced := b.Mode == BridgeUsbStorage
		b.Live = hasQuirk(quirks, id)
		switch {
		case !bootOK:
			b.Boot = "unsupported"
		case hasQuirk(bootVal, id) == forced:
			b.Boot = "set"
		default:
			b.Boot = "not-set"
		}
		b.Error = strings.TrimSpace(liveErr + " " + bootErr)
		b.Status = bridgeStatus(b, forced)
		sort.Slice(b.Ports, func(i, j int) bool { return b.Ports[i].Port < b.Ports[j].Port })
		out = append(out, *b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func hasQuirk(list, id string) bool {
	for _, e := range strings.Split(list, ",") {
		f := strings.SplitN(strings.ToLower(strings.TrimSpace(e)), ":", 3)
		if len(f) == 3 && f[0]+":"+f[1] == id && strings.Contains(f[2], "u") {
			return true
		}
	}
	return false
}

// bridgeStatus is the one line the page shows.
func bridgeStatus(b *types.UsbBridge, forced bool) string {
	if !forced {
		if b.Live {
			return "Switching back to the kernel default: takes effect when the disks are re-attached or at the next boot."
		}
		return "Kernel default."
	}
	var pending []string
	for _, p := range b.Ports {
		if p.Driver == "uas" {
			name := p.Alias
			if name == "" {
				name = p.Port
			}
			pending = append(pending, name)
		}
	}
	switch {
	case !b.Live:
		return "Not applied yet: Cortex applies it on its next pass."
	case len(pending) == 0:
		return "Applied: every disk of this model uses usb-storage."
	case b.Boot == "set":
		return "Applied; still on UAS because in use: " + strings.Join(pending, ", ") + ". It switches at the next boot, or when Cortex can re-attach it unmounted."
	}
	return "Applied; still on UAS because in use: " + strings.Join(pending, ", ") + ". It switches once unmounted (Cortex re-attaches it)."
}
