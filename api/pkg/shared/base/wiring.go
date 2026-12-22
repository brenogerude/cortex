// pkg/shared/base/wiring.go - the constructors every binary shares: the
// host baseline (disks, kernel log, host network, collectors) and the domain
// drivers the daemons layer on top.
package base

import (
	"bytes"
	"context"
	"cortex/api/internal/accounts"
	"cortex/api/internal/pools"
	"cortex/api/lib/btrfs"
	"cortex/api/lib/lsblk"
	"cortex/api/lib/sudo"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"cortex/api/internal/backup"
	"cortex/api/internal/capability"
	"cortex/api/internal/cluster"
	"cortex/api/internal/containers"
	"cortex/api/internal/disks"
	"cortex/api/internal/gateway"
	"cortex/api/internal/health"
	"cortex/api/internal/hostfile"
	hostctl "cortex/api/internal/hostname"
	"cortex/api/internal/httpapi"
	"cortex/api/internal/kernel"
	"cortex/api/internal/kernlog"
	"cortex/api/internal/modules"
	"cortex/api/internal/persist"
	"cortex/api/internal/provider"
	"cortex/api/internal/scheduler"
	"cortex/api/internal/services"
	"cortex/api/internal/smb"
	"cortex/api/internal/storage"
	"cortex/api/internal/store"
	"cortex/api/internal/sysdeps"
	"cortex/api/internal/types"
	"cortex/api/internal/updates"
	"cortex/api/internal/worker"
	"cortex/api/lib/config"
	"cortex/api/lib/cron"
	"cortex/api/lib/detach"
	"cortex/api/lib/docker"
	"cortex/api/lib/env"
	"cortex/api/lib/host"
	"cortex/api/lib/privfs"
	"cortex/api/pkg/shared/node"
)

// newCluster builds the master's node registry. A linked agent runs the
// cortex-networkd binary installed beside this one as a systemd unit on this
// machine (sudo -n when Cortex is not root); another machine joins by itself.
// root
// is the directory of setup.toml, where this host's daemons open their
// sockets (cluster.LocalSocket).
func newCluster(root, storage string, caps *capability.Registry, onSave, onChange func(), pw httpapi.Power) (*cluster.Service, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	exe = filepath.Join(filepath.Dir(exe), Networkd.Unit)
	var prefix []string
	if os.Geteuid() != 0 {
		prefix = []string{"sudo", "-n"}
	}
	prov := &cluster.Exec{Binary: exe, Dir: filepath.Join(storage, "agents"), Prefix: prefix, Systemd: hasSystemd()}
	return cluster.New(cluster.Deps{Dir: storage, Root: root, Caps: caps, Provision: prov, OnSave: onSave, OnChange: onChange,
		NodeBinary: nodeBinary(filepath.Dir(exe)), Unit: hostUnit(prefix), Rename: (&hostctl.Renamer{}).Set, RefreshSpecs: machineSpecs.Refresh, Power: pw})
}

// hostUnit turns a daemon unit of this host on (enable --now) or off
// (disable --now), through sudo -n when not root.
func hostUnit(prefix []string) func(ctx context.Context, unit string, on bool) error {
	return func(ctx context.Context, unit string, on bool) error {
		verb := "disable"
		if on {
			verb = "enable"
		}
		argv := append(append([]string{}, prefix...), "systemctl", verb, "--now", unit)
		if out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput(); err != nil {
			return fmt.Errorf("%s: %v: %s", strings.Join(argv, " "), err, sudo.Clean(out))
		}
		return nil
	}
}

// nodeBinary finds the daemon programs a joining machine downloads: the
// deploy ships them per CPU type in <dir>/node/<unit>-linux-<arch>; for this
// machine's own CPU the installed daemon beside the core serves too.
func nodeBinary(dir string) func(unit, arch string) (string, error) {
	return func(unit, arch string) (string, error) {
		ok := false
		for _, a := range cluster.Archs {
			ok = ok || a == arch
		}
		if !ok {
			return "", fmt.Errorf("%w: no Cortex build for CPU %q", cluster.ErrInvalid, arch)
		}
		for _, p := range []string{filepath.Join(dir, "node", unit+"-linux-"+arch), filepath.Join(dir, unit)} {
			if p == filepath.Join(dir, unit) && arch != runtime.GOARCH {
				continue
			}
			if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
				return p, nil
			}
		}
		return "", fmt.Errorf("%w: this master has no %s built for %s; deploy the core again", cluster.ErrInvalid, unit, arch)
	}
}

