.PHONY: build test test-verbose test-coverage test-python test-examples test-typescript test-all \
       lint drift liquidcheck docs-check fmt clean validate docker docker-up docker-down \
       gui-dev gui-build gui-typecheck gui-test gui-test-e2e gui-verify playground playground-verify \
       helm-lint helm-template helm-package \
       bench bench-report \
       release changelog-finalize run setup hooks help

BINARY    := mockagents
# On-disk name of the compiled binary. Windows needs the .exe suffix:
# cmd.exe cannot execute an extensionless PE file, so anything that shells
# out to it (the GUI browser suite, for one) fails without it. BINARY stays
# the logical name used for the Docker image tag.
ifeq ($(OS),Windows_NT)
BIN_OUT   := $(BINARY).exe
else
BIN_OUT   := $(BINARY)
endif
GO        := go
VERSION   ?= dev
LDFLAGS   := -s -w -X main.version=$(VERSION)

## Build
build:                          ## Compile Go binary
	$(GO) build -ldflags="$(LDFLAGS)" -o $(BIN_OUT) ./cmd/mockagents/

## Testing
test:                           ## Run Go tests
	$(GO) test ./... -count=1 -timeout 5m

test-verbose:                   ## Run Go tests with verbose output
	$(GO) test ./... -v -count=1 -timeout 5m

# The race detector requires CGO_ENABLED=1 and a C compiler (gcc/clang).
# This codebase is otherwise pure-Go (modernc.org/sqlite, no cgo), so a bare
# dev box — notably Windows without mingw — cannot run this target and will
# error with "requires cgo". CI runs it on the Linux leg, which always has
# a C toolchain; see CONTRIBUTING.md "Race detection".
test-race:                      ## Run Go tests with race detector (needs a C compiler)
	CGO_ENABLED=1 $(GO) test ./... -count=1 -race -timeout 5m

test-coverage:                  ## Run Go tests with coverage report
	$(GO) test ./... -coverprofile=coverage.out -count=1 -timeout 5m
	$(GO) tool cover -func=coverage.out
	@echo "---"
	@$(GO) tool cover -func=coverage.out | grep total

test-python:                    ## Run Python SDK tests
	cd sdk/python && python -m pytest tests/ -v

test-typescript:                ## Run TypeScript SDK tests
	cd sdk/typescript && npm test

# Autoload off so the run depends only on pytest core — see the matching note in
# .github/workflows/ci.yml.
test-examples:                  ## Run the examples/ fixture-shape tests
	cd examples && PYTEST_DISABLE_PLUGIN_AUTOLOAD=1 python -m pytest tests/ -v

test-all: test test-python test-examples test-typescript ## Run all tests (Go + Python + examples + TypeScript)

## Code Quality
lint:                           ## Run Go vet
	$(GO) vet ./...

drift:                          ## Check api-spec $refs + schema fields vs Go types + licenses
	$(GO) run ./tools/driftcheck

liquidcheck:                    ## Check docs/ for unterminated Liquid openers
	$(GO) run ./tools/liquidcheck

docs-check: drift liquidcheck   ## Check API/config drift, generated catalogs and tracked Markdown local path targets
	$(GO) run ./tools/contractcheck
	$(GO) run ./tools/handoffcatalog -check
	$(GO) run ./tools/doccheck

fmt:                            ## Format Go code
	gofmt -w .

## Validation
validate: build                 ## Validate example agent definitions
	./$(BIN_OUT) validate examples/

## Demo
playground:                     ## Run the Agent Playground demo (embedded mock) on :7070
	$(GO) run ./demo/agent-playground/cmd/playground serve

playground-verify:              ## End-to-end self-check of the Agent Playground (52 checks)
	$(GO) run ./demo/agent-playground/cmd/playground verify --embedded

## GUI
gui-dev:                        ## Run the web console in dev mode on :3001
	cd gui && npm run dev

gui-build:                      ## Build the web console for production
	cd gui && npm run build

gui-typecheck:                  ## Typecheck the web console (tsc --noEmit)
	cd gui && npm run typecheck

gui-test:                       ## Component + accessibility tests (vitest/jsdom)
	cd gui && npm test

gui-test-e2e:                   ## Browser smoke tests against a real server (playwright)
	cd gui && npm run test:e2e

gui-verify: build gui-typecheck gui-build gui-test gui-test-e2e ## Full UX-08 GUI delivery gate

## Helm
helm-lint:                      ## Lint the MockAgents Helm chart
	helm lint ./deploy/helm/mockagents --values ./deploy/helm/mockagents/ci/test-values.yaml

helm-template:                  ## Render the chart with CI test values
	helm template demo ./deploy/helm/mockagents --values ./deploy/helm/mockagents/ci/test-values.yaml

helm-package:                   ## Package the chart into dist/*.tgz
	mkdir -p dist
	helm package ./deploy/helm/mockagents --destination dist

## Docker
docker:                         ## Build Docker image
	docker build -t $(BINARY):latest .

docker-up:                      ## Start services with docker-compose
	docker compose up -d

docker-down:                    ## Stop docker-compose services
	docker compose down

## Benchmarks
bench:                          ## Run Go benchmarks (engine hot paths)
	$(GO) test -run=^$$ -bench=. -benchmem -benchtime=1s ./internal/engine/...

bench-report:                   ## Run benchmarks and refresh docs/benchmarks/latest.{json,md}
	$(GO) run ./tools/benchreport -pkg ./internal/engine/... -out docs/benchmarks -benchtime 1s -count 1

## Release
release:                        ## Build release binaries with GoReleaser (dry run)
	goreleaser release --snapshot --clean

changelog-finalize:             ## Promote CHANGELOG [Unreleased] -> [VERSION] (e.g. make changelog-finalize VERSION=0.4.0)
	@test "$(VERSION)" != "dev" || { echo "set VERSION, e.g. make changelog-finalize VERSION=0.4.0"; exit 1; }
	sh scripts/finalize-changelog.sh $(VERSION)

## Development
run: build                      ## Build and run with example agents
	./$(BIN_OUT) start --agents-dir examples --log-level debug

setup:                          ## Install development tools (git hooks are opt-in: make hooks)
	$(GO) install golang.org/x/tools/cmd/goimports@latest
	@echo "Go tools installed."
	@if command -v pip > /dev/null 2>&1; then \
		cd sdk/python && pip install -e ".[dev]"; \
		echo "Python SDK installed."; \
	fi

hooks:                          ## Maintainers: activate tracked git hooks (core.hooksPath)
	git config core.hooksPath hooks
	@chmod +x hooks/* 2>/dev/null || true
	@echo "Git hooks activated (core.hooksPath=hooks)."

## Cleanup
clean:                          ## Remove build artifacts
	rm -f $(BINARY) $(BINARY).exe coverage.out .mockagents.db

## Help
help:                           ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2}'

.DEFAULT_GOAL := help
