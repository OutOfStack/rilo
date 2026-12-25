HOST_OS := $(shell go env GOHOSTOS)
PLATFORM := $(subst darwin,macos,$(HOST_OS))
EXE := $(if $(filter windows,$(HOST_OS)),.exe)
WAILS ?= $(firstword $(wildcard build/tools/wails$(EXE)) wails)

.PHONY: build launch run dev build-windows build-macos launch-windows launch-macos run-windows run-macos

build: build-$(PLATFORM)
launch: launch-$(PLATFORM)
run: run-$(PLATFORM)

dev:
	$(WAILS) dev

# Wails packages the native webview and guide on the target OS.
build-windows build-macos:
	$(if $(filter build-$(PLATFORM),$@),,$(error Run $@ on $(patsubst build-%,%,$@)))
	$(WAILS) build

run-windows: build-windows
run-macos: build-macos

launch-windows run-windows:
	$(if $(filter windows,$(PLATFORM)),,$(error Run $@ on Windows))
	./build/bin/Rilo.exe

launch-macos run-macos:
	$(if $(filter macos,$(PLATFORM)),,$(error Run $@ on macOS))
	open build/bin/Rilo.app