// baseline is what every node with real hardware runs for its own disks:
// the disk registry (SMART, spindown, power), the kernel storage events, and
// the pool reader the disk power-off guard asks before stopping a member.
type baseline struct {
	ds    *disks.Service
	pl    *pools.Service
	start func()
}

// newBaseline builds a node's own-disk driver. note receives each kernel
// storage event (a running backup logs it).
func newBaseline(st *store.Store, ps *persist.Store, cfg config.Config, note func(types.KernelEvent)) ([]httpapi.Option, baseline) {
	// The disk registry is a card like the others (polled, warm-started), plus a
	// write path for user edits that republishes immediately.
	ds := disks.NewService(ps, func(v types.DisksData) {
		now := time.Now().UTC().Format(time.RFC3339)
		st.SetCard(types.CardDisks, types.CardSlot{Data: v, LastRun: now, LastOK: now})
	})
	ds.SetBootBackupDir(filepath.Join(cfg.StorageDir(), "backups"))
	// A disk power-off checks pool membership first and unmounts the pool
	// (after the typed confirmation) before stopping a member, whether or not
	// this node runs the storage capability.
	pl := newPools(st, filepath.Join(cfg.StorageDir(), "pool-locks.json"), func() types.DisksData { return cardDisks(st) })
	ds.SetPoolGuard(disks.PoolGuard{
		Holding: pl.Holding,
		Unmount: func(ctx context.Context, uuid, confirm string) error {
			res, err := pl.Unmount(ctx, uuid, confirm)
			if err == nil && res.Error != "" {
				err = errors.New(res.Error)
			}
			return err
		},
	})
	// Storage events from the kernel log: on the Disks page, and in the log
	// of a backup that is running when they happen.
	kl := kernlog.New(kernlog.Deps{
		DiskOf:     ds.DiskOf,
		PstoreDirs: []string{"/sys/fs/pstore", "/var/lib/systemd/pstore"},
		SeenFile:   filepath.Join(cfg.StorageDir(), "kernel-events-seen"),
		OnEvent: func(ev types.KernelEvent) {
			note(ev)
			ds.Republish()
		},
	})
	ds.SetKernelLog(kl)
	start := func() {
		if _, err := exec.LookPath("journalctl"); err == nil && !env.Bool("SYSTEM_MOCK") {
			go kl.Run(context.Background())
		}
	}
	return []httpapi.Option{httpapi.WithDisks(ds)}, baseline{ds: ds, pl: pl, start: start}
}

// newStorageCapability builds the storage capability's embedded driver on top
// of the baseline: pools, snapshots and scrub, SMB, backups. It returns their
// routes, the backup service (for the module registry) and a start function
// run once the collectors exist (it starts the background loops).
func newStorageCapability(st *store.Store, ps *persist.Store, cfg config.Config, base baseline, moduleChanged func()) ([]httpapi.Option, *backup.Service, *storage.Service, func()) {
	pl := base.pl
	if pl == nil {
		// A storage daemon beside the master: the master owns this host's
		// disks, so the pool manager reads its saved registry with a light
		// discovery (no SMART or power query from a second process).
		pl = newPools(st, filepath.Join(cfg.StorageDir(), "pool-locks.json"), func() types.DisksData {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			return disks.Peek(ctx, ps)
		})
	}
	sv := newStorage(st, ps, pl)
	bk := newBackup(cfg.StorageDir(), moduleChanged)
	opts := []httpapi.Option{
		httpapi.WithPools(pl), httpapi.WithStorage(sv),
		httpapi.WithSmb(smb.New(smb.Deps{Run: btrfs.Run, Roots: shareRoots, IsSubvolume: btrfs.IsSubvolume, SnapshotPolicy: sv.PolicyFor})), httpapi.WithBackup(bk),
	}
	start := func() {
		go sv.RunScheduler(context.Background())
		go bk.RunScheduler(context.Background())
	}
	return opts, bk, sv, start
}

