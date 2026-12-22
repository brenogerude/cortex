# Cortex

Cortex is a web control panel for my home servers. One machine runs the
master, the others join it as nodes, and a single dashboard manages all of
them: storage, disks, network, services, schedules, backups and the machines
themselves.

## About this project

- **Personal.** I built Cortex for my own needs and my own two servers: a
  Lenovo ThinkCentre with an Intel Core i3-8100 (the master and home router)
  and an Orange Pi 5 (a node with the storage and a USB disk enclosure), both
  with 8 GB of RAM. Decisions follow that setup (a USB disk enclosure, btrfs, a
  small home network), not a general audience.
- **Built for my environment.** Security, defaults and trade-offs were chosen
  for a home network I control. Anyone is free to clone and use it, but
  running it somewhere else, or in production, means checking first that
  those choices meet your own requirements.
- **Non-commercial.** This is not a product, there is no support, and it is not
  for sale. Issues and pull requests may be ignored.

## Features

Every page works on the master and on any joined node; the node selector in
the header picks which machine you are looking at.

The colors are light, dark, or as the system is; each browser keeps its own
choice, made in the header.

| Page | What it does |
| --- | --- |
| System Health | live CPU, memory, temperature, network and disk I/O; process list with kill; health thresholds; restart and shutdown |
| Users and Groups | the Linux accounts: create, disable and remove; password set or locked; administrator, with or without a sudo password; who enters over SSH and how, and their public keys; who signs in to Cortex; groups and members |
| Updates | the packages of a machine with a newer version: take all, only security, only what interrupts nothing, or chosen ones; hold a package; the services left running an old version, restarted one by one without restarting the machine; when the machine itself needs a restart; the daily automatic updates of Debian and Ubuntu (what, when, with or without a restart); past updates |
| Kernel | options of drivers and flags of the kernel command line, kept across restarts and kernel updates, each with what the running kernel uses now; on a machine that starts with GRUB new flags get one trial start, and a power cycle brings back the flags before; the settings made elsewhere; restart |
| Dependencies | the apt packages Cortex relies on: install, uninstall, live output |
| Disks | bays and disks: SMART, temperature, spindown and power policy, SATA link speed cap, command timeout, locate, USB bridge mode (UAS or usb-storage), bay power, kernel storage events |
| Storage Pools | btrfs pools (create, add disks, convert profile, mount, lock, delete), snapshots, scrub and its schedule, mounts (mount, remount, unmount, fstab) |
| Shared Folders | SMB shares: path, access, users, custom parameters, with the dangerous ones refused |
| File Sharing | who opens the shares, with the same password as their account; Samba global settings and the smbd/nmbd daemons |
| Backup and Restore | rsync jobs between pools on a schedule, paced so the disks and the USB bus stay usable; runs survive a Cortex restart; browse and restore |
| Containers | Docker containers and Compose stacks, live: state and what needs a look, CPU, memory, network and disk; start, stop, restart, kill and remove; logs of a container or a whole stack; a terminal. The files a container was given from the server, edited in place and applied with a restart: nginx tests them first, and a container that does not stay up gets the old file back. Stacks from a `compose.yaml` and `.env`, checked before the deploy, with history; import from Portainer. Images, volumes, networks and private registries. Newer images with a way back, btrfs snapshots before a deploy, port reach and limits, and a notice when a container keeps crashing. Moving a stack, some of its services or a container to another machine, with the files you pick: it picks the ports there, and goes from the first machine once it runs on the second |
| Background Services | systemd services: start, stop, restart, enable, disable, create and delete; essential units are protected |
| Scheduled Tasks | cron jobs from user crontabs and /etc/crontab, plus systemd timers |
| Connections | turns a server into a router: WAN and LAN ports, DHCP and DNS (dnsmasq, with a container such as AdGuard as its upstream, followed by name, and a backup), reservations, clients, VPN clients (containers or WireGuard configs, several container ones at once) for the whole LAN or one device each, mDNS name, USB NIC mode switch, and auto-heal of the setup |
| Firewall | forwarding rules for the traffic the router passes |
| Security | HTTPS mode and certificate, trusted proxies, sessions |
| Nodes | join a new machine with one command, rename, update, restart, shut down, and choose which daemons each node runs |
| Topology | a live map of the machines and their links |

