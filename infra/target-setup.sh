#!/usr/bin/env bash
# infra/target-setup.sh - one-time provisioning of the deploy target
# (DEPLOY_HOST) for the Cortex units.
#
# Idempotent: safe to run before every deploy. It creates the deploy dir, the
# server-side app config (.env) and the systemd units of the parts named on
# the command line (core, network, storage, containers) only when they are missing, so a
# hand-edited config or unit on the target is never overwritten. Then it reloads
# systemd. It neither starts nor boot-enables them: there is no binary until
# sync.sh ships one, and sync.sh's agent starts them, enables them and hands
# over from the old single-binary cortex.service once they all run.
#
# Config: DEPLOY_* and SYSTEMD_* from the repo-root .env, loaded by
# target-lib.sh. Password auth (DEPLOY_SSH_PASS) goes through `sshpass -e`, so the password
# travels in the environment, never on a command line; sudo on the target reads it
# from stdin (`sudo -S`).
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(cd "$HERE/.." && pwd)"

. "$HERE/target-lib.sh"

DEPLOY_API_ADDR="${DEPLOY_API_ADDR:-0.0.0.0:8080}"
deploy_units "$@"

# The provisioning script runs as root on the server. Every value is passed as a
# positional argument, never interpolated into the script body.
PROVISION="$(mktemp)"
trap 'rm -f "$PROVISION"' EXIT
cat > "$PROVISION" <<'EOF'
set -euo pipefail
DEPLOY_DIR="$1"; API_ADDR="$2"; OWNER="$3"; SERVICE_USER="$4"; SERVICE_GROUP="$5"; UNITS="$6"

# The units run as SERVICE_USER, a system account with no password and
# passwordless sudo; created here when missing (same as a joined node,
# api/internal/joinnode/user.go). An account that already has sudo is kept.
if ! id -u "$SERVICE_USER" >/dev/null 2>&1; then
  useradd --system --user-group --shell /usr/sbin/nologin "$SERVICE_USER"
  echo "target-setup: created user $SERVICE_USER"
fi
if ! runuser -u "$SERVICE_USER" -- sudo -n true >/dev/null 2>&1; then
  usermod -aG sudo "$SERVICE_USER"
  printf '%s ALL=(ALL:ALL) NOPASSWD: ALL\n' "$SERVICE_USER" > "/etc/sudoers.d/$SERVICE_USER.new"
  chmod 440 "/etc/sudoers.d/$SERVICE_USER.new"
  visudo -cf "/etc/sudoers.d/$SERVICE_USER.new" >/dev/null
  mv -f "/etc/sudoers.d/$SERVICE_USER.new" "/etc/sudoers.d/$SERVICE_USER"
  echo "target-setup: granted $SERVICE_USER passwordless sudo"
fi

mkdir -p "$DEPLOY_DIR" "$DEPLOY_DIR/data"
# The deploy dir belongs to the SSH user: sync.sh scp's into it unprivileged.
chown "$OWNER" "$DEPLOY_DIR"

if [ ! -f "$DEPLOY_DIR/.env" ]; then
  printf 'API_ADDR=%s\n' "$API_ADDR" > "$DEPLOY_DIR/.env"
  chmod 600 "$DEPLOY_DIR/.env"
  echo "target-setup: wrote $DEPLOY_DIR/.env"
else
  # API_ADDR is deploy-owned (DEPLOY_API_ADDR): set that one line on every
  # run, so the listen address follows the deploy config. Every other line of
  # a hand-edited .env is kept as is.
  if grep -q '^API_ADDR=' "$DEPLOY_DIR/.env"; then
    sed -i "s|^API_ADDR=.*|API_ADDR=$API_ADDR|" "$DEPLOY_DIR/.env"
  else
    printf 'API_ADDR=%s\n' "$API_ADDR" >> "$DEPLOY_DIR/.env"
  fi
  echo "target-setup: kept existing $DEPLOY_DIR/.env, API_ADDR=$API_ADDR"
fi