// newContainersCapability builds the Containers page: it reads Docker on its
// socket. mock swaps the engine for a fake one holding a demo machine.
//
// start reads Docker once. On a machine where the service user may not open
// the socket yet, that adds the user to its group and ends this process:
// groups are read at start only, so systemd (Restart=on-failure) brings it
// back with the new one.
func newContainersCapability(mock, other bool, dir string) (httpapi.Option, func()) {
	if mock {
		return httpapi.WithContainers(containers.New(containers.DemoDeps(dir, other))), func() {}
	}
	var prefix []string
	if os.Geteuid() != 0 {
		prefix = []string{"sudo", "-n"}
	}
	self, err := os.Executable()
	if err != nil {
		log.Printf("containers: where this program is: %v", err)
	}
	access := docker.HostAccess(docker.Socket, btrfs.Run)
	sv := containers.New(containers.Deps{
		Client: docker.New(docker.Unix(docker.Socket)),
		Dir:    dir,
		Exec:   execOutput,
		Root:   prefix,
		CanCopy: func() bool {
			_, err := exec.LookPath("rsync")
			return err == nil
		},
		Edit:   hostfile.AsRoot(append(slices.Clone(prefix), self, "files")),
		Own:    []string{filepath.Dir(self), dir},
		Runner: &detach.Runner{Dir: filepath.Join(dir, "runs"), Prefix: prefix, Unit: "cortex-stack-", About: "Cortex stack", Systemd: hasSystemd()},
		Host:   containers.Host{Listening: host.Listening, Mounts: mountPoints, Addresses: ownAddresses, Links: ownLinks, Subvolume: subvolumeOf},
		Installed: func() bool {
			_, err := exec.LookPath("docker")
			return err == nil
		},
		Stopped: func(ctx context.Context) bool {
			out, err := btrfs.Run(ctx, []string{"systemctl", "show", "docker.service", "--property=LoadState,ActiveState"})
			return err == nil && containers.UnitStopped(out)
		},
		Grant: func(ctx context.Context) error {
			restart, err := access.Grant(ctx)
			if restart {
				log.Fatal("containers: joined the Docker socket's group; restarting to use it")
			}
			return err
		},
	})
	return httpapi.WithContainers(sv), func() {
		sv.Resume()
		go sv.RunUpdates(context.Background())
		go sv.RunCrashes(context.Background())
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if e := sv.Data(ctx).Engine; e.State != types.EngineRunning {
				log.Printf("containers: Docker is %s %s", e.State, e.Error)
			}
		}()
	}
}

// hasSystemd reports whether systemd runs this machine.
func hasSystemd() bool {
	_, errRun := exec.LookPath("systemd-run")
	_, errSd := os.Stat("/run/systemd/system")
	return errRun == nil && errSd == nil
}

// execOutput runs argv and keeps its two outputs apart.
func execOutput(ctx context.Context, argv []string) (string, string, error) {
	var out, errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	return out.String(), errOut.String(), err
}

// mountPoints lists what is mounted and what /etc/fstab mounts.
func mountPoints() (mounted, fstab []string) {
	read := func(path string) []string {
		b, _ := os.ReadFile(path)
		var out []string
		for _, l := range strings.Split(string(b), "\n") {
			if f := strings.Fields(l); len(f) > 1 && !strings.HasPrefix(f[0], "#") {
				out = append(out, strings.ReplaceAll(f[1], `\040`, " "))
			}
		}
		return out
	}
	return read("/proc/self/mounts"), read("/etc/fstab")
}

// ownAddresses lists this machine's addresses.
func ownAddresses() []netip.Addr {
	list, _ := net.InterfaceAddrs()
	var out []netip.Addr
	for _, a := range list {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			out = append(out, p.Addr().Unmap())
		}
	}
	return out
}

// ownLinks lists the IPv4 addresses other machines reach this one at: not
// Docker's own bridges, which only containers see.
func ownLinks() []types.ServerAddress {
	list, _ := net.Interfaces()
	var out []types.ServerAddress
	for _, i := range list {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 || i.Name == "docker0" || strings.HasPrefix(i.Name, "br-") || strings.HasPrefix(i.Name, "veth") {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err != nil || !p.Addr().Is4() || p.Addr().IsLinkLocalUnicast() {
				continue
			}
			vpn := i.Flags&net.FlagPointToPoint != 0 || strings.HasPrefix(i.Name, "wg") || strings.HasPrefix(i.Name, "tailscale")
			out = append(out, types.ServerAddress{Address: p.Addr().String(), Interface: i.Name, VPN: vpn})
		}
	}
	return out
}

// subvolumeOf finds the btrfs subvolume a folder is in, on a pool (the
// system disk is left alone).
func subvolumeOf(path string) (containers.Subvolume, bool) {
	b, _ := os.ReadFile("/proc/self/mounts")
	return findSubvolume(string(b), path, btrfs.IsSubvolume)
}

// findSubvolume reads the mount table for the filesystem path is on, then
// climbs from path to the first subvolume.
func findSubvolume(mounts, path string, is func(string) (bool, error)) (containers.Subvolume, bool) {
	at, kind := "", ""
	for _, l := range strings.Split(mounts, "\n") {
		f := strings.Fields(l)
		if len(f) < 3 {
			continue
		}
		m := strings.ReplaceAll(f[1], `\040`, " ")
		if (path == m || m == "/" || strings.HasPrefix(path, m+"/")) && len(m) >= len(at) {
			at, kind = m, f[2]
		}
	}
	if kind != "btrfs" || at == "/" {
		return containers.Subvolume{}, false
	}
	for p := path; ; p = filepath.Dir(p) {
		if ok, err := is(p); err == nil && ok {
			return containers.Subvolume{Path: p, Mount: at}, true
		}
		if p == at || p == "/" {
			return containers.Subvolume{}, false
		}
	}
}

