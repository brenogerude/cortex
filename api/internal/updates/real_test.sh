#!/usr/bin/env bash
# Runs TestRealMachine in a throwaway container with systemd (Docker needed),
# made from an old image so that there is something to update.
#   real_test.sh [debian:trixie-20250811 | ubuntu:noble-20240605]
set -euo pipefail
cd "$(dirname "$0")/../.."
image="${1:-debian:trixie-20250811}"
name="cortex-test-updates-$$"
bin="$(mktemp -d)"
trap 'docker rm -f "$name" >/dev/null 2>&1 || true; rm -r "$bin"' EXIT
GOOS=linux GOARCH="$(docker version -f '{{.Server.Arch}}')" CGO_ENABLED=0 go test -c -o "$bin/updates.test" ./internal/updates
# The old packages come first, without refreshing what they are made of.
docker run -d --name "$name" --privileged --cgroupns=private --tmpfs /run --tmpfs /tmp "$image" sh -ec '
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq >/dev/null
apt-get install -y -qq --no-install-recommends systemd systemd-sysv sudo cron >/dev/null 2>&1
rm -f /etc/apt/apt.conf.d/docker-* /usr/sbin/policy-rc.d
useradd --system --user-group --shell /usr/sbin/nologin cortex
echo "cortex ALL=(ALL:ALL) NOPASSWD: ALL" > /etc/sudoers.d/cortex; chmod 440 /etc/sudoers.d/cortex
install -d -o cortex /srv/updates
touch /ready; exec /sbin/init' >/dev/null
for _ in $(seq 90); do docker exec "$name" sh -c 'test -e /ready && systemctl is-active cron' >/dev/null 2>&1 && break; sleep 2; done
docker cp "$bin/updates.test" "$name:/updates.test"
docker exec -u cortex -w /srv/updates -e CORTEX_TEST_CONTAINER=1 "$name" /updates.test -test.run TestRealMachine -test.v