# unit NAME DESCRIPTION ARGS AFTER: writes /etc/systemd/system/NAME.service
# when missing, run as SERVICE_USER:SERVICE_GROUP (SYSTEMD_USER and
# SYSTEMD_GROUP). An existing unit is kept as is except User= and Group=,
# which are deploy-owned: they follow SYSTEMD_USER/SYSTEMD_GROUP on every run.
# The daemons order after the core but never require it: they keep their
# domain running while the core is down. They serve no web UI and no TCP
# port: the core reaches each on its unix socket, /srv/cortex/run/<name>.sock.
unit() {
  local name="$1" desc="$2" args="$3" after="$4" path="/etc/systemd/system/$1.service"
  if [ -f "$path" ]; then
    local k v
    for k in User Group; do
      if [ "$k" = User ]; then v="$SERVICE_USER"; else v="$SERVICE_GROUP"; fi
      if grep -q "^$k=" "$path"; then
        sed -i "s|^$k=.*|$k=$v|" "$path"
      else
        sed -i "/^\[Service\]/a $k=$v" "$path"
      fi
    done
    echo "target-setup: kept existing $path, User=$SERVICE_USER Group=$SERVICE_GROUP"
    return
  fi
  cat > "$path" <<UNIT_EOF
[Unit]
Description=$desc
After=network-online.target $after
Wants=network-online.target

[Service]
ExecStart=$DEPLOY_DIR/$name -env $DEPLOY_DIR/.env $args
WorkingDirectory=$DEPLOY_DIR
Restart=on-failure
RestartSec=5
User=$SERVICE_USER
Group=$SERVICE_GROUP

[Install]
WantedBy=multi-user.target
UNIT_EOF
  echo "target-setup: wrote $path"
}
# -baseline=false: beside the core, which owns this host's disks, host
# network and telemetry history.
for u in $UNITS; do
  case "$u" in
    cortex-core) unit cortex-core "Cortex core (API, web UI, node registry)" "" "" ;;
    cortex-networkd) unit cortex-networkd "Cortex network daemon (router, firewall, routes, VPN policy)" "-baseline=false" "cortex-core.service" ;;
    cortex-storaged) unit cortex-storaged "Cortex storage daemon (pools, snapshots, shares, backups)" "-baseline=false" "cortex-core.service" ;;
    cortex-containersd) unit cortex-containersd "Cortex containers daemon (what runs in Docker)" "-baseline=false" "cortex-core.service" ;;
  esac
done

systemctl daemon-reload
for u in $UNITS; do
  echo "target-setup: $u $(systemctl is-enabled "$u" 2>/dev/null || true), $(systemctl is-active "$u" 2>/dev/null || true)"
done

# Only the storage part drives these tools.
case " $UNITS " in *" cortex-storaged "*)
  for tool in btrfs smartctl lsblk; do
    command -v "$tool" >/dev/null 2>&1 || echo "target-setup: warn: $tool not installed (its card will stay empty)"
  done ;;
esac
EOF

REMOTE_SCRIPT="/tmp/.cortex-target-setup.$$.sh"
echo "target-setup: provisioning $TARGET"
target_scp "$PROVISION" "$TARGET:$REMOTE_SCRIPT"
ARGS="'$DEPLOY_DIR' '$DEPLOY_API_ADDR' '$DEPLOY_SSH_USER' '$SYSTEMD_USER' '$SYSTEMD_GROUP' '$DEPLOY_UNITS'"
if [ "$PASS_AUTH" = 1 ]; then
  # sudo -S reads the password from stdin; -p '' keeps the prompt out of the log.
  printf '%s\n' "$DEPLOY_SSH_PASS" | target_ssh "$TARGET" \
    "sudo -S -p '' bash '$REMOTE_SCRIPT' $ARGS; rc=\$?; rm -f '$REMOTE_SCRIPT'; exit \$rc"
else
  ssh -t "${SSH_OPTS[@]}" "$TARGET" \
    "sudo bash '$REMOTE_SCRIPT' $ARGS; rc=\$?; rm -f '$REMOTE_SCRIPT'; exit \$rc"
fi