// startCollectors seeds each dataset (warm from disk, else one synchronous
// collect) then launches one worker per polled dataset. Cards and telemetry
// are the polled datasets; managed datasets are event-driven and are warmed
// from disk only.
// storagePoll is how often the storage cards (disks, SMART, pools, scrub,
// snapshots, mounts) are re-read when setup.toml names no interval for them.
// They shell out to smartctl, hdparm and btrfs, so they run gently; the
// persisted copy makes the page load instantly and Refresh reads them now.
const storagePoll = time.Minute

// startCollectors returns the Kicker behind the manual Refresh.
//
// ownsHost is false for a daemon beside the master: its telemetry stays in
// memory (the pulse it reports) and the master keeps the host's history.
func startCollectors(ctx context.Context, st *store.Store, ps *persist.Store, cfg config.Config, ownsHost, diskCards, storageCards bool, extra ...provider.Provider) *worker.Kicker {
	kick := &worker.Kicker{}
	// The drives card (SMART) is every node's baseline; the pool cards
	// (filesystems, scrub, snapshots, mounts) belong to the storage
	// capability; telemetry runs on every node.
	cards := extra
	for _, p := range provider.Cards() {
		if p.ID() == types.CardDrives && diskCards || p.ID() != types.CardDrives && storageCards {
			cards = append(cards, p)
		}
	}
	// TELEMETRY_MOCK=1 swaps in the synthetic source so dev hosts without
	// /proc (macOS) still feed the UI's graphs. The server never sets it.
	var tele telemetrySource = provider.NewHostTelemetry()
	if env.Bool("TELEMETRY_MOCK") {
		log.Printf("telemetry: TELEMETRY_MOCK=1, using synthetic source")
		tele = provider.NewMockTelemetry()
	}

	// publish helpers close over the store; persist helpers close over ps.
	publishCard := func(id types.CardId) func(string, any) {
		return func(_ string, data any) {
			now := time.Now().UTC().Format(time.RFC3339)
			st.SetCard(id, types.CardSlot{Data: data, LastRun: now, LastOK: now})
		}
	}
	persistFn := func(name string, kind worker.Kind, t time.Time, data any) {
		if kind == worker.TimeSeries {
			_ = ps.AppendSample(name, t, data)
			return
		}
		_ = ps.WriteState(name, t, data)
	}

	// kind per card: drives/filesystems are time-series; scrub/snapshots/mounts are state.
	cardKind := map[types.CardId]worker.Kind{
		types.CardDrives:      worker.TimeSeries,
		types.CardFilesystems: worker.TimeSeries,
		types.CardScrub:       worker.State,
		types.CardSnapshots:   worker.State,
		types.CardMounts:      worker.State,
		types.CardDisks:       worker.State,
	}

	// selfPersisted cards keep their own durable state (the disk registry saves
	// disk-registry.json on every edit and new disk). Their card view is live
	// data that changes every tick (lastSeen, temperatures), so persisting it
	// too would append a change-log entry every 15 s for nothing.
	selfPersisted := map[types.CardId]bool{types.CardDisks: true}

	for _, p := range cards {
		p := p
		name := string(p.ID())
		kind := cardKind[p.ID()]
		persist := persistFn
		if selfPersisted[p.ID()] {
			persist = func(string, worker.Kind, time.Time, any) {}
			warmLive(st, p)
		} else {
			// warm-start: load latest from disk, else one synchronous collect + write.
			warmCard(st, ps, p, name, kind)
		}
		t := worker.Task{
			Name:     name,
			Kind:     kind,
			Interval: cfg.IntervalOr(name, storagePoll),
			Collect:  p.Collect,
			Persist:  persist,
			Publish:  publishCard(p.ID()),
			Kick:     kick.Channel(),
		}
		go worker.Run(ctx, t)
	}

	// telemetry (time-series)
	telePersist := persistFn
	if ownsHost {
		warmTelemetry(st, ps, tele)
	} else {
		st.SetTelemetry(splitProcesses(st, tele.Next(ctx)))
		telePersist = func(string, worker.Kind, time.Time, any) {}
	}
	go worker.Run(ctx, worker.Task{
		Name:     "telemetry",
		Kind:     worker.TimeSeries,
		Interval: cfg.Interval("telemetry"),
		Collect:  func(c context.Context) (any, error) { return splitProcesses(st, tele.Next(c)), nil },
		Persist:  telePersist,
		Publish:  func(_ string, data any) { st.SetTelemetry(data.(types.ResourceSnapshot)) },
	})

	return kick
}

