// steno-live is the resident dictation overlay: started with the session
// like any other app (exec-once / systemd --user). It sits hidden and warm
// — model loaded, control socket served — and only SHOWS when the hotkey
// toggle sends {"cmd":"start"} over $XDG_RUNTIME_DIR/steno/live.sock. The
// finished transcript is typed into the window you were working in, the
// bar hides, and the process stays up for the next press.
package main

import (
	"embed"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	device := flag.String("device", "", "capture target (empty = default mic)")
	model := flag.String("model", "", "parakeet model path (default: $XDG_DATA_HOME/steno/models/ggml-parakeet-tdt-0.6b-v3-q8_0.bin)")
	language := flag.String("language", "en", "transcription language")
	preview := flag.Bool("preview", false, "design preview: fake session, no capture (for eyeballing the look)")
	flag.Parse()

	if *model == "" {
		// Duplicate of steno's config default — this binary deliberately
		// does not read steno's config package (module boundary).
		base := os.Getenv("XDG_DATA_HOME")
		if base == "" {
			home, _ := os.UserHomeDir()
			base = filepath.Join(home, ".local", "share")
		}
		*model = filepath.Join(base, "steno", "models", "ggml-parakeet-tdt-0.6b-v3-q8_0.bin")
	}

	app := NewApp(Options{
		Preview:   *preview,
		Device:    *device,
		ModelPath: *model,
		Language:  *language,
	})

	err := wails.Run(&options.App{
		Title:       "steno-live",
		Width:       460,
		Height:      280,
		Frameless:   true,
		StartHidden: true, // resident: hidden until the hotkey's start command
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 13, G: 15, B: 19, A: 0}, // A=0: CSS glass shows through — 255 painted an opaque slab
		OnStartup:        app.Startup,
		OnShutdown:       app.Shutdown,
		Bind: []interface{}{
			app,
		},
		Linux: &linux.Options{
			// Translucent: Hyprland blurs what's behind the bar if blur
			// is enabled — the glass look works on every compositor that
			// honors per-pixel alpha.
			WindowIsTranslucent: true,
		},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
