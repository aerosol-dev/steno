// steno is the control CLI for the steno daemon.
//
// Phase 0: it only reports version and prints resolved config - enough to
// learn the CLI skeleton. Subcommands arrive as the daemon grows:
//
//	steno record    (invoked by the compositor hotkey bind)
//	steno meet start|stop
//	steno scope <path>
//
// Go lessons in this file: the flag package's FlagSet-per-subcommand
// pattern, exit-code conventions, and why main() stays tiny (parse args,
// dispatch, handle fatal errors - logic lives in functions you can test).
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
	"steno/config"
	"steno/hyprland"
	"steno/internal/engines"
	"steno/internal/hotkey"
	"steno/internal/record"
	"steno/live"
	"steno/livecontrol"
	"steno/meetings"
	"steno/model"
	"steno/platform"
	"steno/store"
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
// logic - os.Exit skips deferred functions, so keep it at the very edge.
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
		if err := fs.Parse(args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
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

	case "model":
		return runModel(args[1:])

	case "meet":
		return runMeet(args[1:])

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
		install := fs.Bool("install", false, "write session wiring (autostart, window rule, legacy-bind cleanup)")
		uninstall := fs.Bool("uninstall", false, "remove everything steno owns from the session")
		fs.Parse(args[1:]) //nolint:errcheck
		if err := runHotkey(*install, *uninstall); err != nil {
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
// wrap in WAV, report. It is the phase-1 skeleton of "record" - minus the
// hotkey, engine, and paste, which arrive in later steps.
func runCapture(device, out string, duration time.Duration) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	opts := audio.Options{Device: device}
	rec, err := audio.Start(ctx, opts)
	if err != nil {
		return err
	}
	fmt.Println("recording - press Enter to stop (Ctrl+C cancels)")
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
	defer func() { _ = f.Close() }()
	if err := audio.WriteWAV(f, pcm, rec.Options().SampleRate, rec.Options().Channels); err != nil {
		return err
	}

	fmt.Printf("captured %s of audio (%d bytes) → %s\n", rec.Options().Duration(len(pcm)), len(pcm), out)
	fmt.Println("play it: pw-play " + out)
	return nil
}

// runHotkey --install writes the session wiring (window rule, desktop
// entries, autostart, legacy static-bind removal), reloads and binds the
// hotkey at runtime over Hyprland IPC; --uninstall removes everything
// steno owns and kills the resident.
func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// isWaylandSession: WAYLAND_DISPLAY set, or session identifiers claim
// wayland (X11 returns false - plain-window path).
func isWaylandSession() bool {
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		return true
	}
	for _, k := range []string{"XDG_SESSION_TYPE", "XDG_CURRENT_DESKTOP", "XDG_SESSION_DESKTOP"} {
		if strings.Contains(strings.ToLower(os.Getenv(k)), "wayland") {
			return true
		}
	}
	return false
}