Changes go through the UI and are stored by Cortex, so a reinstall with the
same disks re-applies them. Anything that rewrites a system file keeps a backup
of it first.

## Screenshots

Taken from my own two servers: the ThinkCentre master and the Orange Pi 5 node.

The dashboard leads with the cluster's state in one sentence (here a volume
with device errors), then the machines, services, volumes and storage used. A
card per machine shows CPU, memory and temperature with recent CPU history,
next to every storage volume in the cluster and a clock.

![Dashboard](.github/screenshots/dashboard.png)

System Health in the control panel. A strip sums up uptime, process count and
the busiest and largest process. Resources shows the selected metric against
its thresholds, and the processes below are rows that open a detail sheet. The
sidebar card at the bottom is the cluster health (green healthy, orange
degraded, red unhealthy).

![System Health](.github/screenshots/system-health.png)

Cmd+K (or `/`) opens one palette on every screen. It searches page names and
keywords, so "smb" or "sftp" lands on File Sharing and "cron" on Scheduled
Tasks.
Pages a node cannot serve stay listed, dimmed, with the reason.

![Command palette](.github/screenshots/command-palette.png)

Nodes: each instance with its hardware, and the modules it serves on top of the
core (here the master runs the network module, the Orange Pi the storage one).

![Nodes](.github/screenshots/nodes.png)

Storage on the Orange Pi: btrfs pools, scrub with its schedule, snapshots and
mounts.

![Storage](.github/screenshots/storage.png)

Topology: the cluster as a map. Machines, the daemons they run, the USB
network adapter and disk enclosure, and the devices on the LAN, with each link
drawn by kind (traffic out by the WAN, RPC over mTLS, unix sockets, USB).

![Topology](.github/screenshots/topology.png)

Every page also works on a phone. Header actions turn into icon buttons, the
instance selector takes the full width, and the sections move into a drawer.

<p>
  <img src=".github/screenshots/mobile.png" alt="Shared Folders on a phone" width="300">
  <img src=".github/screenshots/mobile-menu.png" alt="Section drawer on a phone" width="300">
</p>

## Architecture

```text
browser --HTTPS--> cortex-core (master) --gRPC, mutual TLS--> cortex-core (node)
                       |                                          |
                  unix sockets                               unix sockets
                       |                                          |
          cortex-networkd, cortex-storaged,         cortex-networkd, cortex-storaged,
          cortex-containersd                        cortex-containersd
```

- **Backend:** Go and gin. Four binaries, each its own systemd unit, all
  built on `api/pkg/shared/base`:
  - `cortex-core`: API, embedded web UI, node registry and the baseline of its
    own machine (health, processes, services, scheduler, packages, disks, host
    network). With `[node] master = false` in its setup.toml it runs headless
    as a joined node's core.
  - `cortex-networkd`: router, DHCP/DNS, NAT, VPN policy, firewall, routes and
    auto-heal.
  - `cortex-storaged`: bays, pools, snapshots, scrub, mounts, SMB and backups.
  - `cortex-containersd`: Docker containers and Compose stacks, over Docker's
    own socket and the official `docker compose`.
- **Routing:** `api/internal/capability` decides which part of which machine
  serves each `/api` path. The master forwards node requests over gRPC; a core
  reaches the daemons of its own machine over unix sockets
  (`<root>/run/<name>.sock`). Daemons open no TCP port. When a daemon is
  stopped, its pages say so instead of failing.
- **Frontend:** React 18, Vite, Tailwind v4 and base-ui, embedded into the
  core binary at build time. Live data arrives over server-sent events
  (`/api/events`, `/api/health/stream`, `/api/backups/stream`).
- **Contract:** Go structs in `api/internal/types` are the source of truth;
  tygo generates `ui/src/lib/types.ts` (`make types`). Never edit the
  generated file by hand.
- **State:** file-backed, under the storage directory set in setup.toml
  (`/srv/cortex/data` on a server). No database.

