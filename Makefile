SHELL := /bin/bash
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := help

BASE_URL ?= http://localhost:8080
RACE_COUNT ?= 20
# FLAGS=off runs the race tests without the bonus features.
FLAGS    ?= on
LEFTOVERS ?= 2500
RACE_ENV := $(if $(filter off,$(FLAGS)),RATE_LIMIT=false BATCHING=false SURGE=false,)
BIN      := $(CURDIR)/bin
COMPOSE  := docker compose
PROD     := SITE_HOST=localhost docker compose -p tomato-prod -f docker-compose.yml -f docker-compose.prod.yml
# The commit, for /healthz.
export VERSION ?= $(shell git describe --always --abbrev=40 --exclude='*' --dirty)

GOLANGCI_LINT_VERSION := v2.16.0
SQLC_VERSION          := v1.31.1
GOLANGCI_LINT := $(BIN)/golangci-lint-$(GOLANGCI_LINT_VERSION)
SQLC          := $(BIN)/sqlc-$(SQLC_VERSION)

.PHONY: help dev down logs prod prod-down test measure race lint shellcheck contract sim build generate generate-check \
	web web-dev web-test web-e2e web-generate web-generate-check

help: ## List the commands
	@awk -F':.*## ' '/^[a-z0-9-]+:.*## / {printf "  make %-19s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

dev: .env ## Build and start app, Postgres and Redis in Docker
	$(COMPOSE) up --build --detach --wait
	@addr=$$($(COMPOSE) port app 8080); echo "API   http://localhost:$${addr##*:}"; echo "Docs  http://localhost:$${addr##*:}/docs"

down: ## Stop the dev stack (data is kept)
	$(COMPOSE) down

logs: ## Follow the app's logs
	$(COMPOSE) logs --follow app

# The certificate comes from an authority that Caddy makes up. Its root goes to a file
# for SSL_CERT_FILE, so that nobody has to install it.
prod: .env ## The production stack on this machine, at https://localhost
	$(PROD) up --build --detach --wait
	@mkdir -p $(BIN); $(PROD) cp caddy:/data/caddy/pki/authorities/local/root.crt $(BIN)/caddy-root.crt
	@echo "Check it with:  SSL_CERT_FILE=$(BIN)/caddy-root.crt scripts/verify-live.sh https://localhost"

prod-down: ## Stop the local production stack and delete its data
	$(PROD) down --volumes

# First run only: random secrets, kept out of git.
.env:
	@sed -e "s/^JWT_SECRET=$$/JWT_SECRET=$$(openssl rand -hex 32)/" \
	     -e "s/^POSTGRES_PASSWORD=$$/POSTGRES_PASSWORD=$$(openssl rand -hex 16)/" .env.example > .env
	@echo "created .env with new random secrets"

# The race suite runs last and alone: next to the other packages it overloads a
# small CI machine.
test: ## All Go tests with -race, on real Postgres and Redis
	go test -race -count=1 $$(go list ./... | grep -v /test/race)
	go test -race -count=1 ./test/race/...

measure: ## How long a waiting order needs among LEFTOVERS=2500 old ones. About 2 minutes, for CI
	MEASURE=$(LEFTOVERS) go test -count=1 -v -run TestWaitingOrderAmongLeftovers ./internal/dispatch

# The Make of macOS (3.81) ignores .SHELLFLAGS. Without pipefail the exit code is
# grep's, which is 0 even when a test fails.
race: ## Dispatch race tests, 20 times (RACE_COUNT=n; FLAGS=off: no bonus features)
	set -o pipefail; $(RACE_ENV) go test -race -count=$(RACE_COUNT) -timeout 30m -v ./test/race/... | grep -vE '^=== (RUN|PAUSE|CONT)'

lint: $(GOLANGCI_LINT) ## golangci-lint, and no now() in SQL
	$(GOLANGCI_LINT) run ./...
	@if grep -rniE '\bnow\(\)|current_timestamp' db --include='*.sql'; then echo "lint: use clock_timestamp() instead"; exit 1; fi

shellcheck: ## Check the scripts (needs shellcheck)
	shellcheck -x scripts/*.sh deploy/*.sh test/deploy/*.sh test/deploy/swapon

contract: ## Black-box tests against BASE_URL
	BASE_URL=$(BASE_URL) go test -tags contract -count=1 -v ./test/contract/...

sim: ## Simulator against BASE_URL (ARGS="--riders 100 --orders 300", see ARGS=-h)
	BASE_URL=$(BASE_URL) go run ./cmd/sim $(ARGS)

build: ## bin/tomato and bin/sim
	CGO_ENABLED=0 go build -trimpath -o $(BIN)/ ./cmd/tomato ./cmd/sim

generate: $(SQLC) ## Regenerate the sqlc code
	$(SQLC) generate

generate-check: $(SQLC) ## Fail if the committed sqlc code is out of date
	$(SQLC) diff

web: web/node_modules ## Build the pages into web/dist, for the next make build
	cd web && npm run build

web-dev: web/node_modules ## The pages at :5173, with reloading and the API of BASE_URL
	cd web && BASE_URL=$(BASE_URL) npm run dev

web-test: web/node_modules ## Types, lint and unit tests of the pages
	cd web && npm run typecheck && npm run lint && npm test

web-e2e: web/node_modules ## Playwright against BASE_URL (ARGS=home.spec.ts)
	cd web && npx playwright install chromium && BASE_URL=$(BASE_URL) npm run e2e -- $(ARGS)

web-generate: web/node_modules ## Regenerate the pages' types from openapi.yaml
	cd web && npm run generate

web-generate-check: web/node_modules ## Fail if those types are out of date
	cd web && npm run generate -- --check

web/node_modules: web/package.json web/package-lock.json
	cd web && npm ci --no-audit --no-fund
	@touch $@

$(GOLANGCI_LINT):
	GOBIN=$(BIN) go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	@mv $(BIN)/golangci-lint $@

$(SQLC):
	GOBIN=$(BIN) go install github.com/sqlc-dev/sqlc/cmd/sqlc@$(SQLC_VERSION)
	@mv $(BIN)/sqlc $@
