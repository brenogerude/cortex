#!/usr/bin/env bash
# Runs TestRealMachine in a throwaway Debian container (Docker needed).
set -euo pipefail
cd "$(dirname "$0")/../.."
name="cortex-test-accounts-$$"
bin="$(mktemp -d)"
trap 'docker rm -f "$name" >/dev/null 2>&1 || true; rm -r "$bin"' EXIT
GOOS=linux GOARCH="$(docker version -f '{{.Server.Arch}}')" CGO_ENABLED=0 go test -c -o "$bin/accounts.test" ./internal/accounts
docker run -d --name "$name" "${IMAGE:-debian:13}" sleep 900 >/dev/null
docker cp "$bin/accounts.test" "$name:/accounts.test"
docker exec -e DEBIAN_FRONTEND=noninteractive "$name" bash -euc '
apt-get update -qq >/dev/null && apt-get install -y -qq openssh-server sudo samba smbclient >/dev/null 2>&1
useradd --system --user-group --shell /usr/sbin/nologin cortex
echo "cortex ALL=(ALL:ALL) NOPASSWD: ALL" > /etc/sudoers.d/cortex; chmod 440 /etc/sudoers.d/cortex
useradd -m -s /bin/bash -G sudo,cortex ana; echo "ana:ana password" | chpasswd'
docker exec -u cortex -w /tmp -e CORTEX_TEST_CONTAINER=1 "$name" /accounts.test -test.run TestRealMachine -test.v