## Security

- **Service account:** every unit runs as `cortex`, a system account with no
  password and passwordless sudo, never as root. Cortex reaches root through
  `sudo -n` only for host commands and root-owned files, and the programs
  stay owned by root so the service cannot rewrite them. Only the one-shot
  join installer runs as root, to create that account and write the units.
- **Login:** Linux system users in the group `cortex` (`CORTEX_LOGIN_GROUP`
  overrides it). Root is always refused. Passwords are checked with
  `unix_chkpwd`; failures are rate limited. Grant access with
  `sudo usermod -aG cortex <user>`.
- **Sessions:** an HS256 JWT in an HttpOnly, SameSite=Strict cookie, backed by
  a server-side session table, so logout and revoke take effect at once.
  "Keep me signed in" gives 30 days, otherwise 12 hours.
- **HTTPS:** the dashboard port serves TLS and redirects plain HTTP. Modes:
  `auto` (self-made certificate, default), `custom` (uploaded certificate) and
  `proxy` (plain HTTP behind a reverse proxy, forwarded headers trusted only
  from listed addresses). Recovery: set `CORTEX_TLS=auto` or `CORTEX_TLS=off`
  in the service environment and restart.
- **Hardening:** CSP, `nosniff`, `X-Frame-Options: DENY`, no referrer, HSTS on
  https, `no-store` on `/api`, cross-site writes refused, request bodies
  capped (8 MiB, 64 KiB on join routes).
- **Between machines:** gRPC over mutual TLS 1.3 with a private CA
  (`api/pkg/shared/pki`), port 9443 by default. The join command pins the
  master's key and the install script checks every binary's SHA-256.

## Layout

```text
api/                  Go module
  cmd/                cortex-core, cortex-networkd, cortex-storaged,
                      cortex-containersd
  pkg/shared/         base (wiring), node (roles), pki (CA, certs), rpc (gRPC)
  internal/           httpapi, auth, webserver, capability, cluster, joinnode,
                      agentsrv, store, persist, provider, types, and one
                      package per domain (pools, disks, storage, smb, backup,
                      gateway, services, scheduler, sysdeps, ...)
  lib/                thin wrappers over system tools (btrfs, lsblk, smart,
                      samba, netcfg, systemd, cron, ...)
ui/                   React app (atoms / molecules / organisms / templates)
infra/                deploy scripts and the server's setup.toml
```

## Running it

Requirements: Go 1.26+, Node 26 (see `ui/.tool-versions`), and Linux on the
servers (developed on Ubuntu 24.04, arm64 and amd64).

```bash
make deps     # npm install and go mod download
make tools    # tygo and air
make dev      # API on :8080 (plain HTTP) and vite on :5173
```

Copy `.env.example` to `.env` first. To work without real hardware, set
`SYSTEM_MOCK=1 TELEMETRY_MOCK=1 SKIP_AUTH=1` (SKIP_AUTH only works on a
loopback `API_ADDR`). See `api/DEVELOPMENT.md` for the dev flags.

Tests:

```bash
cd api && go test -race ./...
cd ui && npx vitest run && npx tsc -b --noEmit && npx oxlint src
```

Deploy, per part, so each machine runs only what it serves:

```bash
DEPLOY_HOST=<ip> make deploy-core
make deploy PARTS="core network storage containers"
```

`infra/README.md` covers the deploy scripts, the server layout and the systemd
units.

## License

Cortex is released under the [PolyForm Noncommercial License 1.0.0](LICENSE).

- Free for any noncommercial purpose: personal use, hobby and home labs, study,
  research, and use by charities, schools and public institutions.
- You may fork it, change it and share your changes, as long as every copy keeps
  the `Required Notice` line at the top of `LICENSE`, which credits the original
  project and its author, Breno Gerude, and carries these license terms with it.
- Commercial use (selling it, running it for paying customers, or using it in a
  business) needs a separate license from the author.
- Provided as is, without warranty or support of any kind.

Third-party components keep their own licenses; see
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md). Anyone who distributes a built
binary must ship that file with it.
