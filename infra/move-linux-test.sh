#!/usr/bin/env bash
# infra/move-linux-test.sh - the parts of moving a stack that need Linux and
# root (owners, ACLs), in a container that is thrown away.
set -euo pipefail
cd "$(dirname "$0")/../api"
name=cortex-test-move
bin=$(mktemp -d)
trap 'docker rm -f "$name" >/dev/null 2>&1 || true; rm -rf "$bin"' EXIT
arch=$(docker version --format '{{.Server.Arch}}')
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go test -c -o "$bin/containers.test" ./internal/containers
docker run --rm --name "$name" -v "$bin:/t:ro" -e CORTEX_LINUX_ROOT=1 alpine:3 sh -ec '
  apk add -q rsync acl attr coreutils findutils >/dev/null
  cp /t/containers.test /tmp/ && cd /tmp && ./containers.test -test.run "^TestLinux" -test.v'
