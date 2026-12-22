# Vendored dependencies

## transcribe.cpp (Parakeet GGUF engine)

Pinned: **0.4.1** (`5700f127e38dd53c4735ea23ef743b4b538eacd4`, git submodule
`third_party/transcribe.cpp`). MIT. Upstream:
https://github.com/anomalyco/transcribe.cpp

Builds Parakeet Unified English (streaming) and Parakeet v3 (multilingual),
plus the shared C API for the model catalog and future vocabulary biasing.
The engine adapter is `sys/transcribe` (`transcribe.h`, `transcribe/*.h`,
and `libsteno-transcribe.so` or `steno-transcribe.dll`).

### Rebuild bundled `libsteno-transcribe.so`

```bash
cmake -S third_party/transcribe.cpp -B build/transcribe \
      -G Ninja -DCMAKE_BUILD_TYPE=Release \
      -DCMAKE_POSITION_INDEPENDENT_CODE=ON \
      -DTRANSCRIBE_BUILD_SHARED=OFF \
      -DTRANSCRIBE_VULKAN=ON \
      -DTRANSCRIBE_USE_SYSTEM_BLAS=OFF \
      -DTRANSCRIBE_X86_CONSERVATIVE=ON \
      -DGGML_NATIVE=OFF \
      -DTRANSCRIBE_BUILD_TESTS=OFF \
      -DTRANSCRIBE_BUILD_EXAMPLES=OFF \
      -DTRANSCRIBE_BUILD_TOOLS=OFF \
      -DCMAKE_INSTALL_PREFIX=build/transcribe-install
cmake --build build/transcribe -j$(nproc)
cmake --install build/transcribe
```

Link one DSO with hidden internal ggml symbols (the version script exports
only `transcribe_*`):

```bash
g++ -shared -o third_party/toolchain/lib/libsteno-transcribe.so \
  -Wl,--whole-archive \
  build/transcribe-install/lib/libtranscribe.a \
  build/transcribe-install/lib/libggml.a \
  build/transcribe-install/lib/libggml-cpu.a \
  build/transcribe-install/lib/libggml-vulkan.a \
  build/transcribe-install/lib/libggml-base.a \
  -Wl,--no-whole-archive \
  -Wl,--version-script=packaging/transcribe/libsteno-transcribe.map \
  -Wl,-soname,libsteno-transcribe.so \
  -lvulkan -lpthread -ldl -lm
```

Copy `transcribe.h`, `transcribe/`, and `transcribe.abihash` into
`third_party/toolchain/include/`. The bundled library is self-contained apart
from the Vulkan loader and the standard C/C++ runtime. CPU decoding uses the
portable scalar path because BLAS is disabled for cross-distro packaging.

Windows builds the same static archives under UCRT64 and links
`steno-transcribe.dll` with `packaging/windows/steno-transcribe.def`
(see `packaging/windows/build.sh`). Flatpak builds the transcribe-cpp module
and performs the same bundle command before `make` (see
`packaging/flatpak/dev.aerosol.Steno.yml`).

Build requirements: `cmake`, `ninja`, C/C++ compiler, Vulkan headers,
`spirv-headers`, `shaderc` (glslc). Runtime: Vulkan loader and GPU driver,
with automatic CPU fallback.

## whisper.cpp (legacy Parakeet `.bin` and whispercpp)

Pinned: **v1.9.5** (git submodule, shallow, branch v1.9.5).
Upstream: https://github.com/ggml-org/whisper.cpp

Build dir `build/` is gitignored (rebuild via the cmake lines below).
GPU acceleration: **Vulkan** backend - works on NVIDIA (4080 SUPER), AMD, and
Intel GPUs from one binary.

```bash
cmake -S third_party/whisper.cpp -B third_party/whisper.cpp/build \
      -DGGML_VULKAN=ON -DWHISPER_BUILD_TESTS=OFF \
      -DWHISPER_BUILD_EXAMPLES=OFF -DBUILD_SHARED_LIBS=OFF
cmake --build third_party/whisper.cpp/build --config Release -j$(nproc)
```

Outputs `libwhisper.a`, `libparakeet.a`, and ggml archives. The vendored
toolchain libraries in `third_party/toolchain/lib` are linked by the Makefile.

### Legacy Parakeet models

v1.9.5 Parakeet reads the old GGML `.bin` format
(https://huggingface.co/ggml-org/parakeet-GGUF). Existing installations keep
using `ggml-parakeet-tdt-0.6b-v3-q8_0.bin` through `sys/parakeet` as the auto
fallback when the catalog GGUF is not downloaded yet. New models are GGUF and
run through transcribe.cpp.

## Models

Downloaded to the per-OS data dir `models/` folder
(`$XDG_DATA_HOME/steno/models/` on Linux, `%LocalAppData%\steno\models` on
Windows). The built-in catalog in `model/model.go` currently pins:

- Parakeet Unified English 0.6B Q8_0 (`731 MB`, streaming, English): default
  for English when `asr.model` is `auto`.
- Parakeet v3 0.6B Q8_0 (`740 MB`, 25 languages, batch): default for other
  languages when `asr.model` is `auto`.

Both come from `https://huggingface.co/handy-computer/*-gguf` and are verified
by SHA-256 on download. `whisper large-v3-turbo` remains the optional
`whispercpp` model.
