# Arenile — gestionale gratuito per stabilimenti balneari, codice sorgente disponibile (BSL 1.1, SPDX BUSL-1.1), Coste360 SRL.
#
# This Makefile is the ONLY supported interface for building, testing and
# checking the project (spec 27.2). Humans, CI and coding agents all use the
# same targets. Run `make` or `make help` for the list.
#
# Compatible with GNU Make >= 3.81 (the version shipped with macOS): no
# .ONESHELL, no .SHELLFLAGS. Multi-line recipes use explicit `set -euo pipefail`.

SHELL := /bin/bash
.DEFAULT_GOAL := help

# ---------------------------------------------------------------------------
# Configuration
# ---------------------------------------------------------------------------

MODULE                := github.com/coste360/arenile
VERSION               ?= $(shell scripts/version.sh)
IMAGE                 ?= ghcr.io/coste360/arenile
GOLANGCI_LINT_VERSION ?= v2.15.0
POSTGRES_IMAGE        ?= postgres:17-alpine
# Build tags of the desktop launcher: empty = headless, no CGO; "desktop" = tray (CGO, native runner).
DESKTOP_TAGS          ?=
# Go packages for test/test-db/lint; narrow it for focused runs: make test PKG=./internal/money/...
PKG                   ?= ./...
# go test, or gotestsum with per-test reruns when GOTEST_RERUN_FAILS is set (CI)
GOTEST                := scripts/gotest.sh
# make test-race: explicit go test timeout (the default 10m is too close under -race)
TEST_RACE_TIMEOUT     ?= 30m
# The essential end-to-end specs of a pull request (make e2e-smoke): the demo
# boots, sign-in and the admin shell, setup, the public booking (desktop and
# phone) and the embed, the beach map, the daily sale at the desk, operations
# and reports. main runs every spec (make e2e).
E2E_SMOKE             := tests/smoke.spec.ts tests/admin-shell.spec.ts tests/admin-setup.spec.ts \
                         tests/booking.spec.ts tests/embed.spec.ts tests/map-actions.spec.ts \
                         tests/daily-sale.spec.ts tests/operations.spec.ts tests/reports.spec.ts

BIN_DIR       := $(CURDIR)/bin
GOLANGCI_LINT := $(shell if [ -x "$(BIN_DIR)/golangci-lint" ]; then echo "$(BIN_DIR)/golangci-lint"; else command -v golangci-lint 2>/dev/null; fi)

# Local development defaults (never use these values in production).
DEV_DATA_DIR := $(CURDIR)/tmp/data
DEV_SECRET   := YXJlbmlsZS1kZXYtb25seS1zZWNyZXQta2V5LTMyYiE=
DEV_ENV      := ARENILE_DATA_DIR=$(DEV_DATA_DIR) \
                ARENILE_SECRET_KEY=$(DEV_SECRET) \
                ARENILE_ADDR=:8080 \
                ARENILE_BASE_URL=http://localhost:8080 \
                ARENILE_LOG_LEVEL=debug \
                ARENILE_AUTO_MIGRATE=true

