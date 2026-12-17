// steno-live is the dictation overlay: a translucent bar that shows your
// words as you speak, then types the finished transcript into the window
// you were working in.
//
// Lifecycle: spawned detached by `steno record` (the toggle parent), which
// captured the paste destination BEFORE this window existed and passes it
// as flags. This process owns capture + the live engine + final delivery.
// SIGINT (second hotkey press) = finish: final decode → typed into target
// → exit.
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
	address := flag.String("address", "", "paste destination window address (captured at hotkey press)")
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
		TargetAddr: *address,
		Device:     *device,
		Engine:     "parakeet",
		Model:      *model,
		Language:   *language,
		Preview:    *preview,
	})

	err := wails.Run(&options.App{
		Title:     "steno-live",
		Width:     460,
		Height:    96,
		Frameless: true,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 13, G: 15, B: 19, A: 255},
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
