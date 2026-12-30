# Standalone Go module. Prefer the Go installation on PATH.
GO ?= $(shell command -v go 2>/dev/null || { if test -x ../.dev/tools/go/bin/go; then echo ../.dev/tools/go/bin/go; else echo go; fi; })
PYTHON ?= python3
export GOWORK := off
export GOTOOLCHAIN := local
export GOPROXY := off

.PHONY: build test race vet smoke verify bench linux package-mac release
build:
	@mkdir -p dist
	$(GO) build -trimpath -o dist/pulse-native ./cmd/pulse
	mv -f dist/pulse-native ./pulse

test:
	$(GO) test ./...

race:
	$(GO) test -race ./...

vet:
	$(GO) vet ./...

smoke: build
	$(PYTHON) -B scripts/smoke.py
	$(PYTHON) -B scripts/login_smoke.py
	$(PYTHON) -B scripts/platform_smoke.py
	$(PYTHON) -B scripts/classic_smoke.py
	./pulse validate --fleet examples/fleet.example.json
	./pulse validate --fleet examples/mac.example.json
	./pulse validate --fleet examples/auto.example.json
	./pulse validate --fleet examples/mixed.example.json

verify: test vet smoke

bench:
	$(GO) test -run '^$$' -bench . -benchmem ./internal/...

linux:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -o dist/pulse-linux-amd64 ./cmd/pulse

package-mac: build
	@test "$$($(GO) env GOOS)/$$($(GO) env GOARCH)" = darwin/arm64
	$(PYTHON) -B scripts/package.py dist

release:
	$(PYTHON) -B scripts/release.py
	$(PYTHON) -B scripts/test_install.py
