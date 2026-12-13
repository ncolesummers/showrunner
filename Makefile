SHELL := /usr/bin/env bash
.SHELLFLAGS := -euo pipefail -c
.DEFAULT_GOAL := help

BIN := $(CURDIR)/bin
export PATH := $(BIN):$(PATH)

GOLANGCI_VERSION := v2.15.0
LEFTHOOK_VERSION := v2.2.4
VALE_VERSION := v3.29.0
GOVULNCHECK_VERSION := v1.10.0
SQLC_VERSION := v1.31.1

# Weaver ships prebuilt binaries only. Each build is pinned by the SHA-256
# that its GitHub release publishes. See ADR 6.
WEAVER_VERSION := v0.29.0
PLATFORM := $(shell uname -sm)
ifeq ($(PLATFORM),Linux x86_64)
WEAVER_TARGET := x86_64-unknown-linux-gnu
WEAVER_SHA256 := 4d15f5cd47ff667b4a7b373c4c0ecfaeb1e8f4718a41e239ccae6a9833831da2
else ifeq ($(PLATFORM),Linux aarch64)
WEAVER_TARGET := aarch64-unknown-linux-gnu
WEAVER_SHA256 := bbafa201933209a192b19fdeab59593f58d0ee8d618e6ca3dae4132a037f91f6
else ifeq ($(PLATFORM),Darwin arm64)
WEAVER_TARGET := aarch64-apple-darwin
WEAVER_SHA256 := ced60fe9bf254db9105687f43abe6cb6722c9c1dfe0e777f632a69a84a0fda20
else ifeq ($(PLATFORM),Darwin x86_64)
WEAVER_TARGET := x86_64-apple-darwin
WEAVER_SHA256 := 5b9d3ffdf8879b8a19d8d2310d8b3bac2d042ab792042e833721c616c72d32f4
endif
WEAVER_TARBALL := $(BIN)/weaver-$(WEAVER_TARGET).tar.xz

.PHONY: help tools hooks fmt fmt-check lint test test-race test-integration cover vuln docs-lint registry-check registry-gen registry-drift sqlc-gen sqlc-drift check up down wipe

help: ## List targets
	@awk -F':.*## ' '/^[a-z-]+:.*## / {printf "%-18s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

tools: ## Install pinned tools into ./bin
	@mkdir -p $(BIN)
	curl -sSfL https://raw.githubusercontent.com/golangci/golangci-lint/$(GOLANGCI_VERSION)/install.sh | sh -s -- -b $(BIN) $(GOLANGCI_VERSION)
	GOBIN=$(BIN) go install github.com/evilmartians/lefthook/v2@$(LEFTHOOK_VERSION)
	GOBIN=$(BIN) go install github.com/vale-cli/vale/v3/cmd/vale@$(VALE_VERSION)
	CGO_ENABLED=0 GOBIN=$(BIN) go install github.com/sqlc-dev/sqlc/cmd/sqlc@$(SQLC_VERSION)
	@test -n "$(WEAVER_TARGET)" || { echo "weaver: no pinned build for $(PLATFORM)" >&2; exit 1; }
	curl -sSfL -o $(WEAVER_TARBALL) https://github.com/open-telemetry/weaver/releases/download/$(WEAVER_VERSION)/weaver-$(WEAVER_TARGET).tar.xz
	echo "$(WEAVER_SHA256)  $(WEAVER_TARBALL)" | shasum -a 256 -c - || { rm -f $(WEAVER_TARBALL); exit 1; }
	tar -xJf $(WEAVER_TARBALL) -C $(BIN) --strip-components=1 weaver-$(WEAVER_TARGET)/weaver
	rm $(WEAVER_TARBALL)

hooks: ## Install git hooks
	lefthook install

fmt: ## Format Go code
	golangci-lint fmt

fmt-check: ## Fail if Go code is not formatted
	golangci-lint fmt --diff

lint: ## Run linters and the TODO check
	golangci-lint run
	scripts/check-todos.sh

test: ## Unit tests, short mode
	go test -short ./...

