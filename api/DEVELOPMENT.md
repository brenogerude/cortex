# cortex/api - development

Four Go binaries (cortex-core, cortex-networkd, cortex-storaged,
cortex-containersd) built on `pkg/shared/base`. Gin in cortex-core serves the JSON API and the embedded,
Vite-built UI (`ui/`). The UI talks only to this API; there is no mock API on
the frontend side.

## Layout

```
api/                 module cortex/api (this)
  cmd/cortex-{core,networkd,storaged,containersd}/  one main each: base.Main(...)
  pkg/shared/base/   flags, wiring, the host baseline every binary shares
  pkg/shared/node/   node roles and capabilities
  pkg/shared/pki/    private CA, node certificates, mutual TLS configs
  pkg/shared/rpc/    gRPC protocol between cores and daemons (JSON codec)
  internal/
    types/           Go structs = source of truth for ui/src/lib/types.ts
    store/           RWMutex state + telemetry + SSE subscribe
    provider/        card collectors and host telemetry (real and mock)
    auth/            system-user login (sysauth), JWT sessions, rate limit
    webserver/       dashboard port: https (auto/custom), proxy mode, redirect
    httpapi/         gin server, handlers, SSE, SPA fallback
    capability/      which part of which node serves each /api path
    cluster/         master side: nodes, joining, forwarding
    agentsrv/        node side: answers the master
    assets/          embedded UI (dist/ copied from ui by `make build`)
    ...              one package per domain (pools, disks, gateway, ...)
  lib/               wrappers over system tools (btrfs, smart, samba, ...)
```

## Run

- `make dev` (from the repo root) - API on :8080 under air plus the vite dev
  server, which proxies `/api`. It sets `CORTEX_TLS=off`, so the API speaks
  plain HTTP with no https redirect (dev only; on a server only as a recovery
  step, see the root README "Security").
- Login: `SKIP_AUTH=1` skips it. The API refuses to start with SKIP_AUTH
  unless it listens on a loopback address (default `API_ADDR=127.0.0.1:8080`).
  Without it, log in as a Linux user in the `cortex` group
  (`CORTEX_LOGIN_GROUP` overrides; root is refused), which only works on Linux
  (`unix_chkpwd`).

## Dev mocks

- `TELEMETRY_MOCK=1` feeds synthetic telemetry (GPU and NPU included), so the
  graphs move on a Mac.
- `SYSTEM_MOCK=1` swaps the host tools for in-memory fakes:
  - systemctl and crontab (`services.FakeSystemctl`, `scheduler.FakeCrontab`),
    unit files under `<storage>/mock-units`;
  - ip, networkctl, iptables and usb_modeswitch (`gateway.FakeHost`), files
    under `<storage>/mock-net`, with a USB adapter starting in CD-ROM mode, a
    few VPN containers (Gluetun on two networks, running) and a fake upstream DHCP server;
  - dpkg-query and apt-get (`sysdeps.FakeApt`), output paced at 250 ms a
    line;
  - Docker (`docker.Fake`), an in-memory engine with two stacks and two
    standalone containers (`containers.DemoDeps`). Their files are real, under
    `<containers dir>/demo-files`: its nginx refuses braces that do not match,
    and a container with the word "broken" in one of its files does not stay up;
  - the Linux accounts, sudo, sshd and Samba (`accounts.FakeHost`);
  - the packages to update and the automatic updates (`updates.FakeApt`);
  - the driver options and boot flags (`kernel.FakeMachine`), files under
    `<storage>/mock-kernel`;
  - pools mounted under `<storage>/mock-mnt`.

  The Users and Groups, Updates, Kernel, Background Services, Scheduled Tasks, Connections,
  Dependencies and Storage Pools pages then work off a server. Never set either
  flag on a real server.

`api/internal/accounts/real_test.sh` runs the Users and Groups service with the
real tools in a throwaway Debian container (Docker needed).
`api/internal/updates/real_test.sh [image]` does the same for the Updates
service, with systemd, on an old Debian or Ubuntu image: it updates it.
`api/internal/kernel/real_test.sh` does it for the Kernel service on a throwaway
disk, then starts a virtual machine from it four times (about three minutes).

To use a real engine from the tests (skipped otherwise; they change only the
`cortex-test-*` containers they make):
`DOCKER_TEST_SOCKET=/var/run/docker.sock go test -run TestReal -v ./lib/docker
./internal/containers`.

## Types (contract)

- Go structs in `internal/types` are the source of truth.
- `make types` regenerates `ui/src/lib/types.ts` via tygo (`make tools`
  installs it). `make types-check` fails on drift.
- Generated-form notes: `CardSlot.data` emits `any` (consumers cast);
  `State.cards` emits an index signature keyed by `CardId`; `Health`,
  `CardId` and `SystemStatus` emit as `string` plus const values.

## Build

- `make build` - vite build, copy `ui/dist` into `internal/assets/dist`,
  embed, then `bin/cortex-core`, `bin/cortex-networkd`, `bin/cortex-storaged`,
  `bin/cortex-containersd`.
  Go embed cannot reach `..`, hence the copy step.

## Tests

- `make test` - `go test -race ./...`.
- Tests are table-driven (`given` / `when` / `then` rows) and run against
  fakes of the host tools; nothing touches the real system.

## Endpoints

Public: `GET /api/config`, `POST /api/login`, `POST /api/logout`
(`?all=1` ends every session) and the join routes under `/api/join/:token`.
Everything else needs a session. Each route lives in the httpapi file of its
domain (`health.go`, `services.go`, `gateway.go`, `pools.go`, ...), and every
one has a caller: the UI (`ui/src/lib/api.ts`) or, for the sync routes,
another node. `internal/capability` decides which
process serves each prefix; the SPA fallback serves `index.html` for client
routes.
