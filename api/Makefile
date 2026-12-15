# cortex/api Makefile. Run from api/.
GOBIN := $(shell go env GOBIN)
ifeq ($(GOBIN),)
GOBIN := $(shell go env GOPATH)/bin
endif
TYGO := $(GOBIN)/tygo
AIR := $(GOBIN)/air

UI := ../ui
EMBED := internal/assets/dist

.PHONY: types types-check test dev build tools

# tools installs codegen deps (tygo) and the dev live-reload watcher (air).
tools:
	go install github.com/gzuidhof/tygo@latest
	go install github.com/air-verse/air@latest

# types regenerates the TS contract from the Go structs (source of truth).
types:
	$(TYGO) generate

# types-check fails if the committed types.ts is stale vs the Go structs.
# (No git here, so diff the regenerated output against the current file.)
types-check:
	@cp $(UI)/src/lib/types.ts /tmp/cortex-types.before
	@$(TYGO) generate
	@diff -q /tmp/cortex-types.before $(UI)/src/lib/types.ts \
		&& echo "types.ts up to date" \
		|| (echo "types.ts is stale: run 'make types'"; exit 1)

test:
	go test -race ./...

# dev runs the Go API under air (live-reload) and vite together; vite proxies
# /api -> :8080 over plain HTTP, so CORTEX_TLS=off.
dev:
	export CORTEX_TLS=off; \
	( cd $(UI) && npm run dev ) & \
	$(AIR)

# build compiles the SPA, copies it into the embed dir (Go embed cannot use
# ".." to reach ../ui/dist), then builds the binaries: cortex-core,
# cortex-networkd, cortex-storaged and cortex-containersd (only cortex-core serves the SPA; the
# daemons answer their core over gRPC). BINARIES=... on the command
# line builds a subset (the per-part deploys use it).
BINARIES := cortex-core cortex-networkd cortex-storaged cortex-containersd
build:
	cd $(UI) && npm run build
	rm -rf $(EMBED)
	cp -r $(UI)/dist $(EMBED)
	for b in $(BINARIES); do go build -o bin/$$b ./cmd/$$b || exit 1; done
