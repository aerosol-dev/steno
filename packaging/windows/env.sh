#!/usr/bin/env bash
# Source this from MSYS2 UCRT64 to compile Windows cgo binaries against
# the engine DLLs built by build.sh.
set -euo pipefail
ROOT="${ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)}"
export CGO_ENABLED=1
export CC="${CC:-gcc}"
export CXX="${CXX:-g++}"
export CGO_CFLAGS="-I$ROOT/dist/windows/engine/include"
export CGO_LDFLAGS="-L$ROOT/dist/windows/engine/lib -L$ROOT/dist/windows/engine/bin -lsteno-transcribe -lparakeet -lwhisper -lggml -lggml-base -lggml-cpu"
export PATH="$ROOT/dist/windows/engine/bin:$PATH"
