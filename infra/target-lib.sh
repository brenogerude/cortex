# infra/target-lib.sh - shared deploy-target connection setup, sourced by
# sync.sh, target-setup.sh and target-exec.sh. Loads infra/.env (legacy,
# optional) then the repo-root .env, validates the DEPLOY_* config and defines
# target_ssh / target_scp and TARGET.
#
# DEPLOY_SSH_USER is the login that connects, copies and runs sudo;
# SYSTEMD_USER and SYSTEMD_GROUP are the account the systemd units run as.
# With DEPLOY_SSH_PASS set, ssh/scp run through `sshpass -e`: the password
# travels in the environment, never on a command line.
# Expects HERE (this dir) and REPO (repo root) to be set by the caller.

# A DEPLOY_HOST already in the environment (DEPLOY_HOST=192.0.2.10 make deploy)
# wins over the .env files, so a moved host is reachable before .env is edited.
_DEPLOY_HOST_ENV="${DEPLOY_HOST:-}"
if [ -f "$HERE/.env" ]; then set -a; . "$HERE/.env"; set +a; fi
if [ -f "$REPO/.env" ]; then set -a; . "$REPO/.env"; set +a; fi
[ -n "$_DEPLOY_HOST_ENV" ] && DEPLOY_HOST="$_DEPLOY_HOST_ENV"

# The deploy config used NAS_* / SSH_* names before Cortex managed more than a
# NAS. Fail loudly on an old name instead of silently ignoring it.
_renamed=""
for pair in NAS_HOST:DEPLOY_HOST NAS_SSH_PORT:DEPLOY_SSH_PORT SSH_USER:DEPLOY_SSH_USER \
  SSH_PASS:DEPLOY_SSH_PASS SSH_KEY:DEPLOY_SSH_KEY NAS_SUDO:DEPLOY_SUDO \
  NAS_DEPLOY_DIR:DEPLOY_DIR NAS_API_ADDR:DEPLOY_API_ADDR NAS_SKIP_AUTH:DEPLOY_SKIP_AUTH \
  NAS_USER:SYSTEMD_USER; do
  old="${pair%%:*}"
  [ -n "${!old:-}" ] && _renamed="$_renamed  $old -> ${pair#*:}\n"
done
if [ -n "$_renamed" ]; then
  printf 'target: renamed deploy variables still set (update your .env, see .env.example):\n%b' "$_renamed" >&2
  exit 1
fi

: "${DEPLOY_HOST:?DEPLOY_HOST is required (e.g. DEPLOY_HOST=192.168.1.10)}"
: "${DEPLOY_SSH_USER:?set DEPLOY_SSH_USER, the SSH login used to copy and provision (see .env.example)}"
: "${DEPLOY_DIR:?set DEPLOY_DIR (see .env.example)}"
# The units run as cortex unless .env names another service account; never root.
SYSTEMD_USER="${SYSTEMD_USER:-cortex}"
SYSTEMD_GROUP="${SYSTEMD_GROUP:-$SYSTEMD_USER}"
if [ "$SYSTEMD_USER" = root ] || [ "$SYSTEMD_USER" = 0 ]; then
  echo "target: SYSTEMD_USER=root refused: the units run as a service account with passwordless sudo (see .env.example)" >&2
  exit 1
fi
DEPLOY_SSH_PORT="${DEPLOY_SSH_PORT:-22}"
DEPLOY_SUDO="${DEPLOY_SUDO:-sudo}"

# accept-new: trust the host on first contact (sshpass cannot answer the
# prompt) but still refuse a host key that changed.
SSH_OPTS=(-p "$DEPLOY_SSH_PORT" -o StrictHostKeyChecking=accept-new -o ConnectTimeout=10)
SCP_OPTS=(-P "$DEPLOY_SSH_PORT" -o StrictHostKeyChecking=accept-new -o ConnectTimeout=10)
if [ -n "${DEPLOY_SSH_KEY:-}" ]; then SSH_OPTS+=(-i "$DEPLOY_SSH_KEY"); SCP_OPTS+=(-i "$DEPLOY_SSH_KEY"); fi

# Password auth. PubkeyAuthentication=no stops a full agent/key ring from
# exhausting the server's auth attempts before the password is ever tried.
PASS_AUTH=0
if [ -n "${DEPLOY_SSH_PASS:-}" ]; then
  command -v sshpass >/dev/null 2>&1 || {
    echo "target: DEPLOY_SSH_PASS is set but sshpass is not installed (brew install sshpass)" >&2
    exit 1
  }
  PASS_AUTH=1
  export SSHPASS="$DEPLOY_SSH_PASS"
  SSH_OPTS+=(-o PreferredAuthentications=password -o PubkeyAuthentication=no)
  SCP_OPTS+=(-o PreferredAuthentications=password -o PubkeyAuthentication=no)
fi

target_ssh() { if [ "$PASS_AUTH" = 1 ]; then sshpass -e ssh "${SSH_OPTS[@]}" "$@"; else ssh "${SSH_OPTS[@]}" "$@"; fi; }
target_scp() { if [ "$PASS_AUTH" = 1 ]; then sshpass -e scp "${SCP_OPTS[@]}" "$@"; else scp "${SCP_OPTS[@]}" "$@"; fi; }

TARGET="$DEPLOY_SSH_USER@$DEPLOY_HOST"

# deploy_units PART...: the deployable parts are core (cortex-core), network
# (cortex-networkd), storage (cortex-storaged) and containers
# (cortex-containersd). Validates the names and sets DEPLOY_UNITS to their
# units, core first: it writes the daemons' certificates.
deploy_units() {
  [ $# -ge 1 ] || { echo "target: name at least one part: core, network, storage, containers" >&2; exit 2; }
  local a p
  for a in "$@"; do
    case "$a" in core|network|storage|containers) ;; *) echo "target: unknown part '$a' (core, network, storage, containers)" >&2; exit 2 ;; esac
  done
  DEPLOY_UNITS=""
  for p in core network storage containers; do
    for a in "$@"; do
      [ "$a" = "$p" ] || continue
      case "$p" in core) DEPLOY_UNITS+=" cortex-core" ;; network) DEPLOY_UNITS+=" cortex-networkd" ;; storage) DEPLOY_UNITS+=" cortex-storaged" ;; containers) DEPLOY_UNITS+=" cortex-containersd" ;; esac
      break
    done
  done
  DEPLOY_UNITS="${DEPLOY_UNITS# }"
}