// warmCard loads a card's latest value from disk into the store; on a miss it
// runs one synchronous collect and writes it. Read-only collectors only.
// warmLive seeds a self-persisted card with one synchronous collect, so the
// first page load shows the hardware as it is, not a stale copy.
func warmLive(st *store.Store, p provider.Provider) {
	now := time.Now().UTC().Format(time.RFC3339)
	v, err := p.Collect(context.Background())
	slot := types.CardSlot{Data: v, LastRun: now, LastOK: now}
	if err != nil {
		slot.LastErr = err.Error()
	}
	st.SetCard(p.ID(), slot)
}

func warmCard(st *store.Store, ps *persist.Store, p provider.Provider, name string, kind worker.Kind) {
	now := time.Now().UTC()
	if kind == worker.TimeSeries {
		if samples, _ := ps.ReadSamples(name); len(samples) > 0 {
			last := samples[len(samples)-1]
			st.SetCard(p.ID(), types.CardSlot{Data: json.RawMessage(last.Data), LastRun: last.T, LastOK: last.T})
			return
		}
	} else if sm, ok, _ := ps.ReadState(name); ok {
		st.SetCard(p.ID(), types.CardSlot{Data: json.RawMessage(sm.Data), LastRun: sm.T, LastOK: sm.T})
		return
	}
	v, err := p.Collect(context.Background())
	slot := types.CardSlot{Data: v, LastRun: now.Format(time.RFC3339), LastOK: now.Format(time.RFC3339)}
	if err != nil {
		slot.LastErr = err.Error()
	}
	st.SetCard(p.ID(), slot)
	if kind == worker.TimeSeries {
		_ = ps.AppendSample(name, now, v)
	} else {
		_ = ps.WriteState(name, now, v)
	}
}

// telemetrySource abstracts the real and mock collectors so startCollectors wires either
// behind TELEMETRY_MOCK without the worker caring.
type telemetrySource interface {
	Next(ctx context.Context) types.ResourceSnapshot
}

// snapshotProcs is how many processes the persisted telemetry snapshot keeps
// (the dashboard's top list). The full table lives only in memory.
const snapshotProcs = 12

// splitProcesses hands the full process table to the store (memory only, for
// the System Health stream) and trims the snapshot that gets persisted, so the
// telemetry history does not grow with every process on the box.
func splitProcesses(st *store.Store, snap types.ResourceSnapshot) types.ResourceSnapshot {
	st.SetProcesses(snap.Processes)
	if len(snap.Processes) > snapshotProcs {
		snap.Processes = append([]types.ProcInfo(nil), snap.Processes[:snapshotProcs]...)
	}
	return snap
}

func warmTelemetry(st *store.Store, ps *persist.Store, tele telemetrySource) {
	if samples, _ := ps.ReadSamples("telemetry"); len(samples) > 0 {
		var snap types.ResourceSnapshot
		if json.Unmarshal(samples[len(samples)-1].Data, &snap) == nil {
			st.SetTelemetry(snap)
			return
		}
	}
	now := time.Now().UTC()
	snap := splitProcesses(st, tele.Next(context.Background()))
	st.SetTelemetry(snap)
	_ = ps.AppendSample("telemetry", now, snap)
}

// cardDisks is the disk registry card this process publishes.
func cardDisks(st *store.Store) types.DisksData {
	if slot, ok := st.Card(types.CardDisks); ok {
		if v, ok := slot.Data.(types.DisksData); ok {
			return v
		}
	}
	return types.DisksData{}
}

