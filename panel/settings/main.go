// steno-settings — the steno dashboard: settings for the resident
// overlay and dictation pipeline. First page: the LLM cleanup profile
// (BYOK — endpoint, model, API key stored in the OS keyring).
//
// Separate Wails app (single-window Wails v2); launched from the app
// launcher entry "steno settings" or `steno-settings`.
package main

import (
	"embed"
	"fmt"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	app := NewApp()
	err := wails.Run(&options.App{
		Title:            "steno settings",
		Width:            760,
		Height:           660,
		MinWidth:         640,
		MinHeight:        560,
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: &options.RGBA{R: 13, G: 15, B: 19, A: 255},
		OnStartup:        app.Startup,
		OnShutdown:       app.Shutdown,
		Bind:             []interface{}{app},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
