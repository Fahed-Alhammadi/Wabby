# Common tasks. `make` builds everything into ./bin.
VERSION ?= 0.1.0
BUILD   ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/fahed-alhammadi/wabby/internal/version.Version=$(VERSION) -X github.com/fahed-alhammadi/wabby/internal/version.Build=$(BUILD)

.PHONY: all web build test lint images smoke run

all: web build

web:            ## build the web interface into internal/manager/webui/dist
	cd web && pnpm install --frozen-lockfile && pnpm build

build:          ## build the three programs into ./bin
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/ ./cmd/...

test:           ## run every test with the race detector
	go vet ./...
	go test -race ./...

lint:           ## the checks CI runs besides the tests
	test -z "$$(gofmt -l cmd internal)"
	shellcheck docker/entrypoint.sh tests/smoke.sh scripts/run-local.sh
	cd web && pnpm typecheck

images:         ## build both container images locally
	docker build -f docker/Dockerfile.engine  --build-arg VERSION=$(VERSION) --build-arg BUILD=$(BUILD) -t wabby-engine:local .
	docker build -f docker/Dockerfile.console --build-arg VERSION=$(VERSION) --build-arg BUILD=$(BUILD) -t wabby-console:local .
smoke:          ## container smoke test (needs `make images` first)
	tests/smoke.sh wabby-engine:local wabby-console:local
run:            ## run engine and console on this machine without Docker (see scripts/run-local.sh)
	scripts/run-local.sh
