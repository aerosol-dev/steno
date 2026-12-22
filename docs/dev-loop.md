# Dev loop & build flow

How steno gets built, versioned, and kept fresh on this machine. Linked
from [README](../README.md#dev-loop-rebuild-guarantees).

## The rule

**You never test stale binaries.** `make dev` (one terminal, leave running)
rebuilds all binaries ~1 s after any `.go` save. The compositor hotkey
execs `bin/steno` fresh on every press, so rebuilds are live immediately.

## Targets

| Target | Produces | Notes |
| --- | --- | --- |
| `make build` | `bin/steno` + `bin/steno-asr-worker` | CLI + ASR worker |
| `make panel` | `bin/steno-live` | standalone GTK layer-shell dictation bar (warmed by the app) |
| `make dashboard` | `bin/steno-dashboard` + `bin/steno-meetbar` | the steno app and compact meeting bar |
| `make vet` / `make test` | - | checks; run inside the cgo env |
| `make dev` | - | watcher: rebuilds build+panel+dashboard on save |
| `make lint` | - | golangci-lint on root + panel modules |
| `make hooks` | - | installs prek hooks (golangci-lint + tests per commit) |

`entr` upgrades `make dev` to instant rebuilds: `sudo pacman -S entr`
(auto-detected - the polling watcher is the fallback and works everywhere).

## Version stamping

Every binary embeds `git describe --tags --always --dirty` + UTC build time
(via ldflags). Verify what you're running:

```bash
./bin/steno version        # → steno v0.9.1-beta.1 (built …)
```

The resident bar logs session stages to `/run/user/1000/steno/live.log`
(or the Flatpak runtime path) - `./bin/steno version` identifies the binary.

## Release versioning

Versions follow `0.MINOR.PATCH-beta.N` while steno is in beta.

- **Minor** (`0.7.0-beta.1`): a feature milestone, meaning a planned batch of
  new user-facing capability or a platform milestone. This release line
  bumped from `0.5.0` to `0.6.0` for the native GTK dictation bar, Dictation
  History, meeting summaries and Linux portability groundwork.
- **Patch** (`0.6.1-beta.1`): bug fixes, crash fixes, regressions, small UI
  polish, performance fixes or dependency safety updates that do not add a
  new feature. Batch several small fixes into one patch release instead of
  cutting a release for every fix.
- **Beta number** (`-beta.N`): increments only when re-cutting the same
  version, for example a corrected packaging bundle or metadata refresh.
  Reset it to `beta.1` when the minor or patch changes.
- **No release**: docs-only changes, tests, CI, refactors with no user-visible
  effect and work folded into the next feature milestone.
- **Major** (`1.0.0`): reserve for the first stable release once the core
  Linux/Hyprland experience is feature complete and verified. Pre-1.0
  breaking changes ride the next minor.

## Churn checklist (after code changes)

1. `make dev` is running (or run the three build targets manually).
2. **Kill stale processes** - in-flight children keep running old code:
   ```bash
   pkill -x steno steno-live
   ```
3. Config changes (`~/.config/steno/config.json`) are read fresh at every
   child spawn and every toggle press - no rebuild needed for config.
4. Test and inspect `/run/user/1000/steno/live.log` for delivery and
   cleanup outcomes.

## Pre-commit hook

`make hooks` once per clone (runs `prek install`; hooks live in
`.pre-commit-config.yaml`: `make lint` runs golangci-lint on the root and
panel modules, `make test` runs go test. Run them by hand with
`prek run --all-files`. Requires `prek` and `golangci-lint` on PATH).
The hook runs `go vet ./...` + `go test` on commit - fast checks only.
Rebuilds deliberately do NOT live in hooks: you test between commits, and
commit-time rebuilds would not touch the binaries you already tested.

Release-time builds (goreleaser, CI matrix, packaging) are a phase-2 item,
they encode the same deps as [third_party/PIN.md](../third_party/PIN.md).
