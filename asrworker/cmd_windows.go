//go:build windows

package asrworker

import (
	"os/exec"
	"syscall"
)

const createNoWindow = 0x08000000

// configureWorkerCmd keeps the console-subsystem AI worker from opening a
// visible cmd window when started by a GUI process. Stdio pipes still work.
func configureWorkerCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNoWindow,
		HideWindow:    true,
	}
}
