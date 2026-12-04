SHELL := /usr/bin/env bash
.SHELLFLAGS := -euo pipefail -c
.DEFAULT_GOAL := help

BIN := $(CURDIR)/bin
export PATH := $(BIN):$(PATH)

GOLANGCI_VERSION := v2.15.0
LEFTHOOK_VERSION := v2.2.4
VALE_VERSION := v3.29.0
GOVULNCHECK_VERSION := v1.10.0

.PHONY: help tools hooks fmt fmt-check lint test test-race test-integration cover vuln docs-lint check

help: ## List targets
	@awk -F':.*## ' '/^[a-z-]+:.*## / {printf "%-18s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

tools: ## Install pinned tools into ./bin
	@mkdir -p $(BIN)
	curl -sSfL https://raw.githubusercontent.com/golangci/golangci-lint/$(GOLANGCI_VERSION)/install.sh | sh -s -- -b $(BIN) $(GOLANGCI_VERSION)
	GOBIN=$(BIN) go install github.com/evilmartians/lefthook/v2@$(LEFTHOOK_VERSION)
	GOBIN=$(BIN) go install github.com/vale-cli/vale/v3/cmd/vale@$(VALE_VERSION)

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

test-race: ## Unit tests with the race detector and coverage
	go test -race -count=1 -coverpkg=./internal/... -coverprofile=coverage.out ./...

test-integration: ## Integration tests, need Docker
	go test -race -count=1 -tags=integration ./...

cover: test-race ## Enforce the coverage floor
	scripts/check-coverage.sh coverage.out .coverage-floor

vuln: ## Scan for known vulnerabilities
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

docs-lint: ## Lint prose in tracked Markdown files
	git ls-files -z '*.md' | xargs -0 vale

check: fmt-check lint cover docs-lint ## Everything CI runs
