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

const (
	dashboardDefaultWidth  = 1280
	dashboardDefaultHeight = 720
	// Wails Linux substitutes the startup monitor size when MaxWidth/MaxHeight
	// are zero, which caps resize, maximize and fullscreen when the window
	// moves to another monitor. A large explicit bound removes that cap.
	dashboardMaxWidth  = 16384
	dashboardMaxHeight = 16384
)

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
	err = wails.Run(dashboardOptions(app))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func dashboardOptions(app *App) *options.App {
	return &options.App{
		Title:            "steno",
		Width:            dashboardDefaultWidth,
		Height:           dashboardDefaultHeight,
		MaxWidth:         dashboardMaxWidth,
		MaxHeight:        dashboardMaxHeight,
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: &options.RGBA{R: 13, G: 15, B: 19, A: 255},
		Linux:            &linux.Options{ProgramName: "dev.aerosol.Steno"},
		OnStartup:        app.Startup,
		OnShutdown:       app.Shutdown,
		OnBeforeClose:    app.BeforeClose,
		Bind:             []interface{}{app},
	}
}
