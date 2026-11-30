# Run inside `nix develop` (see flake.nix).
.PHONY: all web build test test-go test-web check run-fake clean

BIN := bin/immich-social-view
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

all: build

web/node_modules: web/package.json web/pnpm-lock.yaml
	cd web && pnpm install --frozen-lockfile
	touch $@

web: web/node_modules
	cd web && pnpm build

build: web
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o $(BIN) ./cmd/immich-social-view
	CGO_ENABLED=0 go build -trimpath -o bin/fake-immich ./cmd/fake-immich

test: test-go test-web

test-go:
	CGO_ENABLED=0 go test ./...

test-web: web/node_modules
	cd web && pnpm test

check: web/node_modules
	go vet ./...
	test -z "$$(gofmt -l .)"
	cd web && pnpm check

run-fake:
	CGO_ENABLED=0 go run ./cmd/fake-immich

clean:
	rm -rf bin web/dist/assets web/dist/index.html
