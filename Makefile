# steno build - `make` is the entry for everything (cgo env, versions, watchers).
#
# Dev loop: `make dev` in a terminal → rebuilds all binaries ~1s after any
# .go save. The compositor bind execs bin/steno fresh each press, so rebuilds
# are live immediately. Uses a portable polling watcher; install `entr` and
# it upgrades to instant rebuilds automatically.

TOOLCHAIN := $(CURDIR)/third_party/toolchain
# Packaging overrides (Flatpak/AppImage): point CGO_INC/CGO_LIB at the
# bundled headers/libs and RPATH at the runtime path (/app/lib or
# $$ORIGIN/../lib). Dev defaults stay the vendored toolchain.
CGO_INC ?= $(TOOLCHAIN)/include
CGO_LIB ?= $(TOOLCHAIN)/lib
RPATH ?= $(CGO_LIB)
WAILS_TAGS ?= desktop,production,webkit2_41
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
BUILDTIME := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS_VERSION := -X main.version=$(VERSION) -X main.buildTime=$(BUILDTIME)

export CGO_CFLAGS := -I$(CGO_INC)
export CGO_LDFLAGS := -L$(CGO_LIB) -lwhisper -lparakeet -Wl,-rpath,$(RPATH)
export GOFLAGS :=
export CGO_ENABLED := 1
export LD_LIBRARY_PATH := $(CGO_LIB)$(if $(LD_LIBRARY_PATH),:$(LD_LIBRARY_PATH))

.PHONY: build daemon panel dashboard test vet lint dev hooks all

build:
	go build -ldflags "$(LDFLAGS_VERSION)" -o bin/steno ./cmd/steno
	go build -ldflags "$(LDFLAGS_VERSION)" -o bin/steno-asr-worker ./cmd/steno-asr-worker

daemon:
	go build -ldflags "$(LDFLAGS_VERSION)" -o bin/stenod ./cmd/stenod

panel:
	cd panel && CGO_CFLAGS="-I$(CGO_INC)" CGO_LDFLAGS="-L$(CGO_LIB) -lwhisper -lparakeet -Wl,-rpath,$(RPATH)" go build -tags "$(WAILS_TAGS)" -ldflags "-X main.version=$(VERSION)" -o ../bin/steno-live .

dashboard:
	cd panel && CGO_CFLAGS="-I$(CGO_INC)" CGO_LDFLAGS="-L$(CGO_LIB) -lwhisper -lparakeet -Wl,-rpath,$(RPATH)" go build -tags "$(WAILS_TAGS)" -ldflags "-X main.version=$(VERSION)" -o ../bin/steno-dashboard ./dashboard

test:
	go test ./...

vet:
	go vet ./...

# golangci-lint on the root module and the panel module (Wails tags).
lint:
	golangci-lint run ./...
	cd panel && golangci-lint run --build-tags "$(WAILS_TAGS)" ./...

# Watch for .go changes and rebuild all binaries automatically.
# Entr (if installed) gives instant rebuilds; otherwise a 1s poll.
dev:
ifeq ($(shell command -v entr 2>/dev/null),)
	@echo "dev watcher: polling (install entr for instant rebuilds)"
	@touch .devstamp
	@while true; do \
		if find cmd internal engine sys live audio paste uinput steno.go go.mod -name '*.go' -newer .devstamp 2>/dev/null | grep -q .; then \
			touch .devstamp; \
			echo "── change detected, rebuilding $(date +%H:%M:%S)"; \
			$(MAKE) --no-print-directory build daemon panel dashboard || echo "BUILD FAILED"; \
		fi; \
		sleep 1; \
	done
else
	@echo "dev watcher: entr"
	@ls cmd/steno/*.go cmd/stenod/*.go internal/*/*.go engine/*/*.go sys/*/*.go live/*.go uinput/*.go steno.go go.mod | entr -c sh -c '$(MAKE) --no-print-directory build daemon panel dashboard'
endif

# Install git hooks via prek (pre-commit config: golangci-lint + go test -
# commit-time checks only; rebuilds belong to `make dev`, not hooks).
hooks:
	-git config --unset-all core.hooksPath
	prek install
	@echo "hooks installed via prek (golangci-lint + go test)"
