//go:build linux

package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

// watchExitSignals lets SIGINT/SIGTERM exit cleanly even though the normal
// window close path only minimizes to the taskbar. Wails also listens for
// these signals, so allowExit lets its OnBeforeClose callback agree to quit.
func (a *App) watchExitSignals() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-ch
		a.allowExit.Store(true)
		a.Shutdown(context.Background())
		os.Exit(0)
	}()
}

func (a *App) quitFromTray() {
	a.allowExit.Store(true)
	_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
}
