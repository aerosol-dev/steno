//go:build !windows

package asrworker

import "os/exec"

func configureWorkerCmd(*exec.Cmd) {}
