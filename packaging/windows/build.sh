#!/usr/bin/env bash
# Build the Windows engine DLLs (CPU + Vulkan) and all steno executables.
# Run from MSYS2 UCRT64 on Windows with Go, CMake, Ninja and GCC on PATH.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

ENGINE_BUILD="$ROOT/build/windows-engine"
ENGINE_DIST="$ROOT/dist/windows/engine"
if [ "${STENO_USE_CACHED_ENGINE:-false}" = "true" ] && [ -f "$ENGINE_DIST/.engine-cache-ok" ]; then
  rm -rf "$ROOT/bin"
  mkdir -p "$ROOT/bin"
  echo "using cached Windows engine DLLs"
else
  rm -rf "$ENGINE_BUILD" "$ENGINE_DIST" "$ROOT/bin"
  mkdir -p "$ENGINE_DIST/include" "$ENGINE_DIST/lib" "$ENGINE_DIST/bin" "$ROOT/bin"

  cmake -S third_party/whisper.cpp -B "$ENGINE_BUILD" -G Ninja \
    -DCMAKE_BUILD_TYPE=Release \
    -DBUILD_SHARED_LIBS=ON \
    -DGGML_NATIVE=OFF \
    -DGGML_VULKAN=ON \
    -DWHISPER_BUILD_TESTS=OFF \
    -DWHISPER_BUILD_EXAMPLES=OFF
  cmake --build "$ENGINE_BUILD" --config Release -j"$(nproc)"

  cp third_party/whisper.cpp/include/*.h "$ENGINE_DIST/include/"
  cp third_party/whisper.cpp/ggml/include/*.h "$ENGINE_DIST/include/"
  find "$ENGINE_BUILD" -name '*.dll.a' -exec cp -f {} "$ENGINE_DIST/lib/" \;
  find "$ENGINE_BUILD" -name '*.dll' -exec cp -f {} "$ENGINE_DIST/bin/" \;

  MINGW_BIN="${MINGW_PREFIX:-/ucrt64}/bin"
  for dll in libgcc_s_seh-1.dll libstdc++-6.dll libwinpthread-1.dll libgomp-1.dll vulkan-1.dll; do
    if [ -f "$MINGW_BIN/$dll" ]; then
      cp -f "$MINGW_BIN/$dll" "$ENGINE_DIST/bin/"
    fi
  done

  # transcribe.cpp powers GGUF Parakeet (streaming Unified English and v3).
  # Build its static archives, then bundle them into one uniquely named DLL
  # so the bundled ggml symbols never collide with whisper.cpp's DLLs.
  TRANSCRIBE_BUILD="$ROOT/build/windows-transcribe"
  TRANSCRIBE_PREFIX="$ENGINE_BUILD/transcribe"
  rm -rf "$TRANSCRIBE_BUILD" "$TRANSCRIBE_PREFIX"
  cmake -S third_party/transcribe.cpp -B "$TRANSCRIBE_BUILD" -G Ninja \
    -DCMAKE_BUILD_TYPE=Release \
    -DCMAKE_POSITION_INDEPENDENT_CODE=ON \
    -DTRANSCRIBE_BUILD_SHARED=OFF \
    -DTRANSCRIBE_VULKAN=ON \
    -DTRANSCRIBE_USE_SYSTEM_BLAS=OFF \
    -DTRANSCRIBE_X86_CONSERVATIVE=ON \
    -DGGML_NATIVE=OFF \
    -DTRANSCRIBE_BUILD_TESTS=OFF \
    -DTRANSCRIBE_BUILD_EXAMPLES=OFF \
    -DTRANSCRIBE_BUILD_TOOLS=OFF \
    -DCMAKE_INSTALL_PREFIX="$TRANSCRIBE_PREFIX"
  cmake --build "$TRANSCRIBE_BUILD" --config Release -j"$(nproc)"
  cmake --install "$TRANSCRIBE_BUILD" >/dev/null
  # ggml's install rules omit the static archives on some generators; copy
  # them from the build tree explicitly before linking the bundled DLL.
  mkdir -p "$TRANSCRIBE_PREFIX/lib"
  # ggml on Windows drops the lib prefix (ggml.a, ggml-cpu.a, ...), while
  # transcribe keeps libtranscribe.a. Normalize all archives to lib*.a so
  # the link line below is identical on Unix and UCRT64.
  for base in transcribe ggml ggml-cpu ggml-vulkan ggml-base; do
    found="$(find "$TRANSCRIBE_BUILD" \( -name "lib$base.a" -o -name "$base.a" \) -print -quit)"
    if [ -z "$found" ]; then
      echo "missing transcribe archive: $base.a" >&2
      exit 1
    fi
    cp -f "$found" "$TRANSCRIBE_PREFIX/lib/lib$base.a"
  done

  cp "$TRANSCRIBE_PREFIX/include/transcribe.h" "$ENGINE_DIST/include/"
  cp -r "$TRANSCRIBE_PREFIX/include/transcribe" "$ENGINE_DIST/include/"
  g++ -shared -o "$ENGINE_DIST/bin/steno-transcribe.dll" \
    -Wl,--whole-archive \
    "$TRANSCRIBE_PREFIX/lib/libtranscribe.a" \
    "$TRANSCRIBE_PREFIX/lib/libggml.a" \
    "$TRANSCRIBE_PREFIX/lib/libggml-cpu.a" \
    "$TRANSCRIBE_PREFIX/lib/libggml-vulkan.a" \
    "$TRANSCRIBE_PREFIX/lib/libggml-base.a" \
    -Wl,--no-whole-archive \
    -Wl,"$ROOT/packaging/windows/steno-transcribe.def" \
    -Wl,--out-implib,"$ENGINE_DIST/lib/libsteno-transcribe.dll.a" \
    -L"$MINGW_BIN" -lvulkan-1 -ladvapi32 -lws2_32 -lpthread -lm
  touch "$ENGINE_DIST/.engine-cache-ok"
fi

# Embed the steno icon (IDs 1 and 3; Wails uses resource ID 3) and the
# Windows application manifest (PerMonitorV2, supported OS, long paths).
for dir in cmd/steno cmd/steno-asr-worker panel/dashboard panel/meetbar panel/winbar; do
  windres -I "$ROOT/packaging/windows" -O coff \
    -i "$ROOT/packaging/windows/steno.rc" \
    -o "$ROOT/$dir/rsrc_windows_amd64.syso"
done

source "$ROOT/packaging/windows/env.sh"
VERSION="$(git describe --tags --always --dirty 2>/dev/null || echo dev)"
BUILDTIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
LDFLAGS="-X main.version=$VERSION -X main.buildTime=$BUILDTIME"

go build -ldflags "$LDFLAGS" -o bin/steno.exe ./cmd/steno
go build -ldflags "$LDFLAGS" -o bin/steno-asr-worker.exe ./cmd/steno-asr-worker

(
  cd panel
  go build -tags "desktop,production" -ldflags "-H windowsgui $LDFLAGS" -o ../bin/steno-dashboard.exe ./dashboard
  go build -tags "desktop,production" -ldflags "-H windowsgui $LDFLAGS" -o ../bin/steno-meetbar.exe ./meetbar
  go build -tags "desktop,production" -ldflags "-H windowsgui $LDFLAGS" -o ../bin/steno-live.exe ./winbar
)

cp -f "$ENGINE_DIST/bin/"*.dll "$ROOT/bin/"
ls -lh "$ENGINE_DIST/lib" "$ENGINE_DIST/bin" "$ROOT/bin"
