HOST_OS := $(shell go env GOHOSTOS)
PLATFORM := $(subst darwin,macos,$(HOST_OS))
EXE := $(if $(filter windows,$(HOST_OS)),.exe)
WAILS ?= $(firstword $(wildcard build/tools/wails$(EXE)) wails)
LINT_PKG := github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0

.PHONY: build launch run dev launch-clean test test-go test-ts test-ui lint lint-go lint-ts build-windows build-macos launch-windows launch-macos run-windows run-macos

build: build-$(PLATFORM)
launch: launch-$(PLATFORM)
run: run-$(PLATFORM)

dev:
	$(WAILS) dev

# Wails packages the native webview and guide on the target OS.
build-windows build-macos:
	$(if $(filter build-$(PLATFORM),$@),,$(error Run $@ on $(patsubst build-%,%,$@)))
	@node build/wails-build.mjs "$(WAILS)"

run-windows: build-windows
run-macos: build-macos

launch-windows run-windows:
	$(if $(filter windows,$(PLATFORM)),,$(error Run $@ on Windows))
	./build/bin/Rilo.exe

launch-macos run-macos:
	$(if $(filter macos,$(PLATFORM)),,$(error Run $@ on macOS))
	open build/bin/Rilo.app

# An empty session in a new temporary folder. Your saved connections and drafts stay out of it.
launch-clean:
	dir="$$(mktemp -d)" && RILO_DATA_DIR="$$dir" "$(MAKE)" --no-print-directory launch

test:
	@"$(MAKE)" --no-print-directory -k test-go test-ts

test-go:
	go test ./internal/...

test-ts:
	npm --prefix frontend test

# Drives the real backend in Edge. Run make build once first to generate the bindings.
test-ui:
	npm --prefix frontend run build
	go build -tags dev -o build/ui-test/Rilo$(EXE) .
	npm --prefix frontend run test:ui

lint:
	@"$(MAKE)" --no-print-directory -k lint-go lint-ts

lint-ts:
	npm --prefix frontend run lint

lint-go:
	@golangci-lint version >/dev/null 2>&1 || { echo "Installing golangci-lint..."; go install ${LINT_PKG}; }
	@echo "Found golangci-lint, running..."
	golangci-lint run
