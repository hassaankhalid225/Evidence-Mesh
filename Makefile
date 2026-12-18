# EvidenceMesh developer tasks. `make help` lists targets.
SHELL := /bin/bash
GO ?= go
BIN := bin
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/hassaankhalid225/evidence-mesh/internal/version.Version=$(VERSION)

.PHONY: help
help: ## Show targets
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "  %-14s %s\n",$$1,$$2}'

.PHONY: fmt
fmt: ## Format Go code
	gofmt -s -w $$(git ls-files '*.go')

.PHONY: lint
lint: ## Static analysis
	$(GO) vet ./...
	golangci-lint run ./...

.PHONY: test
test: ## Unit, property and golden tests (no network)
	$(GO) test -race -count=1 -timeout 30m ./...

.PHONY: cover
cover: ## Tests with coverage report
	$(GO) test -count=1 -coverprofile=coverage.out ./... && $(GO) tool cover -func=coverage.out | tail -1

.PHONY: check
check: ## Everything CI runs
	@test -z "$$(gofmt -s -l $$(git ls-files '*.go'))" || (echo "gofmt needed:"; gofmt -s -l $$(git ls-files '*.go'); exit 1)
	$(MAKE) lint test

.PHONY: build
build: ## Build all binaries into ./bin (reproducible flags)
	CGO_ENABLED=0 $(GO) build -trimpath -buildvcs=false -ldflags '$(LDFLAGS)' -o $(BIN)/ ./cmd/...

.PHONY: release release-check
release: ## Release binaries for 6 platforms + SHA256SUMS + CycloneDX SBOMs into dist/VERSION (VERSION=v0.1.0)
	./scripts/release.sh --version $(VERSION)
release-check: ## Build every release binary twice, from two paths, and fail unless byte-identical
	./scripts/release.sh --version v0.0.0-reproducibility-check --verify --out dist/reproducibility-check

.PHONY: demo
demo: build ## Offline end-to-end demo: seed → collect → reconcile → sign → verify
	./scripts/demo.sh

.PHONY: web-deps web-check web-build web-dev
web-deps: ## Install the web app's exact dependencies (needs Node 22.12+)
	cd web && npm ci --no-audit --no-fund
web-check: web-deps ## Web app: API type drift, typecheck, lint, tests, build (what CI runs)
	cd web && npm run check
web-build: web-deps ## Build the web app into internal/webui/dist (embedded by build-full)
	cd web && npm run build

.PHONY: build-full
build-full: web-build ## Binaries with the web app embedded in emserver (needs Node 22.12+)
	CGO_ENABLED=0 $(GO) build -trimpath -buildvcs=false -tags webui -ldflags '$(LDFLAGS)' -o $(BIN)/ ./cmd/...
web-dev: ## Web app dev server on :5173, proxying /api and /auth to emserver on :8080
	cd web && npm run dev

.PHONY: e2e
e2e: ## Browser E2E tests: emserver with the web app on a simulated store, Playwright + Chromium (Node 22.12+)
	./scripts/e2e.sh

.PHONY: defects
defects: build ## Run the seeded defect suite and print detection metrics
	$(BIN)/emctl defects --fixtures fixtures/sim --out .em/defects
