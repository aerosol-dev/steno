# Dev loop & build flow

How steno gets built, versioned, and kept fresh on this machine. Linked
from [README](../README.md#dev-loop-rebuild-guarantees).

## The rule

**You never test stale binaries.** `make dev` (one terminal, leave running)
rebuilds all four binaries ~1 s after any `.go` save. The compositor hotkey
execs `bin/steno` fresh on every press, so rebuilds are live immediately.

## Targets

| Target | Produces | Notes |
| --- | --- | --- |
| `make build` | `bin/steno` | CLI + hotkey batch dictation child |
| `make daemon` | `bin/stenod` | resident daemon (gated: config `daemon=true`) |
| `make panel` | `bin/steno-live` | resident dictation bar (warmed by the app) |
| `make dashboard` | `bin/steno-dashboard` + `bin/steno-meetbar` | the steno app and compact meeting bar |
| `make vet` / `make test` | - | checks; run inside the cgo env |
| `make dev` | - | watcher: rebuilds build+daemon+panel+dashboard on save |
| `make lint` | - | golangci-lint on root + panel modules |
| `make hooks` | - | installs prek hooks (golangci-lint + tests per commit) |

`entr` upgrades `make dev` to instant rebuilds: `sudo pacman -S entr`
(auto-detected - the polling watcher is the fallback and works everywhere).

## Version stamping

Every binary embeds `git describe --tags --always --dirty` + UTC build time
(via ldflags). Verify what you're running:

```bash
./bin/steno version        # → steno checkpoint/phase1-stable-2-gdb3b6a1-dirty (built …)
```

Every recording child also logs its version into
`/run/user/1000/steno/record.log` at start - "which binary produced this
transcript" is always answerable from the log.

## Churn checklist (after code changes)

1. `make dev` is running (or run the three build targets manually).
2. **Kill stale processes** - in-flight children keep running old code:
   ```bash
   pkill -x steno steno-live stenod
   ```
3. Config changes (`~/.config/steno/config.json`) are read fresh at every
   child spawn and every toggle press - no rebuild needed for config.
4. Test. Every child run appends its version + outcome to
   `/run/user/1000/steno/record.log`.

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