// newPools wires the btrfs pool write path to the live system: the disk
// registry card for identities, a fresh btrfs read for pool membership, lsblk
// for what each disk still holds, and the filesystems card for republishing.
func newPools(st *store.Store, lockFile string, diskView func() types.DisksData) *pools.Service {
	return pools.New(pools.Deps{
		LockFile: lockFile,
		Disks:    diskView,
		Pools:    btrfs.List,
		Probe:    lsblk.Tree,
		Run:      btrfs.Run,
		AddFS: func(uuid, mount, fstype string) error {
			if fstype == "btrfs" {
				return btrfs.AddFstab(uuid, mount)
			}
			return btrfs.AddFstabFS(uuid, mount, fstype)
		},
		DelFS:    btrfs.RemoveFstab,
		Fstab:    btrfs.FstabMount,
		FstabAt:  btrfs.FstabSource,
		FixFstab: btrfs.SetFstabOptions,
		Refresh: func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			v, err := provider.CollectFilesystems(ctx)
			now := time.Now().UTC().Format(time.RFC3339)
			slot := types.CardSlot{Data: v, LastRun: now}
			if err == nil {
				slot.LastOK = now
			} else {
				slot.LastErr = err.Error()
			}
			st.SetCard(types.CardFilesystems, slot)
			// A pool mount or unmount changes the Mounts card too.
			v, err = provider.CollectMounts(ctx)
			slot = types.CardSlot{Data: v, LastRun: now}
			if err == nil {
				slot.LastOK = now
			} else {
				slot.LastErr = err.Error()
			}
			st.SetCard(types.CardMounts, slot)
		},
	})
}

// newStorage wires scrub, mount and snapshot-target management to the live
// system. A pool mount point is unmounted through the pool manager's guard.
func newStorage(st *store.Store, ps *persist.Store, pl *pools.Service) *storage.Service {
	setCard := func(id types.CardId, v any, err error) {
		now := time.Now().UTC().Format(time.RFC3339)
		slot := types.CardSlot{Data: v, LastRun: now}
		if err == nil {
			slot.LastOK = now
		} else {
			slot.LastErr = err.Error()
		}
		st.SetCard(id, slot)
	}
	return storage.New(storage.Deps{
		Pools:       btrfs.List,
		Scrub:       btrfs.ScrubStatus,
		Probe:       lsblk.Tree,
		Run:         btrfs.Run,
		AddFstab:    btrfs.AddFstabFS,
		RemoveFstab: btrfs.RemoveFstabMount,
		FstabSource: btrfs.FstabSource,
		PoolUnmount: func(ctx context.Context, uuid, confirm string) error {
			res, err := pl.Unmount(ctx, uuid, confirm)
			if err == nil && res.Error != "" {
				err = errors.New(res.Error)
			}
			return err
		},
		Refresh: func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			v, err := provider.CollectScrub(ctx)
			setCard(types.CardScrub, v, err)
			v, err = provider.CollectMounts(ctx)
			setCard(types.CardMounts, v, err)
			v, err = provider.CollectFilesystems(ctx)
			setCard(types.CardFilesystems, v, err)
			v, err = provider.CollectSnapshots(ctx)
			setCard(types.CardSnapshots, v, err)
		},
	}, ps)
}

