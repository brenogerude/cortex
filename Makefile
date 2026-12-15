# Root Makefile. Sources the shared .env and runs API + UI together.
GOBIN := $(shell go env GOBIN)
ifeq ($(GOBIN),)
GOBIN := $(shell go env GOPATH)/bin
endif
AIR := $(GOBIN)/air

.PHONY: deps dev ui build test types tools kill-dev deploy deploy-core deploy-network deploy-storage deploy-containers clean

# deps installs both apps' dependencies: node modules for the UI, Go modules for
# the API.
deps:
	cd ui && npm install
	cd api && go mod download

# kill-dev frees the two ports `dev` owns. Scoped to THIS user's listeners so an
# unrelated service someone else runs on 5173 is never touched, and it prints
# what it kills rather than doing it silently. Also useful on its own: air
# crashing used to leave vite holding 5173, and the next `dev` then landed on
# 5174 while the proxy target stayed put.
#
# `-a` is LOAD-BEARING: lsof ORs selection criteria by default, so without it
# `-iTCP:$p -u <uid>` means "listening on $p OR owned by me" and the pid list is
# every process this user runs. That killed the whole login session.
kill-dev:
	@set -a; [ -f .env ] && . ./.env; set +a; \
	api_port=$${API_ADDR##*:}; api_port=$${api_port:-8080}; \
	for p in 5173 $$api_port; do \
	  pids=$$(lsof -nP -a -t -iTCP:$$p -sTCP:LISTEN -u $$(id -u) 2>/dev/null || true); \
	  if [ -n "$$pids" ]; then \
	    echo "kill-dev: freeing :$$p ($$(echo $$pids | tr '\n' ' '))"; \
	    kill $$pids 2>/dev/null || true; \
	  fi; \
	done

# dev sources root .env so both processes see SKIP_AUTH etc, then runs the Go
# API under air (live-reload, foreground) and vite (background); vite proxies
# /api -> :8080. The trap reaps vite when air exits - without it, quitting the
# API left an orphan UI behind. Trap and background child MUST stay in this one
# continuation block; on its own recipe line the trap runs in a different shell
# and never fires. CORTEX_TLS=off: the dashboard port serves plain HTTP, which
# the vite proxy speaks (no https redirect in dev).
dev: kill-dev
	set -a; [ -f .env ] && . ./.env; set +a; \
	export CORTEX_TLS=off; \
	( cd ui && npm run dev ) & UI_PID=$$!; \
	trap 'kill $$UI_PID 2>/dev/null || true' EXIT INT TERM; \
	( cd api && $(AIR) )

ui:
	set -a; [ -f .env ] && . ./.env; set +a; \
	cd ui && npm run dev

build:
	$(MAKE) -C api build

# clean removes every local build output: the binary, air's tmp build, the
# vite bundle and the copy embedded into the Go binary. `make build` (and so
# `make deploy`) regenerates all of them. The embed dir gets its placeholder
# index.html back, so `go test`/`go vet` still compile before the next build.
clean:
	rm -rf api/bin api/tmp ui/dist api/internal/assets/dist
	mkdir -p api/internal/assets/dist
	printf '<!doctype html><title>Cortex</title><p>UI not built: run make build.</p>\n' > api/internal/assets/dist/index.html

test:
	$(MAKE) -C api test

types:
	$(MAKE) -C api types

tools:
	$(MAKE) -C api tools

# Deploys go per part, so a host runs only what it serves:
#   make deploy-core      cortex-core: API, web UI, node registry
#   make deploy-network   cortex-networkd: router, firewall, routes, VPN policy
#   make deploy-storage   cortex-storaged: pools, snapshots, shares, backups
#   make deploy-containers  cortex-containersd: what runs in Docker
#   make deploy PARTS="core network"   several parts in one build and one run
# Each runs infra/target-setup.sh (deploy dir, server .env, the parts' systemd
# units, each only if missing; idempotent), then infra/sync.sh (builds linux
# for the target CPU with the SPA embedded, ships, swaps the binaries, restarts
# those units, rolls back on a failed start). With core in PARTS it then checks
# the API answers (following the http -> https 308, self-made cert accepted). Config: DEPLOY_* and SYSTEMD_* in the root .env
# (see .env.example); DEPLOY_HOST=<ip> make deploy-core targets another host.
deploy-core:
	@$(MAKE) --no-print-directory deploy PARTS=core
deploy-network:
	@$(MAKE) --no-print-directory deploy PARTS=network
deploy-storage:
	@$(MAKE) --no-print-directory deploy PARTS=storage
deploy-containers:
	@$(MAKE) --no-print-directory deploy PARTS=containers
deploy:
	@[ -n "$(PARTS)" ] || { echo 'deploy: name the parts: make deploy-core, deploy-network, deploy-storage, deploy-containers, or make deploy PARTS="core network"' >&2; exit 2; }
	./infra/target-setup.sh $(PARTS)
	./infra/sync.sh $(PARTS)
	@case " $(PARTS) " in *" core "*) ;; *) exit 0 ;; esac; \
	h="$${DEPLOY_HOST:-}"; set -a; [ -f infra/.env ] && . infra/.env; [ -f .env ] && . ./.env; set +a; \
	[ -n "$$h" ] && DEPLOY_HOST="$$h"; \
	addr=$${DEPLOY_API_ADDR:-0.0.0.0:8080}; url="http://$$DEPLOY_HOST:$${addr##*:}/api/config"; \
	for i in 1 2 3 4 5; do \
	  code=$$(curl -skL -o /dev/null -w '%{http_code}' --max-time 3 "$$url" || true); \
	  [ "$$code" = 200 ] && { echo "deploy: OK $$url -> 200"; exit 0; }; sleep 2; \
	done; echo "deploy: FAILED $$url -> $$code"; exit 1