func runHotkey(install, uninstall bool) error {
	// Session-kind dependency check (Wayland): the overlay's dynamic
	// height / anchoring / no-focus-steal need gtk-layer-shell - Wayland
	// forbids client-side geometry on plain windows. X11 keeps the plain
	// window path (client geometry works there).
	if runtime.GOOS == "linux" && os.Getenv("FLATPAK_ID") == "" && isWaylandSession() &&
		!fileExists("/usr/lib/libgtk-layer-shell.so") &&
		!fileExists("/usr/lib/libgtk-layer-shell.so.0") {
		fmt.Println("⚠  Wayland session: install gtk-layer-shell for the overlay")
		fmt.Println("   (dynamic height, top-center anchor, no focus steal):")
		fmt.Println("      sudo pacman -S gtk-layer-shell")
	}
	// Flatpak sandbox: the host Hyprland config is not writable. The app
	// binds the hotkey over Hyprland IPC while it runs; bind/clear it here
	// for the current session and print the optional login autostart line.
	if id := os.Getenv("FLATPAK_ID"); id != "" {
		hk := "SUPER + SHIFT + D"
		var parsed hotkey.Parsed
		if cfg, cerr := config.Load(""); cerr == nil {
			if p, perr := hotkey.Parse(cfg.Hotkey); perr == nil {
				parsed = p
				hk = p.String()
			}
		}
		if parsed == nil {
			var perr error
			parsed, perr = hotkey.Parse(hk)
			if perr != nil {
				return perr
			}
		}
		if uninstall {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			if err := hotkey.ClearRuntimeBind(ctx); err != nil {
				fmt.Fprintf(os.Stderr, "note: clear hotkey: %v\n", err)
			}
			cancel()
			fmt.Println("Flatpak install: remove any steno autostart line you added to your Hyprland config manually, then flatpak uninstall " + id)
			return nil
		}
		cmd := "flatpak run --command=steno " + id + " record"
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := hotkey.EnsureRuntimeBind(ctx, parsed, cmd)
		cancel()
		if err != nil {
			return fmt.Errorf("bind hotkey over Hyprland IPC: %w", err)
		}
		_, auto := platform.FlatpakBindLines(hk, id)
		fmt.Println("hotkey bound for this session (steno binds it automatically while the app is open)")
		fmt.Println()
		fmt.Println("optional login autostart (add to your Hyprland config):")
		fmt.Println(auto)
		return nil
	}
	if uninstall {
		if runtime.GOOS != "linux" {
			return fmt.Errorf("hotkey uninstall is Linux/Hyprland-only right now")
		}
		if err := hotkey.Uninstall(hotkey.DefaultBindsFile(), hotkey.DefaultAutostartFile()); err != nil {
			return err
		}
		_ = exec.Command("pkill", "-x", "steno-live").Run()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		if err := hyprland.Reload(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "note: Hyprland reload: %v\n", err)
		}
		cancel()
		fmt.Println("uninstalled: autostart, window rule, legacy binds removed; resident killed")
		return nil
	}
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
			fmt.Println("run `steno hotkey --install` to install the Hyprland wiring (the hotkey binds automatically while the app is open)")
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
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	if err := hyprland.Reload(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "note: Hyprland reload: %v (reload manually if binds are stale)\n", err)
	}
	cancel()
	// Reload clears runtime binds; bind now so the hotkey works right away
	// (the dashboard re-binds on its next startup).
	ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	if err := hotkey.EnsureRuntimeBind(ctx, parsed, exe+" record"); err != nil {
		fmt.Fprintf(os.Stderr, "note: runtime hotkey bind: %v\n", err)
	}
	cancel()
	return nil
}

// buildEngine constructs an Engine by NAME (per-feature selection:
// dictation for hotkey flows, meetings for Meeting Mode later). "cloud"
// arrives with phase 2 - a steno.Transcriber over an auto-school/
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
	defer func() { _ = eng.Unload() }()
	fmt.Printf("loaded in %s - engine: %s | threads: %d | language: %s\n",
		time.Since(start).Round(time.Millisecond), eng.Name(), runtime.NumCPU(), cfg.Language)
	return nil
}

// runModel handles `steno model download`: fetch the Parakeet dictation
// model into the app data dir (the same download the Settings card uses).
func runModel(args []string) int {
	if len(args) == 0 || args[0] != "download" {
		fmt.Fprintln(os.Stderr, "usage: steno model download [-dest path]")
		return 2
	}
	fs := flag.NewFlagSet("model download", flag.ContinueOnError)
	dest := fs.String("dest", "", "destination path (default: config asr.parakeet_model_path)")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	target := strings.TrimSpace(*dest)
	if target == "" {
		cfg, err := config.Load("")
		if err != nil {
			fmt.Fprintln(os.Stderr, "steno:", err)
			return 1
		}
		target = cfg.Asr.ParakeetModelPath
		if target == "" {
			target = config.DefaultParakeetModelPath()
		}
	}
	fmt.Fprintf(os.Stderr, "model: downloading %s\n", target)
	lastPct := -2
	err := model.Parakeet.Download(context.Background(), target, func(done, total int64) {
		if total > 0 {
			pct := int(done * 100 / total)
			if pct != lastPct {
				lastPct = pct
				fmt.Fprintf(os.Stderr, "\rmodel: %d%% (%d/%d MB)", pct, done>>20, total>>20)
			}
		}
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "\nsteno:", err)
		return 1
	}
	fmt.Fprintf(os.Stderr, "\nmodel: ready at %s\n", target)
	return 0
}

