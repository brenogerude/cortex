# infra/ - deploy to a server

Build the Cortex binaries (the UI embedded in cortex-core) and ship them to a
server, then swap and restart their units while streaming the logs.

## Files

- `sync.sh` - runs on your machine. Cross-compiles linux for the target CPU (`uname -m`, or `DEPLOY_ARCH`), scp's the binaries
  and the agent to the server, runs the agent over SSH.
- `move-linux-test.sh` - runs on your machine, needs Docker. Tests the root
  copy of a stack move in a Linux container that is thrown away.
- `agent.sh` - runs on the server (uploaded fresh each sync). Stops the units,
  swaps the binaries atomically, starts it, rolls back on failure, streams the
  journal.
- Config lives in the repo-root `.env` (template `../.env.example`, sections
  DEPLOY, RUNTIME, DEV). A legacy `infra/.env` is still loaded first if present.

## Local dev

Host commands run directly on whatever host the binary runs on. They
shell out to Linux-only binaries (btrfs, smartctl, cat over /proc and /sys), so
the API only produces real data when it runs on the server - on a Mac those
commands fail and the pages degrade to empty frames (or use the dev mocks, see
`api/DEVELOPMENT.md`). There is no SSH tunnel
transport; a code change is live only after it is deployed (see Deploy below).

Two ways to iterate:

- UI against a deployed API. Run the UI dev server on the Mac and point its
  `/api` proxy at a live server's API. Set `UI_API_TARGET` in the shared root `.env`
  (e.g. `UI_API_TARGET=https://cortex.local:8080`), then `npm run dev` in `ui/`.
  The proxy rewrites Host and tolerates a self-signed cert; the browser sees
  same-origin, so cookies and the SSE streams work with no CORS. Empty/unset
  targets the local API at `127.0.0.1:8080`. `UI_API_TARGET` is read only by the
  vite dev server and never enters the client bundle.

- API changes. Edit Go, run the tests, then `make deploy-core` (or the part
  you changed) to build and ship it (see Deploy). Running the API on the Mac
  only exercises the code that does not need the host.

## One-time target setup

`make deploy-core`, `deploy-network`, `deploy-storage` and `deploy-containers` each run
`target-setup.sh` first, which provisions what that part needs when missing
(never overwriting a hand-edited file): the deploy dir `/srv/cortex`, its
`.env` (only `API_ADDR`, from `DEPLOY_API_ADDR`, default `0.0.0.0:8080`), and
the part's admin-managed unit in
`/etc/systemd/system/` (not `/lib/`, which packages own):

| Unit | Binary | Serves |
| --- | --- | --- |
| `cortex-core.service` | `/srv/cortex/cortex-core -env /srv/cortex/.env` | API, web UI, node registry, host baseline |
| `cortex-networkd.service` | `/srv/cortex/cortex-networkd -env /srv/cortex/.env -baseline=false` | router, firewall, routes, VPN policy |
| `cortex-storaged.service` | `/srv/cortex/cortex-storaged -env /srv/cortex/.env -baseline=false` | pools, snapshots, shares, backups |
| `cortex-containersd.service` | `/srv/cortex/cortex-containersd -env /srv/cortex/.env -baseline=false` | Docker containers, Compose stacks |

All run as `SYSTEMD_USER`:`SYSTEMD_GROUP` from the root `.env`, written as
`User=` and `Group=`, kept in step with those values on every deploy
(`Restart=on-failure`, `RestartSec=5`); the rest of an existing unit is never
rewritten. `SYSTEMD_USER` defaults to `cortex` and is never root: a system
account with no password and passwordless sudo, which `target-setup.sh`
creates when missing. Cortex escalates with `sudo -n` for host commands and
root-owned files (`api/lib/privfs`). The deploy connects and
copies as `DEPLOY_SSH_USER`, a separate login. This privilege model is
unchanged by HTTPS and the unix sockets. Only cortex-core serves the web UI,
on `https://<host>:8080` (see the root README "Security": auto certificate,
custom certificate, or proxy mode). cortex-networkd, cortex-storaged and
cortex-containersd open no TCP port and serve no page of their own: each answers the core over gRPC
on its unix socket, `/srv/cortex/run/<name>.sock` (the `run/` directory
beside setup.toml, created 0700, sockets 0600). Since only the owner can
open them, all units must keep the same `User=`, which the deploy
does. The daemons order
after the master, which writes their certificates on its first start, but do
not require it: they keep their domain running while the master is down.
`target-setup.sh` neither starts nor enables them; the deploy agent does, once
the binaries are there.

