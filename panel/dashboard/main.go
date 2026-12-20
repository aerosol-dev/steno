// steno-dashboard - steno's Home window: one desktop app for everything
// steno. a sidebar of modules where
// dictation is a feature you turn on (hotkey SUPER+SHIFT+D or "Open
// dictation bar"), settings live in their own module, and later History,
// Meetings and Agents plug in as pages.
//
// The resident dictation bar (`steno-live`) stays a separate long-lived
// process - model warm, hidden until the hotkey - and the dashboard
// starts/stops it via its control socket.
package main

import (
	"embed"
	"fmt"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"

	"steno/dashboardinstance"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	owner, existing, err := dashboardinstance.Claim()
	if err != nil {
		fmt.Fprintln(os.Stderr, "steno: single instance:", err)
		os.Exit(1)
	}
	if existing {
		return
	}
	defer owner.Close()
	app := NewApp()
	app.instance = owner
	width, height := initialDashboardSize()
	err = wails.Run(&options.App{
		Title:            "steno",
		Width:            width,
		Height:           height,
		MinWidth:         dashboardMinWidth,
		MinHeight:        dashboardMinHeight,
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: &options.RGBA{R: 13, G: 15, B: 19, A: 255},
		Linux:            &linux.Options{ProgramName: "dev.aerosol.Steno"},
		OnStartup:        app.Startup,
		OnShutdown:       app.Shutdown,
		OnBeforeClose:    app.BeforeClose,
		Bind:             []interface{}{app},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
