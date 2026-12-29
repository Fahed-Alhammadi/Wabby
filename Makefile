# Common tasks. `make` builds everything into ./bin.
VERSION ?= 1.6.0
BUILD   ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/fahed-alhammadi/wabby/internal/version.Version=$(VERSION) -X github.com/fahed-alhammadi/wabby/internal/version.Build=$(BUILD)

.PHONY: all web build test lint image smoke run screenshots web-test

all: web build

web:            ## build the web interface into internal/manager/webui/dist
	cd web && pnpm install --frozen-lockfile && pnpm build

build:          ## build the programs into ./bin
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/ ./cmd/...

test:           ## run every test with the race detector
	go vet ./...
	go test -race -timeout 25m ./...

lint:           ## the checks CI runs besides the tests
	test -z "$$(gofmt -l cmd internal)"
	shellcheck docker/entrypoint.sh tests/smoke.sh tests/update.sh tests/restore.sh tests/web/run.sh scripts/run-local.sh
	cd web && pnpm typecheck

image:          ## build the container image locally
	docker build -f docker/Dockerfile --build-arg VERSION=$(VERSION) --build-arg BUILD=$(BUILD) --build-arg GEOIP_MONTH=$(shell date -u +%Y-%m) -t wabby:local .
smoke:          ## container smoke test (needs `make image` first)
	tests/smoke.sh wabby:local
	tests/update.sh wabby:local
	tests/restore.sh wabby:local
screenshots: all   ## retake screenshots/web and the website pictures (macOS, needs Google Chrome)
	tests/screenshots/run.sh

web-test: all   ## browser tests of the console (needs Google Chrome)
	tests/web/run.sh
run:            ## run engine and console on this machine without Docker (see scripts/run-local.sh)
	scripts/run-local.sh
