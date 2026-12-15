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
	$(GO) test -race -count=1 ./...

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

.PHONY: demo
demo: build ## Offline end-to-end demo: seed → collect → reconcile → sign → verify
	./scripts/demo.sh

.PHONY: defects
defects: build ## Run the seeded defect suite and print detection metrics
	$(BIN)/emctl defects --fixtures fixtures/sim --out .em/defects
