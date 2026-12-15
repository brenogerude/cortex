#!/usr/bin/env bash
# infra/sync.sh - build the Cortex binaries and deploy them to DEPLOY_HOST.
#
# Cross-compiles the parts named on the command line (core -> cortex-core,
# network -> cortex-networkd, storage -> cortex-storaged,
# containers -> cortex-containersd)
# (linux, for the target's CPU, the SPA embedded in each), ships them and the deploy agent to
# the target over SSH, then runs the agent to swap those binaries and restart
# their units while streaming the journal. Other parts on the host are untouched.
#
# One command, fully reproducible: `./infra/sync.sh core network`. All config comes from the
# environment or the .env files below - no host, credential, or path is baked
# into this script.
#
# Auth model (pick one, no manual wiring per run):
#   - Key/agent: leave DEPLOY_SSH_PASS unset. Uses DEPLOY_SSH_KEY (if set), your agent, or an
#     interactive prompt, and gives the target-side agent a TTY for live logs.
#   - Password: set DEPLOY_SSH_PASS (in the repo-root .env). ssh/scp then run through
#     sshpass with password-only auth, and target-side sudo authenticates via a
#     throwaway askpass helper - no TTY, no key, no password on the target disk.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(cd "$HERE/.." && pwd)"

# Config, auth and the target_ssh / target_scp wrappers: see target-lib.sh.
. "$HERE/target-lib.sh"
deploy_units "$@"
BINARIES="$DEPLOY_UNITS"

# Build for the target's CPU. DEPLOY_ARCH (a GOARCH: arm64, amd64) pins it;
# otherwise ask the target, so an x86 server never receives an arm64 binary
# (systemd then fails with "Exec format error").
if [ -z "${DEPLOY_ARCH:-}" ]; then
  machine="$(target_ssh "$TARGET" 'uname -m' | tr -d '\r\n')"
  case "$machine" in
    x86_64|amd64) DEPLOY_ARCH=amd64 ;;
    aarch64|arm64) DEPLOY_ARCH=arm64 ;;
    armv7l|armv7*) DEPLOY_ARCH=arm ;;
    *) echo "sync: unknown target CPU '$machine'; set DEPLOY_ARCH (a GOARCH)" >&2; exit 1 ;;
  esac
fi
echo "sync: building linux/$DEPLOY_ARCH $BINARIES with embedded SPA"
# The root .env sourced above carries the DEV SKIP_AUTH=true, and vite bakes
# SKIP_AUTH into the bundle at build time. The API reads SKIP_AUTH from its
# own /srv/cortex/.env (absent = false), so the shipped bundle must be built
# with the server value or the UI's boot cross-check refuses to start. vite's
# loadEnv lets process.env win over the .env file, so this override is enough.
( cd "$REPO/api" && SKIP_AUTH="${DEPLOY_SKIP_AUTH:-false}" GOOS=linux GOARCH="$DEPLOY_ARCH" CGO_ENABLED=0 make build BINARIES="$BINARIES" )
for b in $BINARIES; do
  [ -f "$REPO/api/bin/$b" ] || { echo "sync: build produced no binary at $REPO/api/bin/$b" >&2; exit 1; }
done
# The core serves the node programs to machines that join it (Nodes page):
# cortex-core (headless there, [node] master = false) and the module daemons,
# one build per CPU type: DEPLOY_NODE_ARCHS (GOARCH names, default both).
# make build above already copied the SPA into the embed dir.
NODE_BINS=""
case " $BINARIES " in *" cortex-core "*)
  rm -rf "$REPO/api/bin/node"
  for a in ${DEPLOY_NODE_ARCHS:-amd64 arm64}; do
    for u in cortex-core cortex-networkd cortex-storaged cortex-containersd; do
      echo "sync: building node program $u for linux/$a"
      ( cd "$REPO/api" && GOOS=linux GOARCH="$a" CGO_ENABLED=0 go build -o "bin/node/$u-linux-$a" "./cmd/$u" ) || exit 1
      NODE_BINS="$NODE_BINS $u-linux-$a"
    done
  done ;;
esac

echo "sync: ensuring deploy dir exists on $TARGET"
target_ssh "$TARGET" "mkdir -p '$DEPLOY_DIR'"

echo "sync: shipping binaries + agent to $TARGET"
for b in $BINARIES; do
  target_scp "$REPO/api/bin/$b" "$TARGET:$DEPLOY_DIR/$b.new"
done
for n in $NODE_BINS; do
  target_scp "$REPO/api/bin/node/$n" "$TARGET:$DEPLOY_DIR/.cortex-node-$n"
done
target_scp "$HERE/agent.sh" "$TARGET:$DEPLOY_DIR/.cortex-agent.sh"
# Default persistence config (poll intervals, storage dir/retention). agent.sh
# installs it to /srv/cortex/setup.toml only if that file is not already
# present, so a hand-tuned config is never clobbered.
STAGED_SETUP="$DEPLOY_DIR/.cortex-setup.toml"
target_scp "$HERE/setup.toml" "$TARGET:$STAGED_SETUP"

# Per-deploy sudo: when DEPLOY_SSH_PASS is set we hand the target-side agent an askpass
# helper so `sudo -A` can authenticate without a TTY. The helper only echoes an
# env var (CORTEX_SUDO_PW); the password is never written to disk. Both the
# helper and the var are removed as soon as the agent returns. Without DEPLOY_SSH_PASS
# the deploy falls back to the configured DEPLOY_SUDO (interactive or "none").
if [ -n "${DEPLOY_SSH_PASS:-}" ]; then
  echo "sync: installing per-deploy askpass helper on $TARGET"
  # The helper lives OUTSIDE $DEPLOY_DIR, in the SSH user's own temp file.
  # It used to sit in the deploy dir, where the agent's chown could take it
  # mid-run and leave sudo unable to execute its own askpass ("a password is
  # required") halfway through a deploy. mode 700 via umask; the body holds no
  # secret - the password arrives per invocation in CORTEX_SUDO_PW.
  ASKPASS="$(target_ssh "$TARGET" 'umask 077; mktemp /tmp/.cortex-askpass.XXXXXX' | tr -d '\r\n')"
  [ -n "$ASKPASS" ] || {
    echo "sync: could not create askpass helper on $TARGET" >&2
    exit 1
  }
  target_ssh "$TARGET" \
    "umask 077; printf '%s\n' '#!/usr/bin/env bash' 'printf \"%s\\\\n\" \"\$CORTEX_SUDO_PW\"' > '$ASKPASS'; chmod 700 '$ASKPASS'"

  echo "sync: running deploy agent on $TARGET (sudo via askpass)"
  # Cleanup needs no sudo now: the helper is the SSH user's, outside the dir the
  # agent touches.
  target_ssh "$TARGET" \
    "CORTEX_SUDO_PW='$DEPLOY_SSH_PASS' SUDO_ASKPASS='$ASKPASS' bash '$DEPLOY_DIR/.cortex-agent.sh' '$DEPLOY_DIR' 'sudo -A' '$STAGED_SETUP' '$BINARIES'; rc=\$?; rm -f '$ASKPASS' || true; exit \$rc"
else
  echo "sync: running deploy agent on $TARGET"
  # -t allocates a TTY so Ctrl-C reaches journalctl and the log stream is live.
  ssh -t "${SSH_OPTS[@]}" "$TARGET" \
    "bash '$DEPLOY_DIR/.cortex-agent.sh' '$DEPLOY_DIR' '$DEPLOY_SUDO' '$STAGED_SETUP' '$BINARIES'"
fi
