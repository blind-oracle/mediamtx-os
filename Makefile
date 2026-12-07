# MediaMTX OS — common tasks. `make help` lists them.

ARCH     ?= arm64
GO       ?= go
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
FUZZTIME ?= 30s
export VERSION

UNAME_S := $(shell uname -s)
UNAME_M := $(shell uname -m)
ifeq ($(UNAME_S),Darwin)
  HOST_MTX := darwin-$(if $(filter arm64,$(UNAME_M)),arm64,amd64)
else
  HOST_MTX := $(if $(filter aarch64 arm64,$(UNAME_M)),arm64,amd64)
endif
MTX_BIN := $(CURDIR)/.cache/mediamtx-$(HOST_MTX)/mediamtx

.PHONY: help all test lint fmt vet check-stage test-integration test-nmcli fuzz build cross \
        stage-files image smoke e2e dev docs docs-check clean

help: ## Show this help
	@grep -hE '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-18s %s\n", $$1, $$2}'

all: lint test ## Lint and unit-test

test: ## Unit tests
	$(GO) test -race -count=1 ./...

vet: ## go vet
	$(GO) vet ./...
	$(GO) vet -tags integration ./internal/mtxconf/
	$(GO) vet -tags nmcli ./internal/netcfg/

fmt: ## Format Go code
	gofmt -w cmd internal

lint: vet check-stage ## gofmt check, go vet, stage/script checks (golangci-lint if installed)
	@out="$$(gofmt -l cmd internal)"; if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	@if command -v golangci-lint >/dev/null; then golangci-lint run; else echo "golangci-lint not installed; skipping"; fi

check-stage: ## Check the pi-gen stage (exec bits, line endings, shellcheck)
	./scripts/check-stage.sh

$(MTX_BIN):
	@mkdir -p $(dir $@)
	tar -xzf "$$(./scripts/fetch-mediamtx.sh $(HOST_MTX))" -C $(dir $@) mediamtx

test-integration: $(MTX_BIN) ## Tests against the real MediaMTX binary
	MEDIAMTX_BIN=$(MTX_BIN) $(GO) test -tags integration -count=1 -v -run 'TestReal' ./internal/mtxconf/

test-nmcli: ## Keyfile round-trip tests with the real nmcli (needs NetworkManager's nmcli)
	$(GO) test -tags nmcli -count=1 -v -run 'TestNmcli' ./internal/netcfg/

fuzz: ## Fuzz the boot-file parser
	$(GO) test ./internal/bootcfg -run '^$$' -fuzz FuzzParse -fuzztime $(FUZZTIME)

build: ## Build mediamtx-os for this machine (dist/)
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o dist/mediamtx-os ./cmd/mediamtx-os

cross: ## Build mediamtx-os for the Raspberry Pi (dist/)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o dist/mediamtx-os-linux-arm64 ./cmd/mediamtx-os
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=6 $(GO) build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o dist/mediamtx-os-linux-armv6 ./cmd/mediamtx-os

stage-files: ## Prepare the pi-gen stage inputs for ARCH (arm64|armhf)
	./scripts/stage-files.sh $(ARCH)

image: ## Build an image locally for ARCH (Linux + Docker; output in out/)
	./scripts/local-build.sh $(ARCH)

smoke: ## Smoke-test out/*-ARCH.img.xz (Linux, sudo)
	sudo ./scripts/smoke-test-image.sh "$$(ls out/*-$(ARCH).img.xz | head -n1)" $(ARCH)

e2e: ## End-to-end test of out/*-arm64.img.xz in systemd-nspawn (Linux arm64, sudo)
	sudo ./scripts/e2e-test-image.sh "$$(ls out/*-arm64.img.xz | head -n1)"

dev: ## Run the web UI locally against a test-pattern MediaMTX (http://127.0.0.1:8080)
	./scripts/dev-run.sh

docs: ## Regenerate the settings table in docs/configuration.md
	./scripts/gen-docs.sh

docs-check: docs ## Fail if docs/configuration.md is out of date
	git diff --exit-code -- docs/configuration.md

clean: ## Remove build outputs
	rm -rf dist out tmp
	rm -f stage-mediamtx/build-info.env stage-mediamtx/01-mediamtx/files/mediamtx_*.tar.gz stage-mediamtx/02-mediamtx-os/files/mediamtx-os
