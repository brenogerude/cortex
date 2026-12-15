#!/usr/bin/env bash
# infra/agent.sh - target-side deploy agent.
#
# Shipped fresh on every sync and run over SSH by sync.sh. It stops the units
# being deployed, swaps their binaries atomically, starts the core first, then
# the daemons (each opens its unix socket for the core), then shows the journal
# so a failed start is visible immediately. Units not being deployed are left
# alone. A failed start rolls every deployed binary back (and restarts a legacy
# unit the core replaces, cortex.service or cortex-master.service, if it was
# enabled). It lives in the repo and is re-uploaded each
# run so the deploy logic has one source of truth and nothing stale lingers on
# the server.
set -euo pipefail

DEPLOY_DIR="$1"   # dir holding the live binaries
SUDO_RAW="$2"     # "sudo", a wrapper command, or "none" for direct root
STAGED_SETUP="${3:-}"  # staged setup.toml path (optional, uploaded by sync.sh)
BINS="${4:-cortex-core cortex-networkd cortex-storaged cortex-containersd}"  # units to deploy, core first

# Each binary runs as the systemd unit of the same name.
CORE=cortex-core
HAS_CORE=0
DAEMONS=""
for b in $BINS; do
  if [ "$b" = "$CORE" ]; then HAS_CORE=1; else DAEMONS="$DAEMONS $b"; fi
done
DAEMONS="${DAEMONS# }"
# Units the core replaces: the single-binary cortex.service, then
# cortex-master.service (the core's previous name). Handled only when the core
# is deployed.
OLD=""
[ "$HAS_CORE" = 1 ] && OLD="cortex cortex-master"
# The unit whose User=/Group= owns the writable storage.
OWNER_UNIT="${BINS%% *}"

# "none" means the SSH user already has the rights (root or a user service).
SUDO="$SUDO_RAW"
[ "$SUDO_RAW" = "none" ] && SUDO=""


run() { if [ -n "$SUDO" ]; then $SUDO "$@"; else "$@"; fi; }

# Persistence storage: the API keeps per-dataset JSON under /srv/cortex/data
# and reads poll intervals from /srv/cortex/setup.toml. Both must exist and
# be writable by the unit's user before the new binary starts, since
# persist.New does a MkdirAll at startup and fails if it cannot write. This
# runs before the swap/start below so a fresh box is provisioned in time.
echo "agent: provisioning /srv/cortex"
run mkdir -p /srv/cortex/data
# The unix sockets the core dials its local daemons on live in /srv/cortex/run
# (rpc.ListenLocal): owned by the unit user, 0700, created here because the
# unit user cannot create entries in /srv/cortex itself.
run mkdir -p /srv/cortex/run

# Derive the unit's configured User and Group from systemd - no new env var needed. An
# empty value means the unit runs as root (or SUDO already grants us root),
# so ownership does not need to change.
UNIT_USER="$(run systemctl show -p User --value "$OWNER_UNIT" 2>/dev/null || true)"
UNIT_GROUP="$(run systemctl show -p Group --value "$OWNER_UNIT" 2>/dev/null || true)"
UNIT_OWNER="$UNIT_USER${UNIT_GROUP:+:$UNIT_GROUP}"

# The deploy dir belongs to the SSH user: it is where the next sync scp's the
# staged binary, the agent, and (historically) the askpass helper. Repair it
# first - an older agent chowned this whole tree to the unit user, which locked
# the SSH user out of the NEXT deploy and disarmed sudo inside the SAME one.
# Idempotent, so a target left in that state heals on the next run. Only the
# deploy's own staging files (.cortex-*, *.new) change hands: the deploy dir
# can be /srv/cortex itself, where setup.toml and .env must stay readable by
# the unit (see below).
SSH_OWNER="$(id -un)"
run chown "$SSH_OWNER" "$DEPLOY_DIR" || echo "agent: warn: chown $DEPLOY_DIR failed" >&2
run find "$DEPLOY_DIR" -maxdepth 1 -type f \( -name '.cortex-*' -o -name '*.new' \) \
  -exec chown "$SSH_OWNER" {} + || echo "agent: warn: chown of staged files failed" >&2

# Only the storage the unit WRITES changes hands. The unit must never own the
# binary it executes: a service able to rewrite its own binary is an escalation
# path. setup.toml is chowned separately below, after it is installed.
if [ -n "$UNIT_USER" ]; then
  run chown -R "$UNIT_OWNER" /srv/cortex/data \
    || echo "agent: warn: chown /srv/cortex/data failed" >&2
  run chown "$UNIT_OWNER" /srv/cortex/run \
    || echo "agent: warn: chown /srv/cortex/run failed" >&2
fi
run chmod 700 /srv/cortex/run || echo "agent: warn: chmod /srv/cortex/run failed" >&2

# Install the shipped default setup.toml only if one is not already present,
# so a hand-tuned config is never clobbered.
if [ -n "$STAGED_SETUP" ] && [ ! -f /srv/cortex/setup.toml ] && [ -f "$STAGED_SETUP" ]; then
  echo "agent: installing default setup.toml"
  run cp "$STAGED_SETUP" /srv/cortex/setup.toml || echo "agent: warn: cp setup.toml failed" >&2
fi

# The unit reads setup.toml and its .env but never writes them: root owns
# both, the unit's group reads them (0640), nobody else does. Re-applied every
# deploy (content untouched), so a copied-in mode or a stray chown heals.
CONF_GROUP="${UNIT_GROUP:-root}"
for f in /srv/cortex/setup.toml "$DEPLOY_DIR/.env"; do
  [ -f "$f" ] || continue
  run chown "root:$CONF_GROUP" "$f" && run chmod 0640 "$f" \
    || echo "agent: warn: permissions on $f failed" >&2
