// steno-live is the dictation overlay: a translucent bar that shows your
// words as you speak, then delivers the finished transcript into the
// window you were working in.
//
// PLATFORM RULE (hard): this package is cross-platform. It imports only
// platform-neutral facades — no hyprctl, no uinput ioctls, no Wayland
// calls. OS-specific delivery/focus lives behind interfaces in the steno
// module (paste/, uinput/, audio/ build-tag facades).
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

)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	preview := flag.Bool("preview", false, "design preview: fake session, no capture (for eyeballing the look)")
	flag.Parse()

	app := NewApp(Options{Preview: *preview})

	err := wails.Run(&options.App{
		Title:     "steno-live",
		Width:     460,
		Height:    96,
		MinWidth:  380,
		MinHeight: 80,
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