Docker's socket belongs to its own group. The first time cortex-containersd is
refused, it adds `SYSTEMD_USER` to that group (`usermod -aG`) and exits, and
systemd starts it again with the new membership. That group is as powerful as
root, which the user already is through sudo. It is never added to root's.

The SSH user needs to run `systemctl`/`journalctl` for the units: give it
passwordless sudo for those, or use the per-deploy askpass (`DEPLOY_SSH_PASS`).

### From the single binary

Earlier deploys ran one binary (`/srv/cortex/bin`) as `cortex.service`. The
first deploy of core, network and storage stops it, starts the three, and only
when all three run enables them and disables `cortex.service` (its unit file and
binary stay, for a manual rollback). If any of the three fails to start,
the agent restores the previous binaries and starts `cortex.service` again.

## Deploy dir and binary name

The units above use `/srv/cortex`, so set `DEPLOY_DIR=/srv/cortex` in the
root `.env`.

## Deploy

```bash
cp .env.example .env   # fill in the DEPLOY section
make deploy-core        # or deploy-network, deploy-storage, deploy-containers
# or: make deploy PARTS="core network"
```

The first successful sync leaves the log stream attached. Ctrl-C stops watching;
the service keeps running. A failed start rolls back to the previous binary and
prints the last journal lines before exiting non-zero.

## Persistence storage

The API keeps a file-backed write-through cache on the server:

- `/srv/cortex/data/*.json` - one JSON file per dataset, holding up to 24h of
  history (retention is configurable, see below). This is what makes fetch data
  come back instantly instead of waiting on a live collect.
- `/srv/cortex/setup.toml` - poll intervals per dataset plus the storage dir
  and retention window. See `infra/setup.toml` for the shipped default (this
  repo's copy, not the server file) and `api/lib/config/config.go` for the parser.
  If this file is absent the API falls back to built-in defaults (15s default
  interval, `/srv/cortex/data`, 24h retention), so setup.toml is optional but
  recommended for tuning.

Both are provisioned by `agent.sh` on every deploy, before the binary is
swapped in:

- `mkdir -p /srv/cortex/data`, then `chown` the whole `/srv/cortex` tree
  to the systemd unit's configured `User=` and `Group=` (read via `systemctl show`),
  so the service can write there. If the unit has no `User=` set (runs as
  root), the chown is skipped.
- `setup.toml` is installed from the repo's `infra/setup.toml` only if
  `/srv/cortex/setup.toml` does not already exist, so a hand-tuned
  config is never overwritten by a redeploy.

This must happen before the new binary boots: `persist.New` calls
`os.MkdirAll` on the data dir at startup and fails hard if the service user
cannot write `/srv/cortex`.

On first boot with an empty data dir, the API runs one synchronous read-only
collect per dataset to seed the files, then serves subsequent requests from
cache while a background worker keeps refreshing per-dataset on its configured
interval.

## systemctl cheatsheet

Run these on the server (prefix with `sudo` unless the unit is a user service).

| Command | Does |
| --- | --- |
| `systemctl enable cortex-core` | Start on boot (no start now). |
| `systemctl start cortex-networkd` | Start now (no boot persistence). |
| `systemctl enable --now cortex-storaged` | Both at once: start now + on boot. |
| `systemctl status cortex-core` | Running state + recent log lines. |
| `systemctl stop cortex-networkd` | Stop now (the Network page falls back to the host view). |
| `systemctl restart cortex-core` | Stop then start. |
| `journalctl -fu cortex-core` | Follow live logs. |

The `.service` suffix is optional. The daemons are also started, stopped and
boot-enabled from the UI: Services > Cortex.

Use `enable --now` only when the binary is already on the server (i.e. after a
first `sync.sh`); on a clean box use `enable` in setup and let `sync.sh` start it.
