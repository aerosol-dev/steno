// steno is the control CLI for the steno daemon.
//
// Phase 0: it only reports version and prints resolved config — enough to
// learn the CLI skeleton. Subcommands arrive as the daemon grows:
//
//	steno record    (invoked by the compositor hotkey bind)
//	steno meet start|stop
//	steno scope <path>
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
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"steno"
	"steno/audio"
	"steno/daemonclient"
	"steno/internal/config"
	"steno/internal/engines"
	"steno/internal/hotkey"
	"steno/internal/record"
	"steno/live"
	"steno/livecontrol"
	"steno/paste"
	"steno/uinput"
)

// version is set at build time via ldflags:
//
//	go build -ldflags "-X steno/main.version=$(git describe --tags)"
//
// (release engineering step wires this up properly later; the var must
// exist now or the linker flag has nothing to target).
var (
	version   = "dev"
	buildTime = "unknown"
)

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
		fmt.Printf("steno %s (built %s)\n", version, buildTime)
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

	case "say":
		fs := flag.NewFlagSet("say", flag.ExitOnError)
		device := fs.String("device", "", "capture target (empty = default mic)")
		dur := fs.Duration("duration", 0, "auto-stop after this long (e.g. 5s); default: run until Enter")
		copyFlag := fs.Bool("copy", true, "copy the transcript to the clipboard")
		fs.Parse(args[1:]) //nolint:errcheck
		if err := runSay(*device, *dur, *copyFlag); err != nil {
			fmt.Fprintln(os.Stderr, "steno:", err)
			return 1
		}
		return 0

	case "record":
		fs := flag.NewFlagSet("record", flag.ExitOnError)
		device := fs.String("device", "", "capture target (empty = default mic)")
		child := fs.Bool("child", false, "internal: run as the detached recording child")
		fs.Parse(args[1:]) //nolint:errcheck
		if *child {
			return runRecordChild(*device)
		}
		return runRecordToggle(*device)

	case "hotkey":
		fs := flag.NewFlagSet("hotkey", flag.ExitOnError)
		install := fs.Bool("install", false, "write/update the compositor bind from config")
		fs.Parse(args[1:]) //nolint:errcheck
		if err := runHotkey(*install); err != nil {
			fmt.Fprintln(os.Stderr, "steno:", err)
			return 1
		}
		return 0

	case "asr-check":
		fs := flag.NewFlagSet("asr-check", flag.ExitOnError)
		model := fs.String("model", "", "model file (default: config model_path)")
		fs.Parse(args[1:]) //nolint:errcheck
		if err := runASRCheck(*model); err != nil {
			fmt.Fprintln(os.Stderr, "steno:", err)
			return 1
		}
		return 0

	case "live-demo":
		fs := flag.NewFlagSet("live-demo", flag.ExitOnError)
		device := fs.String("device", "", "capture target (empty = default mic)")
		dur := fs.Duration("duration", 8*time.Second, "record this long (live preview prints as it goes)")
		fs.Parse(args[1:]) //nolint:errcheck
		if err := runLiveDemo(*device, *dur); err != nil {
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

// runHotkey prints the configured bind; --install writes it into the
// compositor config and reloads.
func runHotkey(install bool) error {
	cfg, err := config.Load("")
	if err != nil {
		return err
	}
	parsed, err := hotkey.Parse(cfg.Hotkey)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}

	fmt.Printf("hotkey: %s → `%s record`\n", parsed.String(), exe)
	if !install {
		if runtime.GOOS != "linux" {
			fmt.Println("(install is Linux/Hyprland-only right now)")
		} else {
			fmt.Println("run `steno hotkey --install` to write this bind into Hyprland")
		}
		return nil
	}
	if runtime.GOOS != "linux" {
		return fmt.Errorf("hotkey install is Linux/Hyprland-only right now")
	}
	block, err := hotkey.Install(hotkey.DefaultBindsFile(), hotkey.DefaultAutostartFile(), exe, parsed)
	if err != nil {
		return err
	}
	fmt.Printf("installed in %s (+autostart):\n%s\n", hotkey.DefaultBindsFile(), block)
	if out, err := exec.Command("hyprctl", "reload").CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "ok" {
		fmt.Fprintf(os.Stderr, "note: hyprctl reload: %v %s (reload manually if binds are stale)\n", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// buildEngine constructs an Engine by NAME (per-feature selection:
// dictation for hotkey flows, meetings for Meeting Mode later). "cloud"
// arrives with phase 2 — a steno.Transcriber over an auto-school/
// CF-gateway endpoint, behind this same switch.
func buildEngine(cfg *config.Config) (steno.Engine, error) {
	return engines.BuildDictation(cfg)
}

// runASRCheck proves the cgo boundary: load the real model through
// sys/whispercpp and report engine diagnostics. This is the phase-1
// "did the link work" command.
func runASRCheck(modelPath string) error {
	cfg, err := config.Load("")
	if err != nil {
		return err
	}
	if modelPath == "" {
		modelPath = cfg.ModelPath
	}
	if modelPath == "" {
		return errors.New("no model path (config model_path is empty)")
	}
	if fi, err := os.Stat(modelPath); err != nil {
		return fmt.Errorf("model file missing: %w (download per third_party/PIN.md)", err)
	} else if fi.Size() < 1<<20 {
		return fmt.Errorf("model file %s looks wrong (%d bytes)", modelPath, fi.Size())
	}

	fmt.Printf("loading %s …\n", modelPath)
	start := time.Now()
	eng, err := buildEngine(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	if _, err := eng.Load(ctx); err != nil {
		return err
	}
	defer eng.Unload()
	fmt.Printf("loaded in %s — engine: %s | threads: %d | language: %s\n",
		time.Since(start).Round(time.Millisecond), eng.Name(), runtime.NumCPU(), cfg.Language)
	return nil
}

// runRecordToggle: press 1 spawns the live overlay (steno-live — capture +
// live preview + paste, into the window focused at press time); press 2
// stops it. Falls back to the headless batch child when steno-live is not
// built.
func runRecordToggle(device string) int {
	cfg, cfgErr := config.Load("")
	pid, alive, err := record.ReadLock()
	if err != nil {
		record.NotifyError(err)
		fmt.Fprintln(os.Stderr, "steno:", err)
		return 1
	}
	if alive {
		// Primary: control socket — environment-independent handoff.
		if err := livecontrol.SendFinish(); err != nil {
			if strings.Contains(err.Error(), "not recording") {
				// Idle resident: this press is a START, not a finish.
				addr := ""
				if _, a, ferr := paste.FocusedWindow(); ferr == nil {
					addr = a
				}
				if serr := livecontrol.SendStart(addr, device); serr == nil {
					return 0
				}
			}
			// Fallback: direct signal (see StopOverlayChild for why the
			// signal is a last resort, and why overlay != batch signal).
			stop := record.StopChild
			if cfgErr == nil && cfg.Asr.Overlay {
				stop = record.StopOverlayChild
			}
			if serr := stop(pid); serr != nil {
				record.NotifyError(serr)
				fmt.Fprintln(os.Stderr, "steno: stop child:", serr)
				return 1
			}
			fmt.Fprintln(os.Stderr, "steno: socket finish failed, signaled:", err)
		}
		return 0
	}
	// Daemon-first only when explicitly enabled (config daemon=true).
	// Default: the verified headless batch flow.
	if cfg.Daemon {
		rec, derr := daemonclient.Recording()
		if derr == nil {
			if rec {
				if err := daemonclient.Stop(); err != nil {
					record.NotifyError(err)
					fmt.Fprintln(os.Stderr, "steno: stop:", err)
					return 1
				}
				return 0
			}
			// Capture the paste target BEFORE anything steals focus.
			class, addr := "", ""
			if c, a, ferr := paste.FocusedWindow(); ferr == nil {
				class, addr = c, a
			}
			if err := daemonclient.Start(daemonclient.Target{Class: class, Addr: addr}, ""); err != nil {
				record.NotifyError(err)
				fmt.Fprintln(os.Stderr, "steno: start:", err)
				return 1
			}
			// Spawn the overlay view if built (it renders daemon events).
			exe, exeErr := os.Executable()
			if exeErr == nil {
				liveBin := filepath.Join(filepath.Dir(exe), "steno-live")
				if _, statErr := os.Stat(liveBin); statErr == nil {
					if _, serr := record.SpawnChild(liveBin, nil); serr != nil {
						fmt.Fprintln(os.Stderr, "steno: overlay spawn:", serr)
					}
				}
			}
			return 0
		}
	}
	// Resident overlay (if enabled) first; batch child as the last resort.
	var spawnBin string
	var spawnArgs []string
	exe, err := os.Executable()
	if err != nil {
		exe = "steno"
	}
	liveBin := filepath.Join(filepath.Dir(exe), "steno-live")
	useOverlay := cfgErr == nil && cfg.Asr.Overlay
	if useOverlay {
		if _, statErr := os.Stat(liveBin); statErr != nil {
			useOverlay = false // binary missing: batch fallback
		}
	}
	if useOverlay {
		// Live overlay path: remember the paste target BEFORE the overlay
		// shows (its window would otherwise capture focus).
		addr := ""
		if _, a, ferr := paste.FocusedWindow(); ferr == nil {
			addr = a
		}

		// RESIDENT FIRST: the overlay usually already runs (warm model,
		// hidden). Attempt 0 talks to it over the socket; attempt 1 spawns
		// a fresh resident process first, then talks to it.
		for attempt := 0; attempt < 2; attempt++ {
			if attempt == 1 {
				model := cfg.Asr.ParakeetModelPath
				if model == "" {
					model = config.DefaultParakeetModelPath()
				}
				if _, serr := record.SpawnChild(liveBin, []string{"-model", model}); serr != nil {
					break
				}
			}
			answered := false
			for i := 0; i < 30; i++ {
				time.Sleep(100 * time.Millisecond)
				if livecontrol.SendStart(addr, device) == nil {
					answered = true
					break
				}
			}
			if answered {
				return 0
			}
		}
		record.NotifyError(errors.New("overlay unreachable — falling back to headless"))
		fmt.Fprintln(os.Stderr, "steno: overlay unreachable — headless fallback")
	}
	// Headless batch: capture → transcribe → paste, spawned detached.
	spawnBin = exe
	spawnArgs = []string{"record", "--child"}
	if device != "" {
		spawnArgs = append(spawnArgs, "-device", device)
	}
	pid, err = record.SpawnChild(spawnBin, spawnArgs)
	if err != nil {
		record.NotifyError(err)
		fmt.Fprintln(os.Stderr, "steno: spawn child:", err)
		return 1
	}
	if err := record.WriteLock(pid); err != nil {
		record.NotifyError(err)
		fmt.Fprintln(os.Stderr, "steno: lock:", err)
		return 1
	}
	return 0
}

// runRecordChild IS the recording session (detached by the toggle parent).
// SIGINT (from StopChild or Ctrl+C) ends capture; a hard cap prevents a
// forgotten recording from running forever.
func runRecordChild(device string) int {
	if err := record.WriteLock(os.Getpid()); err != nil {
		fmt.Fprintln(os.Stderr, "steno:", err)
		return 1
	}
	defer record.RemoveLock()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	// Hard cap: a recording abandoned for 5 minutes stops itself and still
	// delivers the transcript — losing it entirely would be worse.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	cfg, err := config.Load("")
	if err != nil {
		fmt.Fprintln(os.Stderr, "steno:", err)
		return 1
	}
	eng, err := buildEngine(cfg)
	if err != nil {
		record.NotifyError(err)
		fmt.Fprintln(os.Stderr, "steno:", err)
		return 1
	}
	tx, err := eng.Load(ctx)
	if err != nil {
		record.NotifyError(err)
		fmt.Fprintln(os.Stderr, "steno: engine load:", err)
		return 1
	}

	rec, err := audio.Start(ctx, audio.Options{Device: device})
	if err != nil {
		record.NotifyError(err)
		fmt.Fprintln(os.Stderr, "steno:", err)
		return 1
	}
	<-ctx.Done() // SIGINT or hard cap

	pcm, err := rec.Stop()
	if err != nil {
		record.NotifyError(err)
		fmt.Fprintln(os.Stderr, "steno:", err)
		return 1
	}

	txCtx, txCancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer txCancel()
	result, err := tx.Transcribe(txCtx, pcm, steno.AudioFormat{
		SampleRate: rec.Options().SampleRate,
		Channels:   rec.Options().Channels,
	})
	if err != nil {
		record.NotifyError(err)
		fmt.Fprintln(os.Stderr, "steno:", err)
		return 1
	}

	if strings.TrimSpace(result.Text) == "" {
		record.NotifyError(errors.New("nothing heard — recording discarded"))
		return 0
	}

	// Clipboard backup first — the transcript is never lost even if
	// delivery fails.
	copyText(result.Text)

	// Delivery per asr.deliver: "type" (uinput keystrokes into the focused
	// window — the default, no compositor dispatch) or "paste" (clipboard +
	// chord, focus-sensitive).
	var deliverErr error
	switch cfg.Asr.Deliver {
	case "paste":
		deliverErr = paste.Paste(txCtx, result.Text)
	default:
		var typer *uinput.Typer
		typer, deliverErr = uinput.Open()
		if deliverErr == nil {
			deliverErr = typer.Type(result.Text, 0)
			typer.Close()
		}
	}
	if deliverErr != nil {
		record.NotifyError(deliverErr)
		fmt.Fprintln(os.Stderr, "steno: deliver:", deliverErr, "| transcript was:", result.Text)
		return 1
	}
	fmt.Fprintln(os.Stderr, "steno: delivered:", result.Text)
	fmt.Fprintln(os.Stderr, "steno: pasted:", result.Text)
	return 0
}

// runSay is the full dictation core: capture → transcribe → output.
// Everything before the hotkey/paste facades — the loop steno exists for.
func runSay(device string, duration time.Duration, doCopy bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	cfg, err := config.Load("")
	if err != nil {
		return err
	}
	eng, err := buildEngine(cfg)
	if err != nil {
		return err
	}
	tx, err := eng.Load(ctx)
	if err != nil {
		return fmt.Errorf("engine load: %w", err)
	}

	opts := audio.Options{Device: device}
	rec, err := audio.Start(ctx, opts)
	if err != nil {
		return err
	}
	fmt.Println("recording — speak, then press Enter to stop")
	enter := make(chan struct{})
	if duration == 0 {
		if fi, err := os.Stdin.Stat(); err != nil || fi.Mode()&os.ModeCharDevice == 0 {
			rec.Cancel()
			return errors.New("stdin is not a terminal; use -duration for unattended capture")
		}
		go func() {
			bufio.NewReader(os.Stdin).ReadBytes('\n') //nolint:errcheck
			close(enter)
		}()
	} else {
		fmt.Printf("auto-stop after %s\n", duration)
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

	// Transcription gets its OWN lifetime: the recording deadline above must
	// not constrain model load + inference (it would already be expired).
	txCtx, txCancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer txCancel()

	fmt.Println("transcribing…")
	result, err := tx.Transcribe(txCtx, pcm, steno.AudioFormat{
		SampleRate: rec.Options().SampleRate,
		Channels:   rec.Options().Channels,
	})
	if err != nil {
		return err
	}
	fmt.Println("── transcript ──")
	fmt.Println(result.Text)

	if doCopy {
		if err := copyText(result.Text); err == nil {
			fmt.Println("(copied to clipboard)")
		}
	}
	return nil
}

// copyText pipes text into wl-copy when available; clipboard is best-effort.
func copyText(text string) error {
	if _, err := exec.LookPath("wl-copy"); err != nil {
		return fmt.Errorf("wl-copy not found")
	}
	cmd := exec.Command("wl-copy")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

// runLiveDemo proves the live engine: capture streams into a
// LiveSession whose snapshot prints in the terminal each tick; on stop a
// full-accuracy decode replaces the preview. The phase-3 panel will render
// exactly these updates in an overlay instead of stdout.
func runLiveDemo(device string, duration time.Duration) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	cfg, err := config.Load("")
	if err != nil {
		return err
	}
	eng, err := buildEngine(cfg)
	if err != nil {
		return err
	}
	tx, err := eng.Load(ctx)
	if err != nil {
		return fmt.Errorf("engine load: %w", err)
	}

	// Capability interface: not every engine can live-stream. Assert rather
	// than assume — the interface stays honest, engines stay optional.
	liveEng, ok := eng.(interface {
		StartLive(live.Callbacks) (*live.Session, error)
	})
	if !ok {
		return errors.New("this engine does not support live dictation")
	}

	stream, err := audio.StartStream(ctx, audio.Options{Device: device})
	if err != nil {
		return err
	}

	sess, err := liveEng.StartLive(live.Callbacks{
		OnUpdate: func(snapshot string) {
			fmt.Printf("\r\033[K│ live: %s", snapshot)
		},
	})
	if err != nil {
		return err
	}
	fmt.Println("live dictation — speak continuously; auto-stop after", duration)

	// Feed loop: capture → session, until EOF (after Stop flushes).
	feedDone := make(chan struct{})
	go func() {
		defer close(feedDone)
		chunk := make([]byte, 8192)
		for {
			n, err := stream.ReadChunk(chunk)
			if n > 0 {
				sess.Feed(chunk[:n])
			}
			if err != nil {
				return
			}
		}
	}()

	var cancel context.CancelFunc
	ctx, cancel = context.WithTimeout(ctx, duration)
	defer cancel()
	<-ctx.Done()

	fmt.Println()
	if _, err := stream.Stop(); err != nil {
		return err
	}
	<-feedDone // session has every byte now

	// Final pass: full-accuracy decode of the whole recording from the
	// session's own accumulated audio.
	result, err := tx.Transcribe(ctx, sess.PCM(), steno.AudioFormat{
		SampleRate: stream.Options().SampleRate,
		Channels:   stream.Options().Channels,
	})
	if err != nil {
		return err
	}
	final := sess.Stop() // ends the live loop; returns its own fallback
	_ = final

	fmt.Println("── final ──")
	if result.Text == "" {
		fmt.Println("(nothing heard)")
		return nil
	}
	fmt.Println(result.Text)
	return copyText(result.Text)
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
  live-demo [-device d] [-duration 8s]
                   record with LIVE streaming preview printed in the terminal
  say [-device d] [-duration 5s] [-copy=false]
                   record → transcribe → print + copy (the dictation core)
  record [--child] [-device d]
                   hotkey toggle: press = start, press again = transcribe+paste.
                   Exec this from a compositor bind.
  asr-check [-model path]
                   load the local whisper.cpp engine and report diagnostics

Flags are per-command: "steno config -h" for command-specific flags.
`)
}
