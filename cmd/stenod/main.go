// stenod is the steno resident daemon: loads the dictation engine once at
// startup (model warm forever), then serves the control socket.
//
// Run as a systemd USER service (see deploy/stenod.service): logs go to
// stderr → journald. If the engine fails to load at boot, the daemon stays
// up and reports the error via status/commands - dictation attempts fail
// loudly rather than the daemon dying silently.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"

	"steno/config"
	"steno/internal/daemon"
	"steno/internal/engines"
)

func main() {
	debug := flag.Bool("debug", false, "verbose logging")
	flag.Parse()

	cfg, err := config.Load("")
	if err != nil {
		fatal(err)
	}
	level := slog.LevelInfo
	if *debug || cfg.Debug {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))

	eng, err := engines.Build(cfg, cfg.Asr.Dictation)
	if err != nil {
		fatal(err)
	}
	// Warm the model NOW - this is the daemon's entire reason to exist.
	if _, err := eng.Load(mustWarmCtx()); err != nil {
		slog.Error("engine load failed; dictation will error until restart", "err", err)
	}

	d := daemon.New(eng)
	slog.Info("stenod up", "engine", eng.Name(), "recording", d.Recording())

	// Serve only returns on error (it loops accepting connections).
	fatal(d.Serve(daemon.SocketPath()))
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "stenod:", err)
	os.Exit(1)
}

// mustWarmCtx is a plain background context with a generous load budget.
func mustWarmCtx() context.Context {
	return context.Background()
}
