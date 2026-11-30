#!/usr/bin/env bash
# infra/target-exec.sh - run one command on the deploy target (DEPLOY_HOST)
# as root and print its output.
# For READ-ONLY probes while building adapters (smartctl, btrfs, findmnt); never
# point it at a mutating command on the live disks.
#
#   ./infra/target-exec.sh 'btrfs scrub status -R /mnt/NAS_TOSH_RD1'
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(cd "$HERE/.." && pwd)"
. "$HERE/target-lib.sh"

[ $# -ge 1 ] || { echo "usage: $0 '<command>'" >&2; exit 2; }
CMD="$*"

if [ "$PASS_AUTH" = 1 ]; then
  # sudo -S reads the password from stdin; -p '' keeps the prompt out of stdout.
  printf '%s\n' "$DEPLOY_SSH_PASS" | target_ssh "$TARGET" "sudo -S -p '' bash -c $(printf '%q' "$CMD")"
else
  target_ssh -t "$TARGET" "sudo bash -c $(printf '%q' "$CMD")"
fi
