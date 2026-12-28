HOST_OS := $(shell go env GOHOSTOS)
PLATFORM := $(subst darwin,macos,$(HOST_OS))
EXE := $(if $(filter windows,$(HOST_OS)),.exe)
# The tool always matches the library version in go.mod.
WAILS ?= go run github.com/wailsapp/wails/v3/cmd/wails3@$(shell go list -m -f '{{.Version}}' github.com/wailsapp/wails/v3)
# The release workflow sets this from the tag.
VERSION ?= 0.0.0
SET_VERSION := -X github.com/outofstack/rilo/internal/app.version=$(VERSION)
ISCC ?= C:/Program Files (x86)/Inno Setup 6/ISCC.exe
LINT_PKG := github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0

.PHONY: build installer launch run frontend notices resources dev dev-build dev-run launch-clean test test-go test-ts test-ui lint lint-go lint-ts build-windows build-macos launch-windows launch-macos run-windows run-macos

build: build-$(PLATFORM)
launch: launch-$(PLATFORM)
run: run-$(PLATFORM)

frontend/node_modules: frontend/package-lock.json
	npm --prefix frontend ci
	touch $@

# Generates the bindings and the frontend that Go embeds.
frontend: frontend/node_modules
	$(WAILS) generate bindings -ts -i -silent -d frontend/bindings
	npm --prefix frontend run build

# The licenses of the dependencies in the build. Each package must include them.
notices: frontend
	mkdir -p build/bin
	node build/notices.ts > build/bin/THIRD-PARTY-NOTICES.txt

# The icon, manifest and version that go build puts in every Windows executable.
resources:
ifeq ($(PLATFORM),windows)
	mkdir -p build/bin
	sed 's/0\.0\.0/$(VERSION)/g' build/windows/info.json > build/bin/info.json
	$(WAILS) generate syso -arch $(shell go env GOARCH) -icon build/windows/icon.ico -manifest build/windows/wails.exe.manifest -info build/bin/info.json -out rilo_windows.syso
	rm build/bin/info.json
endif

dev: frontend resources
	$(WAILS) dev -config build/config.yml -port 9245

# Steps run by make dev.
dev-build:
	mkdir -p build/dev/skills/rilo
	cp skills/rilo/SKILL.md build/dev/skills/rilo/
	go build -o build/dev/Rilo$(EXE) .
dev-run:
	./build/dev/Rilo$(EXE)

build-windows: frontend notices resources
	$(if $(filter windows,$(PLATFORM)),,$(error Run $@ on Windows))
	mkdir -p build/bin/skills/rilo
	go build -tags production -trimpath -ldflags "-w -s -H windowsgui $(SET_VERSION)" -o build/bin/Rilo.exe .
	cp skills/rilo/SKILL.md build/bin/skills/rilo/
	cp LICENSE build/bin/LICENSE.txt

build-macos: APP := build/bin/Rilo.app/Contents
build-macos: export CGO_CFLAGS := -mmacosx-version-min=12.0
build-macos: export CGO_LDFLAGS := -mmacosx-version-min=12.0
build-macos: frontend notices
	$(if $(filter macos,$(PLATFORM)),,$(error Run $@ on macOS))
	rm -rf build/bin/Rilo.app
	mkdir -p $(APP)/MacOS $(APP)/Resources/skills/rilo
	go build -tags production -trimpath -ldflags "-w -s $(SET_VERSION)" -o $(APP)/MacOS/Rilo .
	sed 's/0\.0\.0</$(VERSION)</' build/darwin/Info.plist > $(APP)/Info.plist
	$(WAILS) generate icons -input build/appicon.png -macfilename $(APP)/Resources/icons.icns -windowsfilename ""
	cp skills/rilo/SKILL.md $(APP)/Resources/skills/rilo/
	cp LICENSE $(APP)/Resources/LICENSE.txt
	cp build/bin/THIRD-PARTY-NOTICES.txt $(APP)/Resources/
	codesign --force --deep --sign - build/bin/Rilo.app

# Needs Inno Setup 6.
installer: build-windows
	$(WAILS) generate webview2bootstrapper -dir build/bin
	MSYS2_ARG_CONV_EXCL='*' "$(ISCC)" /Qp /DAppVersion=$(VERSION) build/windows/installer.iss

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

# Drives the real app in WebView2. Run make build once first to generate the bindings.
test-ui: resources
	npm --prefix frontend run build
	go build -tags uitest -ldflags "-H windowsgui" -o build/ui-test/Rilo$(EXE) .
	npm --prefix frontend run test:ui

lint:
	@"$(MAKE)" --no-print-directory -k lint-go lint-ts

lint-ts:
	npm --prefix frontend run lint

lint-go:
	@golangci-lint version >/dev/null 2>&1 || { echo "Installing golangci-lint..."; go install ${LINT_PKG}; }
	@echo "Found golangci-lint, running..."
	golangci-lint run
