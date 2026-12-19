//go:build linux

package main

import (
	"os"
	"syscall"
	"time"
)

// closeBarProcess exits through Wails' own SIGINT handler so GTK shuts
// down on the main thread.
func closeBarProcess() {
	_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
	time.Sleep(2 * time.Second)
	os.Exit(0)
}
