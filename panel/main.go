package main

import (
	"embed"
	"flag"
	"fmt"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"

	"steno/daemonclient"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	device := flag.String("device", "", "capture target (empty = default mic)")
	flag.Parse()

	// The toggle already captured the paste target and started the daemon
	// session — this binary is only the VIEW. It forwards the target on
	// startup just in case it was launched standalone.
	app := NewApp(daemonclient.Target{}, *device)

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
