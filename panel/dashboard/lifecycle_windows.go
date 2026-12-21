//go:build windows

package main

import (
	"context"
	"os"
	"os/signal"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) watchExitSignals() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt)
	go func() {
		<-ch
		a.quitFromTray()
	}()
}

func (a *App) quitFromTray() {
	a.allowExit.Store(true)
	a.Shutdown(context.Background())
	if a.ctx != nil {
		wailsruntime.Quit(a.ctx)
		return
	}
	os.Exit(0)
}