// shareRoots lists where a share can live: every mounted pool or volume under
// /mnt/, read live so a newly created volume shows up at once.
func shareRoots(ctx context.Context) []string {
	seen := map[string]bool{}
	var out []string
	add := func(m string) {
		if strings.HasPrefix(m, "/mnt/") && !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	if pools, err := btrfs.List(ctx); err == nil {
		for _, p := range pools {
			add(p.Mount)
		}
	}
	if roots, err := lsblk.Tree(ctx); err == nil {
		for _, r := range roots {
			for _, n := range r.Flatten() {
				for _, m := range n.Mounts {
					add(m)
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// newSystem builds the Services and Scheduler pages. SYSTEM_MOCK=1 (dev only,
// like TELEMETRY_MOCK) swaps systemctl and crontab for in-memory fakes, with
// unit files under the dev storage dir, so the pages work on a Mac. Removed
// unit files and the previous crontab text are kept under <storage>/backups.
// unit is this binary's own systemd unit: the Services page never stops it.
func newSystem(storage, unit string) (*services.Service, *scheduler.Service) {
	backups := filepath.Join(storage, "backups")
	if env.Bool("SYSTEM_MOCK") {
		log.Printf("system: SYSTEM_MOCK=1, using fake systemctl and crontab")
		units := filepath.Join(storage, "mock-units")
		fsc := services.NewFakeSystemctl(units)
		fct := scheduler.NewFakeCrontab()
		spool := filepath.Join(storage, "mock-spool")
		_ = os.MkdirAll(spool, 0o755)
		_ = os.WriteFile(filepath.Join(spool, "manager"), nil, 0o600)
		return services.New(services.Deps{Run: fsc.Run, UnitDir: units, BackupDir: filepath.Join(backups, "units"), Self: unit}),
			scheduler.New(scheduler.Deps{Run: fct.Run, RunInput: fct.RunInput, SpoolDir: spool,
				BackupDir: filepath.Join(backups, "crontabs"), LookupUser: func(string) error { return nil }})
	}
	return services.New(services.Deps{Run: btrfs.Run, BackupDir: filepath.Join(backups, "units"), Self: unit}),
		scheduler.New(scheduler.Deps{Run: btrfs.Run, RunInput: cron.RunInput, BackupDir: filepath.Join(backups, "crontabs")})
}

// newAccounts builds the Users and Groups page. SYSTEM_MOCK=1 (dev only) gives
// it a made-up machine in memory. An SSH change nobody kept before the last
// stop is undone now.
func newAccounts(storage string) *accounts.Service {
	var d accounts.Deps
	if env.Bool("SYSTEM_MOCK") {
		log.Printf("system: SYSTEM_MOCK=1, using fake accounts")
		d = accounts.NewFake().Deps()
	} else {
		d.State = filepath.Join(storage, "ssh-revert.json")
		d.Synced = filepath.Join(storage, "samba-synced.json")
	}
	s := accounts.New(d)
	go s.Recover(context.Background())
	return s
}

// newUpdates builds the Updates page. SYSTEM_MOCK=1 (dev only) gives it a
// made-up machine in memory.
func newUpdates(storage string) *updates.Service {
	d := updates.Deps{Dir: filepath.Join(storage, "updates")}
	if env.Bool("SYSTEM_MOCK") {
		f := updates.NewFakeApt()
		f.Delay = 250 * time.Millisecond
		d = f.Deps(d.Dir)
	}
	s := updates.New(d)
	s.Resume()
	go s.Watch(context.Background())
	return s
}

// newKernel builds the Kernel page and puts its settings back where they are
// missing. SYSTEM_MOCK=1 (dev only) gives it a made-up machine under
// <storage>/mock-kernel.
func newKernel(storage string) *kernel.Service {
	d := kernel.Deps{Storage: storage}
	if env.Bool("SYSTEM_MOCK") {
		f, err := kernel.NewFakeMachine(filepath.Join(storage, "mock-kernel"), false)
		if err != nil {
			log.Fatalf("kernel: %v", err)
		}
		f.Delay = 2 * time.Second
		d = f.Deps(storage)
	}
	s := kernel.New(d)
	s.Resume()
	return s
}

// newGateway builds the Network page. Its stored config (with the VPN private
// key) lives in <storage>/gateway.json, 0600. SYSTEM_MOCK=1 (dev only) swaps
// ip, networkctl, iptables, systemctl, docker and usb_modeswitch for a fake
// host whose files (dnsmasq's and avahi's too) go under <storage>/mock-net,
// starting with the USB adapter in CD-ROM mode and a few VPN containers
// (Gluetun running, others stopped, one on the host's network).
// yield (host-only) reports a network daemon on this host running the router.
func newGateway(storage string, hostOnly bool, yield func() bool, onSave func()) *gateway.Service {
	state := filepath.Join(storage, "gateway.json")
	if env.Bool("SYSTEM_MOCK") {
		netDir, usbDir, sysNet := filepath.Join(storage, "mock-net"), filepath.Join(storage, "mock-usb"), filepath.Join(storage, "mock-sys-net")
		host := gateway.NewFakeHost(netDir, usbDir, sysNet, false)
		host.Fwd = filepath.Join(netDir, "ip_forward")
		if _, err := os.Stat(host.Fwd); err != nil {
			_ = os.MkdirAll(netDir, 0o755)
			_ = os.WriteFile(host.Fwd, []byte("1\n"), 0o644)
		}
		return gateway.New(gateway.Deps{Run: host.Run, Nudge: func(string) {}, LookupDNS: host.LookupDNS, NetDir: netDir, SysNet: sysNet, SysUSB: usbDir, StateFile: state,
			DnsmasqConf: filepath.Join(netDir, "cortex-dnsmasq.conf"), DnsmasqUnit: filepath.Join(netDir, "cortex-dnsmasq.service"),
			LeaseFile: filepath.Join(netDir, "cortex-dnsmasq.leases"), HasDnsmasq: func() bool { return true },
			AvahiConf: gateway.SeedAvahiConf(netDir), HasAvahi: func() bool { return true },
			SysctlConf: filepath.Join(netDir, "90-cortex-forward.conf"), ForwardProc: host.Fwd, HostsFile: filepath.Join(netDir, "hosts"),
			Hostname: func() (string, error) { return "nas", nil }, Uptime: host.Uptime, OnSave: onSave, HostOnly: hostOnly, Yield: yield})
	}
	return gateway.New(gateway.Deps{Run: btrfs.Run, StateFile: state, Chgrp: chgrp, OnSave: onSave, HostOnly: hostOnly, Yield: yield,
		Ifupdown: "/etc/network/interfaces", ResolvConf: "/etc/resolv.conf"})
}

// newBackup builds the Backup page. Jobs and the run history live in
// <storage>/backups.json. Cortex runs as root on the server, so rsync runs
// directly; elsewhere it goes through sudo -n like every other adapter.
// SYSTEM_MOCK=1 (dev only) points it at <storage>/mock-mnt/{DATA,BACKUP},
// seeded with a few files, and runs the local rsync without sudo.
func newBackup(storage string, onSave func()) *backup.Service {
	d := backup.Deps{
		StateFile: filepath.Join(storage, "backups.json"),
		OnSave:    onSave,
		LookPath:  func(n string) bool { _, err := exec.LookPath(n); return err == nil },
		Roots:     shareRoots,
	}
	var prefix []string
	if os.Geteuid() != 0 {
		prefix = []string{"sudo", "-n"}
	}
	if env.Bool("SYSTEM_MOCK") {
		mnt := filepath.Join(storage, "mock-mnt")
		data, bak := filepath.Join(mnt, "DATA"), filepath.Join(mnt, "BACKUP")
		for _, f := range []string{"Photos/2024/beach.jpg", "Photos/2025/snow.jpg", "Documents/taxes.pdf", "Documents/notes.txt"} {
			p := filepath.Join(data, f)
			if _, err := os.Stat(p); err != nil {
				_ = os.MkdirAll(filepath.Dir(p), 0o755)
				_ = os.WriteFile(p, []byte(strings.Repeat(f+"\n", 20000)), 0o644)
			}
		}
		_ = os.MkdirAll(bak, 0o755)
		d.Roots = func(context.Context) []string { return []string{bak, data} }
		prefix = nil
	}
	// Copies run outside Cortex (a systemd unit each on the server), so a
	// restart or deploy never stops a backup; Cortex reattaches on start.
	det := &detach.Runner{Dir: filepath.Join(storage, "backups", "runs"), Prefix: prefix, Unit: "cortex-backup-", About: "Cortex backup copy",
		Systemd: hasSystemd() && !env.Bool("SYSTEM_MOCK")}
	d.Stream, d.Detached, d.Forget = det.Stream, true, det.Forget
	return backup.New(d)
}

// newDeps builds the Dependencies page. SYSTEM_MOCK=1 (dev only) swaps dpkg
// and apt-get for an in-memory fake seeded with the server's package state.
// modules says which modules this instance runs, for its page to group the
// dependencies by.
func newDeps(modules func() []string) *sysdeps.Service {
	if env.Bool("SYSTEM_MOCK") {
		f := sysdeps.NewFakeApt()
		f.Delay = 250 * time.Millisecond
		return sysdeps.New(sysdeps.Deps{Run: f.Run, Stream: f.Stream, LookPath: f.LookPath, Modules: modules})
	}
	return sysdeps.New(sysdeps.Deps{Run: btrfs.Run, Stream: sysdeps.ExecStream, ReadFile: os.ReadFile, Modules: modules})
}

// chgrp gives a file to a group, keeping root as the owner.
func chgrp(path, group string) error {
	g, err := user.LookupGroup(group)
	if err != nil {
		return err
	}
	gid, err := strconv.Atoi(g.Gid)
	if err != nil {
		return err
	}
	return privfs.Chown(path, 0, gid)
}

// newModules lists which stored state belongs to which module. The persisted
// datasets carry their version in persist's header; gateway.json and
// backups.json carry their own. A change to any of them calls changed.
func newModules(ps *persist.Store, gw *gateway.Service, bk *backup.Service, cl *cluster.Service, caps *capability.Registry, changed func()) *modules.Registry {
	reg := modules.New()
	stamped := map[string]bool{}
	fromPersist := func(module, dataset string) {
		stamped[dataset] = true
		reg.Add(module, dataset, func() modules.Stamp {
			v, at := ps.Stamp(dataset)
			return modules.Stamp{Version: v, LastModified: at}
		})
	}
	if gw != nil {
		reg.Add(modules.Network, "gateway", gw.Stamp)
	}
	if len(caps.Baseline()) > 0 {
		fromPersist(modules.Storage, "disk-registry")
	}
	if caps.Local(node.Storage) {
		fromPersist(modules.Storage, "scrub-schedules")
		fromPersist(modules.Storage, "snapshot-policies")
	}
	if bk != nil {
		reg.Add(modules.Backups, "backups", bk.Stamp)
	}
	fromPersist(modules.Health, health.Dataset)
	if cl != nil {
		reg.Add(modules.Cluster, "agents", cl.Stamp)
	}
	ps.OnStateChange(func(dataset string) {
		if stamped[dataset] {
			changed()
		}
	})
	return reg
}