# Optional parts of the tree: targets degrade gracefully when they are absent
# (useful while the repository is being bootstrapped).
HAS_WEB     := $(wildcard web/package.json)
HAS_WEB_LCK := $(wildcard web/package-lock.json)
HAS_E2E     := $(wildcard e2e/package.json)
HAS_E2E_LCK := $(wildcard e2e/package-lock.json)
HAS_API     := $(wildcard api/openapi.yaml)
HAS_KIT     := $(wildcard assets/map-kits/*/manifest.json)
HAS_DOCS    := $(wildcard docs-site/package.json)
HAS_DOCS_LCK:= $(wildcard docs-site/package-lock.json)

GO_GENERATED  := internal/http/api/api.gen.go internal/domain/mapping/kitassets_gen.go
WEB_GENERATED := web/shared/api/generated web/shared/src/map/kit/generated
STATIC_DIR    := internal/http/static

LDFLAGS := -s -w -X main.version=$(VERSION)

# ---------------------------------------------------------------------------
# Help
# ---------------------------------------------------------------------------

.PHONY: help
help: ## Mostra questo aiuto (target predefinito)
	@printf 'Arenile — comandi disponibili (versione %s)\n\n' '$(VERSION)'
	@grep -hE '^[a-zA-Z0-9_-]+:.*## ' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*## "}; {printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}'
	@printf '\nVariabili utili: PKG=%s VERSION=%s IMAGE=%s GOLANGCI_LINT_VERSION=%s\n' '$(PKG)' '$(VERSION)' '$(IMAGE)' '$(GOLANGCI_LINT_VERSION)'

# ---------------------------------------------------------------------------
# Setup
# ---------------------------------------------------------------------------

.PHONY: setup
setup: ## Installa dipendenze Go e Node, golangci-lint in ./bin, browser Playwright
	go mod download
	@mkdir -p "$(BIN_DIR)"
	@if [ -x "$(BIN_DIR)/golangci-lint" ] && "$(BIN_DIR)/golangci-lint" version 2>/dev/null | grep -q "$(patsubst v%,%,$(GOLANGCI_LINT_VERSION))"; then \
		echo "golangci-lint $(GOLANGCI_LINT_VERSION) already installed in ./bin"; \
	else \
		echo "Installing golangci-lint $(GOLANGCI_LINT_VERSION) into ./bin (built with the local Go toolchain)"; \
		GOBIN="$(BIN_DIR)" go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION); \
	fi
ifneq ($(HAS_WEB),)
ifneq ($(HAS_WEB_LCK),)
	npm --prefix web ci
else
	@echo "web/package-lock.json not found: falling back to npm install"
	npm --prefix web install
endif
else
	@echo "web/ not present yet: skipping frontend dependencies"
endif
ifneq ($(HAS_E2E),)
ifneq ($(HAS_E2E_LCK),)
	npm --prefix e2e ci
else
	npm --prefix e2e install
endif
	cd e2e && npx playwright install chromium
else
	@echo "e2e/ not present yet: skipping Playwright"
endif
ifneq ($(HAS_DOCS),)
ifneq ($(HAS_DOCS_LCK),)
	npm --prefix docs-site ci
else
	npm --prefix docs-site install
endif
endif

# ---------------------------------------------------------------------------
# Development
# ---------------------------------------------------------------------------

.PHONY: dev
dev: ## Avvia backend (ricarica automatica se c'e' air) e Vite per le due SPA
	@mkdir -p "$(DEV_DATA_DIR)" "$(CURDIR)/tmp/bin"
	@set -euo pipefail; \
	trap 'trap - INT TERM EXIT; kill 0 2>/dev/null || true' INT TERM EXIT; \
	if command -v air >/dev/null 2>&1; then \
		echo "dev: backend with auto-reload (air)"; \
		$(DEV_ENV) air \
			--build.cmd "go build -o ./tmp/bin/arenile ./cmd/arenile" \
			--build.bin "./tmp/bin/arenile serve" \
			--build.include_ext "go,sql,yaml,html,tmpl,json" \
			--build.exclude_dir "web,e2e,docs-site,node_modules,tmp,bin,docs,deploy,.git" \
			--build.exclude_regex "_test\\.go$$" & \
	else \
		echo "dev: air not found, running plain 'go run' (no auto-reload; install with: go install github.com/air-verse/air@latest)"; \
		$(DEV_ENV) go run ./cmd/arenile serve & \
	fi; \
	if [ -f web/package.json ]; then \
		npm --prefix web run dev & \
	else \
		echo "dev: web/ not present, frontend dev server skipped"; \
	fi; \
	wait

.PHONY: seed
seed: ## Crea il database locale con lo stabilimento dimostrativo
	@mkdir -p "$(DEV_DATA_DIR)"
	$(DEV_ENV) go run ./cmd/arenile seed demo

# ---------------------------------------------------------------------------
# Code generation
# ---------------------------------------------------------------------------

.PHONY: gen
gen: ## Rigenera server Go e tipi TypeScript da api/openapi.yaml e il kit della mappa
ifneq ($(HAS_API),)
	go tool oapi-codegen -config api/oapi-codegen.yaml api/openapi.yaml
ifneq ($(HAS_WEB),)
	npm --prefix web run gen
endif
else
	@echo "api/openapi.yaml not present yet: nothing to generate"
endif
ifneq ($(HAS_KIT),)
	node web/scripts/gen-map-kit.mjs
endif

.PHONY: gen-check
gen-check: gen ## Verifica che il codice generato sia allineato a quello versionato
	@set -euo pipefail; \
	paths=""; \
	for p in $(GO_GENERATED) $(WEB_GENERATED); do [ -e "$$p" ] && paths="$$paths $$p"; done; \
	if [ -z "$$paths" ]; then echo "gen-check: no generated files yet"; exit 0; fi; \
	if ! git rev-parse --is-inside-work-tree >/dev/null 2>&1; then echo "gen-check: not a git repository, skipped"; exit 0; fi; \
	changes="$$(git status --porcelain --untracked-files=all -- $$paths)"; \
	if [ -n "$$changes" ]; then \
		echo "gen-check: generated code is out of date or not committed:"; \
		echo "$$changes"; \
		git --no-pager diff --stat -- $$paths; \
		echo "Run 'make gen' and commit the result."; \
		exit 1; \
	fi; \
	echo "gen-check: generated code is up to date"

# ---------------------------------------------------------------------------
# Quality
# ---------------------------------------------------------------------------

.PHONY: lint
lint: ## golangci-lint, ESLint, Prettier in verifica, tsc --noEmit
ifneq ($(GOLANGCI_LINT),)
	$(GOLANGCI_LINT) run $(PKG)
else
	@echo "WARNING: golangci-lint not found (run 'make setup'): falling back to 'go vet'" >&2
	go vet $(PKG)
endif
ifneq ($(HAS_WEB),)
	npm --prefix web run lint
	npm --prefix web run format:check
	npm --prefix web run typecheck
endif

.PHONY: fmt
fmt: ## Formatta Go (gofumpt, goimports) e frontend (Prettier)
	@set -euo pipefail; \
	files="$$(find . -type f -name '*.go' ! -name '*.gen.go' ! -name '*_gen.go' \
		! -path './web/*' ! -path './e2e/*' ! -path './docs-site/*' ! -path './bin/*' ! -path './tmp/*' ! -path '*/node_modules/*' ! -path './.git/*')"; \
	if [ -n "$$files" ]; then \
		echo "$$files" | xargs go tool gofumpt -w; \
		echo "$$files" | xargs go tool goimports -local $(MODULE) -w; \
	fi
ifneq ($(HAS_WEB),)
	npm --prefix web run format
endif

# ---------------------------------------------------------------------------
# Tests
# ---------------------------------------------------------------------------

.PHONY: test
test: ## Test unitari Go e Vitest
	$(GOTEST) $(PKG)
ifneq ($(HAS_WEB),)
	npm --prefix web run test
endif

.PHONY: test-db
test-db: ## Test di integrazione su SQLite e PostgreSQL (container effimero)
	@POSTGRES_IMAGE=$(POSTGRES_IMAGE) scripts/with-postgres.sh test-db $(GOTEST) -tags=integration $(PKG)

.PHONY: test-race
test-race: ## Test di concorrenza TestConcurrency_* con -race su SQLite e PostgreSQL (container effimero; fallisce se non ne trova nessuno)
	@set -euo pipefail; \
	n="$$(go test -tags=integration -list '^TestConcurrency' ./internal/... | grep -c '^TestConcurrency' || true)"; \
	if [ "$${n:-0}" -eq 0 ]; then echo "test-race: nessun test TestConcurrency_* trovato" >&2; exit 1; fi; \
	echo "test-race: $$n test di concorrenza"; \
	POSTGRES_IMAGE=$(POSTGRES_IMAGE) scripts/with-postgres.sh test-race $(GOTEST) -race -timeout $(TEST_RACE_TIMEOUT) -tags=integration -run '^TestConcurrency' ./internal/...

.PHONY: test-desktop
test-desktop: ## Test del launcher desktop con il tag "desktop" (CGO, finestra e tray: su macOS e Windows)
	CGO_ENABLED=1 go test -tags desktop ./cmd/arenile-desktop/... ./internal/desktop/...

.PHONY: e2e
e2e: web-build ## Test end-to-end Playwright con server di prova e dati demo
ifneq ($(HAS_E2E),)
	cd e2e && npx playwright test
else
	@echo "e2e/ not present yet: skipping end-to-end tests"
endif

.PHONY: e2e-smoke
e2e-smoke: web-build ## Spec Playwright essenziali di una pull request (E2E_SMOKE)
ifneq ($(HAS_E2E),)
	cd e2e && npx playwright test $(E2E_SMOKE)
else
	@echo "e2e/ not present yet: skipping end-to-end tests"
endif

.PHONY: lighthouse
lighthouse: build ## Lighthouse mobile (rete e CPU rallentate) sulla pagina pubblica: stampa punteggi e LCP con gli obiettivi della specifica (solo avvisi)
	node e2e/lighthouse/run.mjs

# Only the packages with a time budget, one at a time (-p 1): next to the other
# packages the clock measures their load, not the operation under test.
.PHONY: test-perf
test-perf: ## Budget di tempo dei test Go con ARENILE_PERF_BUDGETS=1 (workflow Performance, non bloccante)
	@set -euo pipefail; \
	pkgs="$$(grep -rlE 'storetest\.(Perf|Budget)\(' internal --include='*_test.go' | xargs -n1 dirname | sort -u | sed 's|^|./|')"; \
	if [ -z "$$pkgs" ]; then echo "test-perf: nessun test con un budget di tempo trovato" >&2; exit 1; fi; \
	ARENILE_PERF_BUDGETS=1 POSTGRES_IMAGE=$(POSTGRES_IMAGE) scripts/with-postgres.sh test-perf go test -count=1 -p 1 -v -tags=integration $$pkgs

.PHONY: e2e-perf
e2e-perf: build ## Budget di tempo end-to-end con ARENILE_PERF_BUDGETS=1: Lighthouse e prenotazione M4 (workflow Performance, non bloccante)
	ARENILE_PERF_BUDGETS=1 node e2e/lighthouse/run.mjs
ifneq ($(HAS_E2E),)
	cd e2e && ARENILE_PERF_BUDGETS=1 npx playwright test tests/m4-acceptance.spec.ts
endif

.PHONY: acceptance-m4
acceptance-m4: build ## Accettazione M4 sul binario reale con curl (checkout, Stripe finto con webhook firmato, link magico, rimborso)
	scripts/acceptance/m4-real-binary.sh

.PHONY: check
check: gen-check lint test ## gen + verifica codice generato + lint + test (< 2 min)

.PHONY: check-full
check-full: check test-db test-race e2e ## check + test-db + test-race + e2e (prima della PR)

# ---------------------------------------------------------------------------
# Documentation site (docs-site/, Astro Starlight, own npm package)
# ---------------------------------------------------------------------------

DOCS_ENV := ASTRO_TELEMETRY_DISABLED=1

.PHONY: docs-dev
docs-dev: ## Sito della documentazione in sviluppo (Astro Starlight, http://localhost:4321)
ifneq ($(HAS_DOCS),)
	$(DOCS_ENV) npm --prefix docs-site run dev
else
	@echo "docs-site/ not present yet"
endif

.PHONY: docs-build
docs-build: ## Build statica della documentazione in docs-site/dist (ricerca, riferimento API, verifica link); ARENILE_DOCS_STRICT=1 esige tutti gli screenshot
ifneq ($(HAS_DOCS),)
	$(DOCS_ENV) npm --prefix docs-site run build
else
	@echo "docs-site/ not present yet"
endif

.PHONY: docs-check
docs-check: ## Verifica dei tipi della documentazione (astro check: componenti, contenuti, configurazione)
ifneq ($(HAS_DOCS),)
	$(DOCS_ENV) npm --prefix docs-site run check
else
	@echo "docs-site/ not present yet"
endif

.PHONY: docs-preview
docs-preview: ## Serve la build statica della documentazione (dopo make docs-build)
ifneq ($(HAS_DOCS),)
	$(DOCS_ENV) npm --prefix docs-site run preview
else
	@echo "docs-site/ not present yet"
endif

.PHONY: docs-screenshots
docs-screenshots: build ## Rigenera screenshot chiaro/scuro e dati demo della documentazione (binario reale + seed demo, Playwright); DOCS_ONLY=nome,prefisso-* per un sottoinsieme
ifneq ($(HAS_DOCS),)
	ARENILE_DOCS_BIN="$(BIN_DIR)/arenile" npm --prefix docs-site run screenshots
else
	@echo "docs-site/ not present yet"
endif

# ---------------------------------------------------------------------------
# Build
# ---------------------------------------------------------------------------

.PHONY: web-build
web-build: ## Compila le SPA e le copia in internal/http/static/{admin,booking}
ifneq ($(HAS_WEB),)
	npm --prefix web run build
	@set -euo pipefail; \
	for app in admin booking; do \
		dest="$(STATIC_DIR)/$$app"; \
		mkdir -p "$$dest"; \
		find "$$dest" -mindepth 1 ! -name .gitkeep -exec rm -rf {} +; \
		if [ -d "web/$$app/dist" ]; then \
			cp -R "web/$$app/dist/." "$$dest/"; \
			echo "web-build: copied web/$$app/dist -> $$dest"; \
		else \
			echo "WARNING: web/$$app/dist not found after build" >&2; \
		fi; \
		touch "$$dest/.gitkeep"; \
	done
else
	@echo "web/ not present yet: skipping frontend build (the server serves a placeholder page)"
endif

.PHONY: build
build: web-build ## Compila il binario statico in bin/arenile
	@mkdir -p "$(BIN_DIR)"
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/arenile ./cmd/arenile

.PHONY: build-desktop
build-desktop: web-build ## Launcher desktop in bin/arenile-desktop (DESKTOP_TAGS=desktop per la tray, richiede CGO)
	@mkdir -p "$(BIN_DIR)"
	@if [ -n "$(DESKTOP_TAGS)" ]; then \
		CGO_ENABLED=1 go build -trimpath -tags "$(DESKTOP_TAGS)" -ldflags "$(LDFLAGS)" -o bin/arenile-desktop ./cmd/arenile-desktop; \
	else \
		CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/arenile-desktop ./cmd/arenile-desktop; \
	fi

# Desktop packages (spec 29.1, docs/desktop-build.md): output in dist/desktop (git-ignored).
# Signing is enabled by the environment variables documented in the scripts; without them the
# packages are labelled -unsigned. CI sets SKIP_WEB_BUILD=1 after embedding the web artifact.
DESKTOP_ENV := VERSION="$(VERSION)" DESKTOP_TAGS="$(DESKTOP_TAGS)"

.PHONY: desktop-build
desktop-build: ## Launcher desktop per questo sistema in dist/desktop/bin (SPA incluse)
	$(DESKTOP_ENV) scripts/desktop/build.sh

.PHONY: desktop-package-macos
desktop-package-macos: ## Arenile.app universale e .dmg in dist/desktop (solo su macOS)
	$(DESKTOP_ENV) scripts/desktop/package-macos.sh

.PHONY: desktop-package-windows
desktop-package-windows: ## Installer Windows (Inno Setup) in dist/desktop (Git Bash su Windows)
	$(DESKTOP_ENV) scripts/desktop/package-windows.sh all

.PHONY: desktop-package-linux
desktop-package-linux: ## AppImage Linux in dist/desktop (solo su Linux)
	$(DESKTOP_ENV) scripts/desktop/package-linux.sh

.PHONY: docker
docker: ## Costruisce l'immagine Docker locale ghcr.io/coste360/arenile:dev
	docker build -f deploy/Dockerfile --build-arg VERSION=$(VERSION) -t $(IMAGE):dev .

.PHONY: up
up: ## Avvia un'istanza locale vuota con docker compose (compose.yaml, build dai sorgenti)
	docker compose up --build

.PHONY: clean
clean: ## Rimuove binario, build del frontend e file temporanei (conserva ./bin/golangci-lint)
	rm -rf bin/arenile bin/arenile-desktop tmp dist coverage.out web/admin/dist web/booking/dist playwright-report test-results e2e/playwright-report e2e/test-results docs-site/dist docs-site/.astro
	@for app in admin booking; do \
		if [ -d "$(STATIC_DIR)/$$app" ]; then find "$(STATIC_DIR)/$$app" -mindepth 1 ! -name .gitkeep -exec rm -rf {} +; fi; \
	done
