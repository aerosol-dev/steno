// steno is the control CLI for the steno daemon.
//
// Phase 0: it only reports version and prints resolved config — enough to
// learn the CLI skeleton. Subcommands arrive as the daemon grows:
//   steno record    (invoked by the compositor hotkey bind)
//   steno meet start|stop
//   steno scope <path>
//
// Go lessons in this file: the flag package's FlagSet-per-subcommand
// pattern, exit-code conventions, and why main() stays tiny (parse args,
// dispatch, handle fatal errors — logic lives in functions you can test).
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"os/signal"
	"time"

	"steno/internal/audio"
	"steno/internal/config"
)

// version is set at build time via ldflags:
//   go build -ldflags "-X steno/main.version=$(git describe --tags)"
// (release engineering step wires this up properly later; the var must
// exist now or the linker flag has nothing to target).
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:]))
}

// run returns the process exit code instead of calling os.Exit deep in
// logic — os.Exit skips deferred functions, so keep it at the very edge.
func run(args []string) int {
	if len(args) == 0 {
		usage()
		return 2 // conventional: usage error
	}

	switch args[0] {
	case "version":
		fmt.Println(version)
		return 0

	case "config":
		fs := flag.NewFlagSet("config", flag.ContinueOnError)
		configPath := fs.String("config", "", "path to config.json (default: ~/.config/steno/config.json)")
		fs.Parse(args[1:]) //nolint:errcheck — flag.ContinueOnError already prints usage
		if err := showConfig(*configPath); err != nil {
			fmt.Fprintln(os.Stderr, "steno:", err)
			return 1
		}
		return 0

	case "capture":
		fs := flag.NewFlagSet("capture", flag.ExitOnError)
		device := fs.String("device", "", "capture target (PipeWire node; empty = default mic)")
		out := fs.String("out", "", "output .wav path (default: $XDG_RUNTIME_DIR/steno/capture.wav)")
		dur := fs.Duration("duration", 0, "auto-stop after this long (e.g. 3s); default: run until Enter")
		fs.Parse(args[1:]) //nolint:errcheck
		if err := runCapture(*device, *out, *dur); err != nil {
			fmt.Fprintln(os.Stderr, "steno:", err)
			return 1
		}
		return 0

	case "help", "-h", "--help":
		usage()
		return 0
	}

	fmt.Fprintf(os.Stderr, "steno: unknown command %q\n\n", args[0])
	usage()
	return 2
}

func showConfig(path string) error {
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(cfg)
}

// runCapture is the manual test bench for internal/audio: record, stop,
// wrap in WAV, report. It is the phase-1 skeleton of "record" — minus the
// hotkey, engine, and paste, which arrive in later steps.
func runCapture(device, out string, duration time.Duration) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	opts := audio.Options{Device: device}
	rec, err := audio.Start(ctx, opts)
	if err != nil {
		return err
	}
	fmt.Println("recording — press Enter to stop (Ctrl+C cancels)")
	if duration > 0 {
		fmt.Printf("auto-stop after %s\n", duration)
	}

	// Buffered stdin read in a goroutine: Enter anywhere in the terminal
	// stops the recording. The select waits for whichever comes first:
	// Enter, the duration timer, or Ctrl+C (ctx).
	//
	// stdin is only readable when steno runs attached to a terminal. In a
	// pipe/served context ReadBytes hits EOF instantly (that bug bit us in
	// testing: Enter fired 1.6ms in). So: duration mode skips the watcher
	// entirely; interactive mode refuses to run without a real terminal.
	enter := make(chan struct{})
	if duration == 0 {
		if fi, err := os.Stdin.Stat(); err != nil || fi.Mode()&os.ModeCharDevice == 0 {
			return errors.New("stdin is not a terminal; use -duration for unattended capture")
		}
		go func() {
			bufio.NewReader(os.Stdin).ReadBytes('\n') //nolint:errcheck
			close(enter)
		}()
	} else {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, duration)
		defer cancel()
	}
	select {
	case <-enter:
	case <-ctx.Done():
	}

	pcm, err := rec.Stop()
	if err != nil {
		return err
	}
	if out == "" {
		runtime := os.Getenv("XDG_RUNTIME_DIR")
		if runtime == "" {
			runtime = os.TempDir()
		}
		dir := filepath.Join(runtime, "steno")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		out = filepath.Join(dir, "capture.wav")
	}

	f, err := os.Create(out)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := audio.WriteWAV(f, pcm, rec.Options().SampleRate, rec.Options().Channels); err != nil {
		return err
	}

	fmt.Printf("captured %s of audio (%d bytes) → %s\n", rec.Options().Duration(len(pcm)), len(pcm), out)
	fmt.Println("play it: pw-play " + out)
	return nil
}

func usage() {
	fmt.Print(`steno — local speech-to-text (dictation + meetings)

Usage:
  steno <command> [flags]

Commands:
  version          print version
  config [-config path]          print resolved configuration
  capture [-device d] [-out f] [-duration 3s]
                   record the mic to a .wav (Enter stops; Ctrl+C cancels)

Flags are per-command: "steno config -h" for command-specific flags.
`)
}
