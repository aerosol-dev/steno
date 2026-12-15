# Go local-speech project — standards cheat-sheet (2026)

Distilled from: goodroot/hyprwhspr, better-slop/hyprwhspr-rs,
mutablelogic/go-whisper, k2-fsa/sherpa-onnx-go, speaches-ai/speaches.
These conventions are adopted by steno unless DESIGN.md says otherwise.

## 1. Layout

- No `pkg/` for app code. Root package holds **interfaces only**
  (go-whisper: Engine/Task). `engine/<name>/` per engine
  (engine.go, opts.go, catalog.go, models.json); `engine/internal/` for
  engine-shared code; `schema/` wire types; one binary = server+client
  (`cmd/gowhisper`).
- `pkg/` justified only for published cross-module libs.
- **`sys/<lib>/` is the only cgo home** (go-whisper `sys/whisper`,
  `sys/parakeet`, `sys/ggml`); `third_party/` submodules pin C deps.
- `test/` = shared fakes (go-whisper README).
- AGENTS.md maps modules + cross-file contracts (hyprwhspr AGENTS.md).

## 2. Config

- Single JSON config + shipped JSON Schema (draft 2020-12) with per-key
  defaults/descriptions and `$schema` for IDE autocomplete
  (hyprwhspr `share/config.schema.json`); **sync test keeps code↔schema
  in lockstep** (`tests/test_config_schema_sync.py`); or generate schema
  from structs (hyprwhspr-rs `src/bin/generate-schema.rs`).
- XDG: models in `$XDG_DATA_HOME/<name>`; runtime artifacts in
  `$XDG_RUNTIME_DIR/<name>/`; secrets via OS credential manager/keyring.
- Env only as override: nested `__` delimiter (speaches config).

## 3. Logging

- systemd **user** service; log to stderr, journald captures
  (`journalctl --user -u <name>.service`).
- Go: `slog` + `--debug` flag; dedicated logging module; no emojis in logs.

## 4. Release

- Tag-triggered CI → build → distro smoke matrix → idempotent draft release
  (hyprwhspr `release-application.yml`).
- Version via ldflags `-X <pkg>.GitTag=$(git describe …)`, `-s -w`; typed
  errors → exit codes.
- Conventional Commits + automated changelog (git-cliff/goreleaser).
  Published artifacts immutable. AUR `<name>` + `-git`; Nix flake optional;
  tarball + SHA256SUMS otherwise. Self-update subcommands pattern:
  `update`, `install status|repair`.

## 5. cgo isolation

- All cgo in `sys/<lib>/`; engines call only bindings.
- Pure client build: `CGO_ENABLED=0 go build -tags client`.
- pkg-config + `-Wl,-rpath,$PREFIX/lib`; GPU backend (CUDA/Vulkan/CPU)
  chosen at **runtime**, not per-binary.
- sherpa-onnx-go: per-OS `//go:build` facade files re-exporting per-platform
  modules via type aliases — **the cross-platform pattern steno adopts for
  audio/paste/hotkey too**.
- Explicit `New*/Delete*` handle pairs; C owns buffers.

## 6. API / events

- OpenAI-compatible routes as the default surface
  (`/v1/audio/transcriptions|translations|speech`, `/v1/models`,
  `/v1/chat/completions`, `/v1/realtime` WS + WebRTC — speaches).
- Live events: **WebSocket** for bidirectional realtime (audio in, JSON out);
  **SSE** for one-way streaming (steno's transcript feed is one-way → SSE).
  gRPC never for UI events.
- Serve OpenAPI + typed handlers + separate typed client package
  (go-whisper `inference/httphandler/`, `httpclient/`).
- Job model: task states/cancel/retention; model TTL/idle unload.

## 7. Testing

- Fake engine behind the interface (go-whisper `test/` fakes).
- Golden fixtures: committed audio + expected text (hyprwhspr-rs
  `tests/fixtures/golden-script*.txt`).
- Tests never touch user config/systemd/network (hyprwhspr AGENTS.md).
- Schema-sync regression test.

## 8. Licenses

- MIT for apps (hyprwhspr, hyprwhspr-rs, speaches).
- Apache-2.0 when distributing a library linking C engines, with attribution
  for whisper.cpp/llama.cpp (MIT) and FFmpeg (LGPL 2.1) — go-whisper's
  pattern. steno the app: MIT; revisit if `sys/` becomes a published lib.
