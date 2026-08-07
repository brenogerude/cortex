// internal/provider/mounts.go
package provider

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"

	"cortex/api/internal/types"
)

// Package vars so tests can point them at fixtures.
var (
	fstabPath  = "/etc/fstab"
	mountsPath = "/proc/self/mounts"
)

// skipFstypes never represent a data volume the dashboard should watch.
var skipFstypes = map[string]bool{"swap": true, "proc": true, "sysfs": true, "tmpfs": true, "devpts": true}

// collectMounts is the mounts collector: every data mount declared in
// /etc/fstab (the root fs and pseudo filesystems excluded) is an expected
// mount, cross-checked against what the kernel has mounted now. An expected
// mount that is missing is the signal. A disk mounted by hand (no fstab line)
// is listed too, as mounted but not expected.
func collectMounts(context.Context) (any, error) {
	fstab, ferr := os.ReadFile(fstabPath)
	live, lerr := os.ReadFile(mountsPath)
	if lerr != nil {
		return types.MountsData{Mounts: []types.MountStatus{}}, fmt.Errorf("mounts: %w", lerr)
	}
	out := mountStatus(string(fstab), string(live))
	if ferr != nil {
		return types.MountsData{Mounts: out}, fmt.Errorf("mounts: fstab: %w", ferr)
	}
	return types.MountsData{Mounts: out}, nil
}

type liveMount struct{ path, device, fstype string }

// manualMount reports whether a live mount is a data disk someone mounted by
// hand: a real block device, not the system disk's / or /boot, not a snap or
// loop image.
func manualMount(m liveMount) bool {
	switch {
	case !strings.HasPrefix(m.device, "/dev/"), strings.HasPrefix(m.device, "/dev/loop"),
		strings.HasPrefix(m.device, "/dev/zram"), strings.HasPrefix(m.device, "/dev/ram"):
		return false
	case m.path == "/", m.path == "/boot", strings.HasPrefix(m.path, "/boot/"), strings.HasPrefix(m.path, "/snap/"):
		return false
	}
	return !skipFstypes[m.fstype] && m.fstype != "squashfs"
}

// mountStatus merges fstab expectations and live mounts. Pure: tested on
// fixture text.
func mountStatus(fstab, live string) []types.MountStatus {
	mounted := map[string]liveMount{}
	var order []liveMount
	for _, line := range strings.Split(live, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		if _, seen := mounted[f[1]]; !seen {
			lm := liveMount{path: f[1], device: f[0], fstype: f[2]}
			mounted[f[1]] = lm
			order = append(order, lm)
		}
	}

	byPath := map[string]types.MountStatus{}
	add := func(path, uuid string) {
		if _, dup := byPath[path]; dup {
			return
		}
		m := types.MountStatus{Path: path, Expected: true, UUID: uuid}
		if lm, ok := mounted[path]; ok {
			m.Mounted, m.Device, m.Fstype = true, lm.device, lm.fstype
		}
		byPath[path] = m
	}
	for _, line := range strings.Split(fstab, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 3 || f[1] == "/" || f[1] == "none" || skipFstypes[f[2]] || !strings.HasPrefix(f[1], "/") {
			continue
		}
		uuid := ""
		if strings.HasPrefix(f[0], "UUID=") {
			uuid = strings.TrimPrefix(f[0], "UUID=")
		}
		add(f[1], uuid)
	}
	// Mounts nobody declared: a disk mounted from a terminal. A device already
	// shown (a subvolume or bind mount of a listed filesystem) is not repeated.
	shown := map[string]bool{}
	for _, m := range byPath {
		if m.Mounted {
			shown[m.Device] = true
		}
	}
	for _, lm := range order {
		if _, dup := byPath[lm.path]; dup || shown[lm.device] || !manualMount(lm) {
			continue
		}
		shown[lm.device] = true
		byPath[lm.path] = types.MountStatus{Path: lm.path, Mounted: true, Device: lm.device, Fstype: lm.fstype}
	}

	out := make([]types.MountStatus, 0, len(byPath))
	for _, m := range byPath {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// CollectMounts runs the mounts card collector once (for a refresh after an action).
func CollectMounts(ctx context.Context) (any, error) {
	return collectMounts(ctx)
}
