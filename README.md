# steno

Local speech-to-text dictation for Linux (Hyprland-first). Go, MIT.
Created to work in the auto-school ecosystem as **auto-school-recorder v2**
(meetings + Ingest v2 come in phase 2 — this README covers the phase-1
dictation flow).

**Design decisions & contracts:** [DESIGN.md](DESIGN.md) ·
**Agent/session handbook:** [AGENTS.md](AGENTS.md)

## Quickstart (this machine)

```bash
cd /mnt/dev/Repos/steno
make build      # bin/steno        (CLI + batch dictation child)
make daemon     # bin/stenod       (resident daemon — WIP, gated off)
make panel      # bin/steno-live   (live overlay — WIP, gated off)
./bin/steno hotkey --install    # writes the Super+Shift+D bind + reloads
```

Requires `third_party/toolchain/` (built whisper.cpp — see
[third_party/PIN.md](third_party/PIN.md)) and the models in
`~/.local/share/steno/models/` (whisper turbo + parakeet q8_0, both present).

## Using it

**Click into the destination window first** (the paste target is captured at
hotkey press), then:

```
Super+Shift+D    → start recording (invisible)
speak
Super+Shift+D    → stop → transcribe (parakeet, ~90ms compute) → deliver
```

Delivery (default **type**): the transcript is **typed as keystrokes** into
the focused window (virtual keyboard, `internal/uinput`) + copied to the
clipboard as backup. Config `asr.deliver: "paste"` switches to clipboard +
compositor chord (focus-sensitive — avoid while games steal focus).

The transcript is also appended to `answers.log` in the repo.

## Churning versions (after code changes)

```bash
make build daemon panel     # rebuild all three binaries into bin/
```

- The compositor bind execs `bin/steno` directly → **the next hotkey press
  automatically runs the new binary**. No install step.
- ⚠ Stale processes: any recording child or overlay still running when you
  rebuild keeps executing OLD code until it finishes. If behavior looks
  stale: `pkill -x steno; pkill -x steno-live; pkill -x stenod`
  (kills any in-flight recording too).
- If `stenod` is ever enabled (systemd unit in `deploy/`):
  `systemctl --user restart stenod` after rebuilds — daemons don't pick up
  new binaries on their own.

## Config — `~/.config/steno/config.json`

```json
{
  "hotkey": "SUPER + SHIFT + D",
  "engine": {
    "command": "/mnt/dev/Repos/steno/third_party/whisper.cpp/build/bin/parakeet-cli -m /home/lochis/.local/share/steno/models/ggml-parakeet-tdt-0.6b-v3-q8_0.bin {{.file}}"
  },
  "asr": {
    "mode": "local",
    "dictation": "parakeet",
    "deliver": "type"
  }
}
```

- `engine.command` — the dictation transcriber ({{.file}} placeholder). This
  **bridge engine is the verified-working path**: it shells out to
  `parakeet-cli` (vendored, GPU) per dictation. Empty string = in-process
  cgo engines (parakeet/whispercpp) — built, but had intermittent issues;
  see checkpoints.
- `asr.dictation` — engine used when the bridge is empty: `parakeet` |
  `whispercpp`.
- `asr.deliver` — `type` (uinput keystrokes) | `paste` (clipboard + chord).
- `asr.overlay` — hotkey spawns the Wails live-preview overlay (**WIP** —
  had a focus/paste bug; fix written, gated off, see checkpoints).
- `daemon` — resident warm-model daemon (**WIP** — produced empty
  transcripts; gated off, see checkpoints).
- API keys are never stored here (keyring/env, resolved at use time).

## Troubleshooting

| Symptom | Check |
| --- | --- |
| "could not focus target in time" | something stole focus (game running? click the destination again and retry) |
| "nothing heard" | mic captured silence — speak after the FIRST press, check default source (`pactl get-default-source`) |
| stale behavior after rebuild | stale processes: `pkill -x steno; pkill -x steno-live; pkill -x stenod` |
| transcript lost | `answers.log` + clipboard always hold the last one |

Source of truth for every child run: `/run/user/1000/steno/record.log`
(engine logs, errors, delivered transcripts).

## Checkpoints (git tags)

- `checkpoint/live-overlay-wip` — Wails live-preview overlay + focus-return
  fix (paste delivery had a focus war; root cause documented in the tag).
- `checkpoint/daemon-wip` — resident daemon (empty transcripts in session
  context — root cause not yet found).

## For agents / contributors

Read [AGENTS.md](AGENTS.md) before touching code: cgo quarantine rules,
the verify-after-build discipline, and reusable findings from debugging
this stack (hyprctl quirks, ABI encoding, kernel input events).

## Dev loop (rebuild guarantees)

```bash
make dev          # terminal watcher: rebuilds all binaries ~1s after any .go save
make hooks        # one-time: pre-commit hook (vet + tests on every commit)
```

Full build-flow reference (targets, version stamping, churn checklist,
troubleshooting): [docs/dev-loop.md](docs/dev-loop.md).

- The watcher means you never test stale binaries — save, wait for the
  "rebuilding" line, test. Install `entr` (`sudo pacman -S entr`) and the
  watcher upgrades to instant rebuilds automatically.
- Every recording child stamps its version into `record.log`, and
  `./bin/steno version` prints the build stamp — "which binary produced
  this" is always one command away.
- Pre-commit runs vet + tests only (fast). Rebuilds live in `make dev`,
  not in hooks. Release packaging (goreleaser + CI) comes with phase 2.
