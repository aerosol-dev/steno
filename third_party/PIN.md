# whisper.cpp — vendored dependency

Pinned: **v1.9.5** (git submodule, shallow, branch v1.9.5).
Upstream: https://github.com/ggml-org/whisper.cpp

Build dir `build/` is gitignored (rebuild via the cmake lines below).
GPU acceleration: **Vulkan** backend — works on NVIDIA (4080 SUPER), AMD, and
Intel GPUs from one binary. CUDA would need the `cuda` toolkit installed;
not used.

## Reconfigure + build

```bash
cmake -S third_party/whisper.cpp -B third_party/whisper.cpp/build \
      -DGGML_VULKAN=ON -DWHISPER_BUILD_TESTS=OFF \
      -DWHISPER_BUILD_EXAMPLES=OFF -DBUILD_SHARED_LIBS=OFF
cmake --build third_party/whisper.cpp/build --config Release -j$(nproc)
```

Outputs (static, linked into stenod by sys/whispercpp):
`build/src/libwhisper.a`, `build/src/libparakeet.a`,
`build/ggml/src/libggml{,-base,-cpu,-vulkan}.a`

## Build-time requirements (source builders only)

| Package (Arch) | Why |
| --- | --- |
| `base-devel` (gcc, make) | C/C++ compiler |
| `cmake` | build system |
| `vulkan-headers` | Vulkan API headers |
| `spirv-headers` | SPIR-V registry headers (ggml-vulkan shaders) |
| `shaderc` | `glslc` — compiles compute shaders at build time |

Without the Vulkan trio (`vulkan-headers`, `spirv-headers`, `shaderc`),
configure with `-DGGML_VULKAN=OFF` — CPU-only build, works everywhere.

## Runtime requirements (end users of built binaries)

| Package (Arch) | Why |
| --- | --- |
| `vulkan-icd-loader` (+ GPU driver with Vulkan ICD) | loads the Vulkan backend |

Present on any machine with working GPU drivers. CPU-only builds need none of
this.

## Models

Downloaded to `$XDG_DATA_HOME/steno/models/` (~/.local/share/steno/models/),
NOT packaged. Current: `ggml-large-v3-turbo-q5_0.bin` (~574 MB) from
https://huggingface.co/ggerganov/whisper.cpp.

## Parakeet models (dictation engine)

Upstream v1.9.5 ships Parakeet: `libparakeet.so` + `parakeet-cli`. Models
(NOT vendored, user-downloaded): https://huggingface.co/ggml-org/parakeet-GGUF
— `.bin` GGML format (q8_0 v3 = 637 MB; ~34x realtime on the 4080).

⚠ hyprwhspr's old `tdt-0.6b-v3-q8_0.gguf` is GGUF-format — **bad magic**
for upstream's GGML loader; not reusable. Download the `.bin` instead.
Bridge engine command (until sys/parakeet cgo lands):
`parakeet-cli -m <model.bin> {{.file}}`

## Note on upstream Parakeet

v1.9.5 ships native Parakeet (`libparakeet.a`, `parakeet-cli`) but the
official Go bindings (bindings/go) do not expose it yet. When they do — or if
we write our own binding — the preserved Parakeet model
(`~/.local/share/hyprwhspr/parakeet-cpp/models/tdt-0.6b-v3-q8_0.gguf`) can
become a fast alternative engine. Tracked as a future option, not built now.