# The pre-push hook runs this, so it must not need the local stack. The
# coverage floor is left to make check.
test-race: ## Unit tests with the race detector. Needs no stack
	go test -short -race -count=1 ./...

# Code that reaches Postgres or NATS is covered only by integration tests, so
# the coverage profile comes from this run. See ADR 9.
test-integration: ## Every test, with the race detector and coverage. Needs the local stack: make up
	go test -race -count=1 -tags=integration -coverpkg=./internal/... -coverprofile=coverage.out ./...

# The local stack. See ADR 7.
COMPOSE := docker compose --env-file deploy/local/ports.env --file deploy/local/compose.yaml

# Compose cannot check the Collector's health, because its image has no shell.
# So the second step asks its health_check extension, for up to 30 seconds.
up: ## Start the local stack and wait until it is ready
	$(COMPOSE) up --detach --wait
	@addr="$$($(COMPOSE) port collector 13133)"; \
	for _ in $$(seq 1 30); do \
		if curl --silent --fail --output /dev/null "http://$$addr/"; then exit 0; fi; \
		sleep 1; \
	done; \
	echo "collector: not ready after 30 s" >&2; \
	$(COMPOSE) logs --tail 20 collector >&2; \
	exit 1

down: ## Stop the local stack and keep its data
	$(COMPOSE) down

wipe: ## Stop the local stack and delete its data
	$(COMPOSE) down --volumes

cover: test-integration ## Enforce the coverage floor. Needs the local stack: make up
	scripts/check-coverage.sh coverage.out .coverage-floor

vuln: ## Scan for known vulnerabilities
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

docs-lint: ## Lint prose in tracked Markdown files
	git ls-files -z '*.md' | xargs -0 vale

REGISTRY := telemetry/registry
VIOLATIONS := telemetry/testdata/violations

# The second step proves each policy still fires: the fixture breaks every
# policy once, and the IDs Weaver reports must match want.txt exactly.
registry-check: ## Check the telemetry registry against its policies
	weaver registry check --v2 -r $(REGISTRY) -p $(REGISTRY)/policies
	diff $(VIOLATIONS)/want.txt <( \
		{ weaver registry check --v2 -r $(VIOLATIONS) -p $(REGISTRY)/policies \
			--diagnostic-format json --diagnostic-stdout 2>/dev/null || true; } \
		| grep -o '"id": "showrunner_[a-z_]*"' | sed 's/"id": "\(.*\)"/\1/' | LC_ALL=C sort)

WIDEEVENT := internal/platform/telemetry/wideevent

registry-gen: ## Regenerate Go code from the telemetry registry
	weaver registry generate --v2 -r $(REGISTRY) -t telemetry/templates go $(WIDEEVENT)
	gofmt -w $(WIDEEVENT)/wideevent.go

registry-drift: ## Fail if the generated Go code differs from the registry
	tmp=$$(mktemp -d) && trap 'rm -rf "$$tmp"' EXIT && \
	weaver registry generate --v2 -r $(REGISTRY) -t telemetry/templates go "$$tmp" && \
	gofmt -w "$$tmp/wideevent.go" && \
	diff -u $(WIDEEVENT)/wideevent.go "$$tmp/wideevent.go"

SQLC_DRIFT := internal/platform/postgres/testdata/drift

sqlc-gen: ## Regenerate query code from SQL
	sqlc generate

# The last two steps prove the check still fires: one fixture is in step with
# its SQL, and the other drifts once in each way the script reports.
sqlc-drift: ## Fail if generated query code differs from its SQL
	scripts/check-sqlc-drift.sh .
	scripts/check-sqlc-drift.sh $(SQLC_DRIFT)/clean
	diff $(SQLC_DRIFT)/drifted/want.txt <(scripts/check-sqlc-drift.sh $(SQLC_DRIFT)/drifted 2>/dev/null || true)

check: fmt-check lint cover docs-lint registry-check registry-drift sqlc-drift ## Everything CI runs. Needs the local stack: make up