// runRecordToggle: the hotkey toggles dictation on the resident bar that
// the steno app (dashboard) owns and warms up. The bar never runs
// standalone: when the app is not running the socket is absent and the
// press does nothing.
func runRecordToggle(device string) int {
	if err := livecontrol.SendToggle(); err != nil {
		fmt.Fprintln(os.Stderr, "steno: app not running - open steno first")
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
	// delivers the transcript - losing it entirely would be worse.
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
		record.NotifyError(errors.New("nothing heard - recording discarded"))
		return 0
	}

	// Clipboard backup first - the transcript is never lost even if
	// delivery fails.
	_ = copyText(result.Text)

	// Headless batch fallback delivery: uinput letter typing into the
	// focused window. The resident bar (steno-live) does clipboard + paste
	// chord instead; this path is CLI-only.
	var deliverErr error
	typer, deliverErr := uinput.Open()
	if deliverErr == nil {
		deliverErr = typer.Type(result.Text, 0)
		_ = typer.Close()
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
// Everything before the hotkey/paste facades - the loop steno exists for.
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
	fmt.Println("recording - speak, then press Enter to stop")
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
	// than assume - the interface stays honest, engines stay optional.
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
	fmt.Println("live dictation - speak continuously; auto-stop after", duration)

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

func runMeet(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: steno meet capture|transcribe ...")
		return 2
	}
	switch args[0] {
	case "capture":
		fs := flag.NewFlagSet("meet capture", flag.ContinueOnError)
		title := fs.String("title", "", "session title (default: Meeting <date time>)")
		dur := fs.Duration("duration", 5*time.Second, "record this long (Ctrl+C stops early)")
		mic := fs.String("mic", "", "mic capture target (empty = default source)")
		system := fs.String("system", "", "system loopback source (empty = default sink monitor)")
		dbPath := fs.String("db", "", "session database path (default: per-OS data dir steno.db)")
		outDir := fs.String("out-dir", "", "audio directory (default: per-OS data dir meetings/<session-id>)")
		transcribe := fs.Bool("transcribe", true, "run final-pass chunked Parakeet ASR after capture")
		if err := fs.Parse(args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		if err := runMeetCapture(*title, *dur, *mic, *system, *dbPath, *outDir, *transcribe); err != nil {
			fmt.Fprintln(os.Stderr, "steno:", err)
			return 1
		}
		return 0
	case "transcribe":
		fs := flag.NewFlagSet("meet transcribe", flag.ContinueOnError)
		sessionID := fs.String("session", "", "session id printed by meet capture")
		dbPath := fs.String("db", "", "session database path (default: per-OS data dir steno.db)")
		if err := fs.Parse(args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		if err := runMeetTranscribe(*sessionID, *dbPath); err != nil {
			fmt.Fprintln(os.Stderr, "steno:", err)
			return 1
		}
		return 0
	default:
		fmt.Fprintln(os.Stderr, "usage: steno meet capture|transcribe ...")
		return 2
	}
}

// runMeetCapture is the phase 2 capture + final-pass ASR slice: record
// both channels to WAVs, persist the session row, then transcribe each
// channel with Parakeet into channel-labelled segments (unless disabled).
func runMeetCapture(title string, dur time.Duration, mic, system, dbPath, outDir string, transcribe bool) error {
	if dur <= 0 {
		return errors.New("duration must be positive")
	}
	if dbPath == "" {
		p, err := store.DefaultPath()
		if err != nil {
			return err
		}
		dbPath = p
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stopSignals()

	if title == "" {
		title = "Meeting " + time.Now().Format("2006-01-02 15:04")
	}
	sess, err := st.CreateSession(ctx, store.Session{Title: title, Kind: store.KindMeeting})
	if err != nil {
		return err
	}
	if mic == "" || system == "" {
		cfg, cfgErr := config.Load("")
		if cfgErr != nil {
			_ = st.EndSession(context.Background(), sess.ID, 0, store.StatusFailed)
			return cfgErr
		}
		if mic == "" {
			mic = cfg.Meetings.MicrophoneDevice
		}
		if system == "" {
			system = cfg.Meetings.SystemAudioDevice
		}
	}
	cap, err := meetings.Start(ctx, meetings.CaptureOptions{MicDevice: mic, SystemDevice: system})
	if err != nil {
		_ = st.EndSession(context.Background(), sess.ID, 0, store.StatusFailed)
		return err
	}
	fmt.Printf("recording %q (mic=%s, system=%s) for %s - Ctrl+C stops early\n",
		title, displayDevice(mic, "default mic"), cap.Options().SystemDevice, dur)

	timer := time.NewTimer(dur)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
	res, err := cap.Stop()
	if err != nil {
		_ = st.EndSession(context.Background(), sess.ID, res.Duration.Milliseconds(), store.StatusFailed)
		return err
	}
	if outDir == "" {
		dataDir, derr := config.DefaultDataDir()
		if derr != nil {
			_ = st.EndSession(context.Background(), sess.ID, res.Duration.Milliseconds(), store.StatusFailed)
			return derr
		}
		outDir = filepath.Join(dataDir, "meetings", sess.ID)
	}
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		_ = st.EndSession(context.Background(), sess.ID, res.Duration.Milliseconds(), store.StatusFailed)
		return err
	}
	micPath := filepath.Join(outDir, "mic.wav")
	sysPath := filepath.Join(outDir, "system.wav")
	if err := writeWAVFile(micPath, res.MicPCM, res.SampleRate, res.Channels); err != nil {
		_ = st.EndSession(context.Background(), sess.ID, res.Duration.Milliseconds(), store.StatusFailed)
		return err
	}
	if err := writeWAVFile(sysPath, res.SystemPCM, res.SampleRate, res.Channels); err != nil {
		_ = st.EndSession(context.Background(), sess.ID, res.Duration.Milliseconds(), store.StatusFailed)
		return err
	}
	if err := st.SetSessionAudio(context.Background(), sess.ID, res.MicDevice, res.SystemDevice, micPath, sysPath); err != nil {
		return err
	}
	if err := st.EndSession(context.Background(), sess.ID, res.Duration.Milliseconds(), store.StatusCompleted); err != nil {
		return err
	}
	fmt.Printf("session %s saved\n  database: %s\n  duration: %s\n  mic (me): %s (%d bytes)\n  system (other): %s (%d bytes)\n",
		sess.ID, dbPath, res.Duration.Round(time.Millisecond),
		micPath, len(res.MicPCM), sysPath, len(res.SystemPCM))
	if !transcribe {
		return nil
	}
	fmt.Println("transcribing both channels (Parakeet, VAD chunks)...")
	if err := transcribeSessionFromStore(context.Background(), st, sess.ID); err != nil {
		return fmt.Errorf("transcribe session %s: %w (audio and session row are saved; retry with meet transcribe)", sess.ID, err)
	}
	return nil
}

func runMeetTranscribe(sessionID, dbPath string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return errors.New("session id required (see meet capture output)")
	}
	if dbPath == "" {
		p, err := store.DefaultPath()
		if err != nil {
			return err
		}
		dbPath = p
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	return transcribeSessionFromStore(context.Background(), st, sessionID)
}

// transcribeSessionFromStore loads the configured meetings engine (default
// Parakeet) and runs final-pass chunked ASR over a stored session.
func transcribeSessionFromStore(ctx context.Context, st *store.Store, sessionID string) error {
	cfg, err := config.Load("")
	if err != nil {
		return err
	}
	eng, err := engines.BuildMeetings(cfg)
	if err != nil {
		return err
	}
	loadCtx, loadCancel := context.WithTimeout(context.Background(), 120*time.Second)
	tx, err := eng.Load(loadCtx)
	loadCancel()
	if err != nil {
		return fmt.Errorf("engine load: %w", err)
	}
	defer func() { _ = eng.Unload() }()

	txCtx, txCancel := context.WithTimeout(ctx, 30*time.Minute)
	defer txCancel()
	opts := meetings.TranscribeOptions{
		MaxChunk:       10 * time.Second,
		Overlap:        time.Second,
		VadSensitivity: cfg.Asr.VadSensitivity,
		Model:          eng.Name(),
	}
	segs, err := meetings.TranscribeSession(txCtx, st, tx, sessionID, opts)
	if err != nil {
		return err
	}
	fmt.Printf("segments: %d\n", len(segs))
	for _, ch := range []store.Channel{store.ChannelMe, store.ChannelOther} {
		var parts []string
		for _, s := range segs {
			if s.Channel == ch {
				parts = append(parts, s.Text)
			}
		}
		label := string(ch)
		if len(parts) == 0 {
			fmt.Printf("[%s] (no speech)\n", label)
			continue
		}
		fmt.Printf("[%s] %s\n", label, strings.Join(parts, " "))
	}
	if err := meetings.RemoveSessionAudio(ctx, st, sessionID); err != nil {
		return fmt.Errorf("transcript saved, audio cleanup failed: %w", err)
	}
	return nil
}

func displayDevice(device, fallback string) string {
	if strings.TrimSpace(device) == "" {
		return fallback
	}
	return device
}

func writeWAVFile(path string, pcm []byte, sampleRate, channels int) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if werr := audio.WriteWAV(f, pcm, sampleRate, channels); werr != nil {
		_ = f.Close()
		return werr
	}
	return f.Close()
}

func usage() {
	fmt.Print(`steno - local speech-to-text (dictation + meetings)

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
  meet capture [-duration 5s] [-title t] [-mic d] [-system s] [-transcribe=false]
                   record mic (me) + default sink monitor (other) to two WAVs
                   and a local SQLite session row, then run chunked Parakeet
                   ASR on both channels into segments
  meet transcribe -session <id> [-db path]
                   re-run final-pass chunked ASR on a saved session's WAVs
  asr-check [-model path]
                   load the local whisper.cpp engine and report diagnostics

Flags are per-command: "steno config -h" for command-specific flags.
`)
}
