# steno build — the Makefile exists because the whisper.cpp bindings take
# their cgo flags from the ENVIRONMENT (no #cgo directives of their own).
# Plain `go build` fails at link time ("undefined: whisper_init_from_file_with_params")
# — that failure IS the lesson: cgo builds need the C library on the link line.
#
# Static link order matters with GNU ld: dependents before dependencies
# (whisper needs ggml; ggml-base/cpu/vulkan need the Vulkan loader...).

TOOLCHAIN := $(CURDIR)/third_party/toolchain

export CGO_CFLAGS := -I$(TOOLCHAIN)/include
export CGO_LDFLAGS := -L$(TOOLCHAIN)/lib -lwhisper -lparakeet -Wl,-rpath,$(TOOLCHAIN)/lib

.PHONY: build panel test vet
build:
	go build -o bin/steno ./cmd/steno

# live overlay binary — the toggle expects it next to the steno binary
panel:
	cd panel && CGO_CFLAGS="-I$(TOOLCHAIN)/include" CGO_LDFLAGS="-L$(TOOLCHAIN)/lib -lwhisper -lparakeet -Wl,-rpath,$(TOOLCHAIN)/lib" go build -tags "desktop,production,webkit2_41" -o ../bin/steno-live .

test:
	go test ./...

vet:
	go vet ./...

run:
	go run ./cmd/steno

daemon:
	go build -o bin/stenod ./cmd/stenod

panel-daemon: build panel daemon