done
# The deploy dir stays owned by the SSH user (see the repair above), so the
# staged file unlinks without escalation. `run` is kept as a fallback for a dir
# that is root-owned for some other reason.
if [ -n "$STAGED_SETUP" ]; then
  rm -f "$STAGED_SETUP" 2>/dev/null \
    || run rm -f "$STAGED_SETUP" \
    || echo "agent: warn: rm staged setup failed" >&2
fi

# A legacy unit hands over only once the new ones run: until then it stays
# enabled, so a reboot mid-deploy still brings Cortex back.
OLD_ENABLED=""
for o in $OLD; do
  if run systemctl is-enabled --quiet "$o" 2>/dev/null; then OLD_ENABLED="$OLD_ENABLED $o"; fi
done
OLD_ENABLED="${OLD_ENABLED# }"

rollback() {
  echo "agent: rolling back" >&2
  for b in $DAEMONS $CORE; do
    case " $BINS " in *" $b "*) run systemctl stop "$b" 2>/dev/null || true ;; esac
  done
  for b in $BINS; do
    if [ -f "$DEPLOY_DIR/$b.bak" ]; then
      run mv -f "$DEPLOY_DIR/$b.bak" "$DEPLOY_DIR/$b"
    fi
  done
  if [ -n "$OLD_ENABLED" ]; then
    for o in $OLD_ENABLED; do
      echo "agent: restarting the previous $o.service" >&2
      run systemctl start "$o" || true
    done
  else
    for b in $BINS; do
      [ -f "$DEPLOY_DIR/$b" ] && run systemctl start "$b" || true
    done
  fi
}

for b in $BINS; do
  [ -f "$DEPLOY_DIR/$b.new" ] || { echo "agent: staged binary not found: $DEPLOY_DIR/$b.new" >&2; exit 1; }
  # Every file op goes through `run`: the deploy dir may not be the SSH user's.
  run chmod +x "$DEPLOY_DIR/$b.new"
done

echo "agent: stopping $BINS${OLD:+ and legacy $OLD} (if running)"
for u in $DAEMONS $([ "$HAS_CORE" = 1 ] && echo "$CORE") $OLD; do
  if run systemctl is-active --quiet "$u" 2>/dev/null; then
    run systemctl stop "$u"
  fi
done

# Keep each last-known-good binary so a bad start can roll back. Atomic swap:
# mv on the same filesystem replaces in one syscall, so a unit never sees a
# half-written binary. Both paths are inside DEPLOY_DIR - never stage the
# binary elsewhere and mv it in.
for b in $BINS; do
  run rm -f "$DEPLOY_DIR/$b.bak"
  [ -f "$DEPLOY_DIR/$b" ] && run cp -f "$DEPLOY_DIR/$b" "$DEPLOY_DIR/$b.bak"
  run mv -f "$DEPLOY_DIR/$b.new" "$DEPLOY_DIR/$b"
done

# The daemon programs the core serves to joining machines, per CPU type
# (sync.sh stages them as .cortex-node-<unit>-linux-<arch>). Root-owned,
# world-readable: the core only reads them.
if [ "$HAS_CORE" = 1 ]; then
  run mkdir -p "$DEPLOY_DIR/node"
  for f in $(run find "$DEPLOY_DIR" -maxdepth 1 -type f -name '.cortex-node-*'); do
    n="${f##*/.cortex-node-}"
    run chown root:root "$f"
    run chmod 755 "$f"
    run mv -f "$f" "$DEPLOY_DIR/node/$n"
  done
fi

# started UNIT: started and still active a moment later (a binary can start
# then exit on its own).
started() {
  run systemctl start "$1" || return 1
  sleep 2
  run systemctl is-active --quiet "$1" && return 0
  # cortex-containersd exits once on purpose, when it has just joined the
  # group of Docker's socket; systemd starts it again after RestartSec (5 s).
  # One that is down again by then is broken.
  [ "$1" = cortex-containersd ] || return 1
  echo "agent: $1 exited; waiting for systemd to start it again"
  sleep 8
  run systemctl is-active --quiet "$1"
}

if [ "$HAS_CORE" = 1 ]; then
  echo "agent: starting $CORE"
  if ! started "$CORE"; then
    echo "agent: $CORE not active after start" >&2
    run journalctl -u "$CORE" -n 40 --no-pager >&2 || true
    rollback
    exit 1
  fi
fi

# A daemon answers its core only on a unix socket it opens itself,
# $ROOT/run/<name>.sock (ROOT: the directory of setup.toml): waiting for it
# shows the daemon serves, not just that systemd kept it running.
ROOT=/srv/cortex
for d in $DAEMONS; do
  echo "agent: starting $d"
  if ! started "$d"; then
    echo "agent: $d not active after start" >&2
    run journalctl -u "$d" -n 40 --no-pager >&2 || true
    rollback
    exit 1
  fi
  name="${d#cortex-}"
  for _ in $(seq 1 20); do
    run test -S "$ROOT/run/$name.sock" && break
    sleep 1
  done
  run test -S "$ROOT/run/$name.sock" || echo "agent: warn: $ROOT/run/$name.sock not there yet" >&2
done

# All deployed units run: they start at boot from now on, and a legacy unit
# hands over (disabled, not removed: its unit file and binary stay for a
# manual rollback).
run systemctl enable $BINS >/dev/null 2>&1 || echo "agent: warn: enable failed" >&2
for o in $OLD_ENABLED; do
  run systemctl disable "$o" >/dev/null 2>&1 || echo "agent: warn: disable $o failed" >&2
  echo "agent: $o.service handed over to $CORE (disabled, kept)"
done

echo "agent: $BINS active."
for u in $BINS; do
  run journalctl -u "$u" -n 6 --no-pager || true
done
