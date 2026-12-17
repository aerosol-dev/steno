// steno-live is the dictation overlay: a small always-on-top window that
// records, streams transcription live, and pastes the final text into the
// window that had focus when the hotkey was pressed.
//
// Lifecycle: spawned detached by `steno record` (the toggle parent), which
// captures the paste target BEFORE this window exists and passes it as
// flags. SIGINT (second hotkey press) = finish: final decode → paste → exit.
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
	address := flag.String("address", "", "paste target window address (captured pre-spawn)")
	class := flag.String("class", "", "paste target window class")
	device := flag.String("device", "", "capture target (empty = default mic)")
	model := flag.String("model", "", "whisper model path (default: $XDG_DATA_HOME/steno/models/ggml-large-v3-turbo-q5_0.bin)")
	language := flag.String("language", "en", "transcription language")
	engine := flag.String("engine", "", "bridge transcription command with {{.file}} (final decode); empty = whisper engine")
	flag.Parse()

	if *model == "" {
		// Duplicate of steno's config default — this binary deliberately
		// does not read steno's config package (module boundary).
		base := os.Getenv("XDG_DATA_HOME")
		if base == "" {
			home, _ := os.UserHomeDir()
			base = filepath.Join(home, ".local", "share")
		}
		*model = filepath.Join(base, "steno", "models", "ggml-large-v3-turbo-q5_0.bin")
	}

	app := NewApp(AppConfig{
		TargetAddr: *address,
		TargetClass: *class,
		Device:     *device,
		ModelPath:  *model,
		Language:   *language,
		BridgeCmd:  *engine,
	})

	err := wails.Run(&options.App{
		Title:     "steno-live",
		Width:     400,
		Height:    200,
		Frameless: true,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 13, G: 15, B: 19, A: 255},
		OnStartup:        app.startup,
		OnShutdown:       app.shutdown,
		Bind: []interface{}{
			app,
		},
		Linux: &linux.Options{
			WindowIsTranslucent: false,
		},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
