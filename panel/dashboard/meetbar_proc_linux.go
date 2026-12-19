//go:build linux

package main

import (
	"os/exec"
	"syscall"
)

// stopBarProcess asks a running steno-meetbar window to close gracefully.
// Wails hooks SIGTERM and exits on its main thread.
func stopBarProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		_ = cmd.Process.Kill()
	}
}
