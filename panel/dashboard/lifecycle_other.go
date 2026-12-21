//go:build !linux && !windows

package main

import (
	"context"
	"os"
	"os/signal"
)

func (a *App) watchExitSignals() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt)
	go func() {
		<-ch
		a.allowExit.Store(true)
		a.Shutdown(context.Background())
		os.Exit(0)
	}()
}

func (a *App) quitFromTray() {
	a.allowExit.Store(true)
	go func() {
		a.Shutdown(context.Background())
		os.Exit(0)
	}()
}
