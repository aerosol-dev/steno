//go:build linux

package main

import (
	"os/exec"
	"syscall"
)

// detach starts the child in its own session so it survives the dashboard
// and is not killed with its process group.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
