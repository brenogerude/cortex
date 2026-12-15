# AGENTS.md - Cortex

Cortex is the control panel of my home servers: a Go/gin API with an embedded
React UI. One server runs the master and the others join it as nodes. It is a
personal, non-commercial project built for my own machines; anyone else
running it checks that its choices fit their needs (see README "About this
project").
Read by every agent session; keep it short.

Current servers, both 8 GB of RAM: a Lenovo ThinkCentre (Intel Core i3-8100)
runs the master with the network daemon and is the home router; an Orange
Pi 5 (RK3588S, Ubuntu 24.04 ubuntu-rockchip, vendor kernel 6.1) joins it as
a node with the storage daemon and a 4-bay USB DAS.

## Rule 1: every server change goes through the Cortex UI

Any change to a server - kernel parameters and boot arguments, module quirks,
sysfs tuning, disk settings (power policy, SATA link speed cap), network,
services, packages, files under /etc or /boot - must be a Cortex feature:

- stored in Cortex's own state (so a fresh install with the same disks and
  bay re-applies it with no manual step),
- shown and changeable in the UI, with its current effect visible,
- applied and re-applied by Cortex itself (on start, on change, on the
  hardware reappearing), with a backup of any system file it rewrites.

SSH and manual edits are allowed only when wiring the change into the UI is
genuinely impossible; then say so, explain why, and record it here. Read-only
diagnosis over SSH is fine. A temporary manual change made while debugging is
reverted before the session ends.

Precedents to copy: gateway auto-heal (`api/internal/gateway/heal.go`),
disk power policy (`api/internal/disks/power.go`), USB bridge mode with the
`usb-storage.quirks=` boot argument (`api/internal/disks/bridges.go`), SATA
link speed cap via openSeaChest (`api/internal/disks/sataspeed.go`), disk
command timeout (`api/internal/disks/timeout.go`), packages via the
Dependencies page (`api/internal/sysdeps`).

## Rule 2: nothing unused

Every endpoint has a caller in the UI, every component is rendered, every
export is imported. Remove dead code in the same change that makes it dead,
and never ship a feature that only pretends to work.

## Working here

- Tests: `go test -race ./...` in `api/`; `npx vitest run`, `npx tsc -b
  --noEmit`, `npx oxlint src` in `ui/`. TS types come from Go via `make types`.
- Dev without hardware: `SYSTEM_MOCK=1 TELEMETRY_MOCK=1 SKIP_AUTH=1
  CORTEX_TLS=off` (mock pools under `<storage>/mock-mnt`; SKIP_AUTH only on a
  loopback `API_ADDR`; `make dev` sets `CORTEX_TLS=off`).
- Deploy per part: `DEPLOY_HOST=<ip> make deploy-core` (also `deploy-network`,
  `deploy-storage`, `deploy-containers`, or `make deploy PARTS="core network"`; retry on transient
  SSH "Permission denied"). Read-only probes:
  `DEPLOY_HOST=<ip> ./infra/target-exec.sh '<cmd>'`.
- Nothing runs as root: every unit runs as `cortex` (no password,
  passwordless sudo) and escalates with `sudo -n` (`api/lib/privfs`,
  `api/internal/joinnode/user.go`). Programs stay root-owned.
- Never read or edit `.env` files; never commit or push unless asked.
- ASCII only in code, comments and docs. US spelling.

## Nodes and daemons

Four binaries, each its own systemd unit, all built on `pkg/shared/base`:
`cortex-core` (API, UI, node registry, host baseline, no capability; with
`[node] master = false` in its setup.toml it runs headless as a joined
node's core), `cortex-networkd`, `cortex-storaged` and `cortex-containersd`
(one capability each).
No restart toggles: a daemon is started and stopped in Services > Cortex, and
the UI falls back gracefully when it is stopped. Every binary carries the
baseline (core pages, its disks, its host network); a daemon beside a core
runs `-baseline=false`.

A new service is core, baseline or belongs to a capability: build it in the
matching branch of `pkg/shared/base/base.go`, make its httpapi route guard
skip a nil service, and list its `/api/...` prefix in `internal/capability`
(`prefixes`, `baselinePrefixes` or `corePrefixes`). Anything unlisted is
master-only and is never forwarded.

Local hops are unix sockets: a core reaches the daemons of its own host over
gRPC on `<root>/run/<name>.sock` (`cluster.LocalSocket`, `<root>` = the
setup.toml directory; dir 0700, socket 0600); daemons open no TCP port. Only
core <-> core (master and a joined node) is gRPC over mutual TLS on TCP.
Two processes on one host share `<storage>`: keep their datasets disjoint,
and re-read a shared file before writing it (`gateway.reloadLocked`). Only
network has a fake host and containers a fake Docker engine (SYSTEM_MOCK). See README "Architecture" and
"Security".

## Hardware lessons (do not rediscover)

- USB NIC (RTL8153) resets under USB3 link power management; Cortex keeps
  LPM/autosuspend off and the DDR governor at performance (gateway heal).
- Backup disk ST5000DM003 (Seagate SMR) behind the DAS's VIA VL817 bridges:
  writes fail at 6 Gb/s (SMART 199 / SATA phy R_ERR on host-to-device data
  climbs, "Illegal Request" on WRITE(16), disk drops off the bus) in every bay
  of this DAS, fine in the old enclosure. Not UAS-related (fails on
  usb-storage too). Fix: cap its SATA link at 3.0 Gb/s from the Disks page.
- The backup engine pre-checks the destination (read-write mount + 1 MiB
  flushed write) and paces copies for the SMR disk and shared USB bus.
- Backup copies are systemd units (`cortex-backup-*`), not Cortex children:
  deploying or restarting Cortex mid-backup is safe, Cortex reattaches. Do not
  kill those units while debugging; cancel from the Backup page.
- The VL817 bridges report a per-bay USB serial (`000...0001`-`0004`). When a
  drive spins up slowly udev falls back to it as the disk serial; disk
  identity therefore prefers SMART's serial (`disks/discover.go`
  driveIdentity). Never key anything on the lsblk/udev serial alone.
- ATA pass-through (hdparm -C, smartctl) to the BACKUP disk while it drains
  a long write timed out in the bridge: UAS abort, then a USB reset of the
  disk (no data error). Cortex sends neither to a disk with I/O in flight
  (`disks/discover.go` inflight); keep it that way for any new poll.
- BACKUP (SMR) dropped off mid-backup: writes stalled past the 30 s kernel
  timeout, the UAS abort/reset hung the VL817 bridge, and the port would not
  enumerate until power-cycled. Give it a 180 s command timeout (Edit disk).
- Storage errors from the kernel log are on the Disks page (Kernel events);
  check there before reaching for SSH and dmesg.
