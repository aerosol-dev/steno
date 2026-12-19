// steno-meetbar is the compact meeting bar window owned by the dashboard.
// It shows recording state, elapsed time, mute state, mic/system meters and
// the Mute mic / Stop & save / Open dashboard actions. It is a thin Wails
// UI over the private meeting bar socket and has no ASR or store logic.
package main

import (
	"embed"
	"fmt"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	app := NewApp()
	err := wails.Run(&options.App{
		Title:            "steno meeting",
		Width:            620,
		Height:           96,
		MinWidth:         620,
		MaxWidth:         620,
		MinHeight:        96,
		MaxHeight:        96,
		Frameless:        true,
		AlwaysOnTop:      true,
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: &options.RGBA{R: 13, G: 15, B: 19, A: 0},
		OnStartup:        app.Startup,
		OnShutdown:       app.Shutdown,
		Bind:             []interface{}{app},
		Linux: &linux.Options{
			ProgramName:         "steno-meetbar",
			WindowIsTranslucent: true,
		},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
