// Package record implements the hotkey toggle: the compositor bind execs
// `steno record` on every press; this package turns repeated execs into
// start/stop of ONE background recording child.
//
// How the toggle works:
//
//	press 1 → no lockfile → spawn detached child (`steno record --child`)
//	          → lockfile records the child's pid
//	press 2 → lockfile exists, child alive → SIGINT to the child
//	          → child stops capture, transcribes, pastes, removes lockfile
//
// Why a detached child and not a resident daemon: a toggle needs SOMETHING
// alive between presses. A lockfile + child process is the smallest honest
// version of that - no socket protocol, no service manager dependency,
// and SIGINT doubles as both the stop signal and the child's cleanup
// trigger. When meetings arrive (long-lived sessions), the resident daemon
// takes over and the lockfile becomes an IPC message.
package record

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// LockfilePath is where the child's pid lives for the lifetime of one
// recording.
func LockfilePath() string {
	runtime := os.Getenv("XDG_RUNTIME_DIR")
	if runtime == "" {
		runtime = os.TempDir()
	}
	return filepath.Join(runtime, "steno", "record.pid")
}

// ReadLock returns the recorded child's pid and whether that process is
// still alive. A stale lockfile (crashed child, rebooted machine) is
// removed as a side effect - stale locks must never block new recordings.
func ReadLock() (pid int, alive bool, err error) {
	raw, err := os.ReadFile(LockfilePath())
	if err != nil {
		if os.IsNotExist(err) {
			return 0, false, nil
		}
		return 0, false, err
	}
	pid, err = strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		// Unparseable lockfile: treat as stale.
		_ = os.Remove(LockfilePath())
		return 0, false, nil
	}
	if !processAlive(pid) {
		_ = os.Remove(LockfilePath())
		return pid, false, nil
	}
	return pid, true, nil
}

// WriteLock records the child's pid.
func WriteLock(pid int) error {
	if err := os.MkdirAll(filepath.Dir(LockfilePath()), 0o700); err != nil {
		return err
	}
	return os.WriteFile(LockfilePath(), []byte(strconv.Itoa(pid)), 0o600)
}

// RemoveLock clears the lockfile. Best-effort.
func RemoveLock() { _ = os.Remove(LockfilePath()) }

// StopChild signals the recording child to finish. It does not wait:
// transcription + paste take a few seconds and happen in the child.
func StopChild(pid int) error {
	return syscall.Kill(pid, syscall.SIGINT)
}

// StopOverlayChild ends a steno-live overlay session. SIGRTMIN+2 - the
// first real-time signal no other component claims: Wails hooks
// SIGINT/SIGTERM (tears the process down mid-decode), WebKit's
// JavaScriptCore claims SIGUSR1 as its GC signal (firing it crashes GTK),
// and glibc reserves SIGRTMIN(34)+SIGRTMIN+1(35) for NPTL cancellation
// and setxid - os/signal cannot catch those. SIGRTMIN+2 belongs to this
// session alone. (Windows has no signals - that port will swap this for
// named-pipe IPC; Linux-first ships first.)
func StopOverlayChild(pid int) error {
	// 36 = SIGRTMIN+2 on Linux/glibc - see panel/app.go for the full
	// signal-ownership map. (stdlib syscall has no SIGRTMIN constant.)
	return syscall.Kill(pid, syscall.Signal(36))
}

// NotifyError surfaces errors from detached processes via the desktop
// notification daemon. Best-effort: when the process is detached, stderr
// goes nowhere visible, so without this, failures are silent.
func NotifyError(err error) {
	if err == nil {
		return
	}
	_ = exec.Command("notify-send", "-u", "critical", "steno", err.Error()).Start()
}

// processAlive reports whether a process with this pid exists.
// Signal 0 is the POSIX liveness probe: delivered nowhere, but the kernel
// still checks permission and existence.
func processAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

// SpawnChild starts a detached child binary (steno-live overlay or the
// batch recorder) and returns its pid.
// Detached = own session (Setsid) so the child survives the parent's exit
// and is not killed when the compositor cleans up the bind's process group.
// The child's stdout/stderr go to a log file - a detached process has no
// terminal, and journal-free debugging beats silence.
func SpawnChild(bin string, childArgs []string) (int, error) {
	logDir := filepath.Dir(LockfilePath())
	// The lockfile dir may not exist on first-ever run (WriteLock creates it
	// only AFTER SpawnChild). A desktop bind discards stderr, so an error
	// here would be invisible - create the dir, don't assume it.
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return 0, err
	}
	logPath := filepath.Join(logDir, "record.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 0, err
	}
	defer func() { _ = logFile.Close() }()

	if childArgs == nil {
		childArgs = []string{}
	}
	cmd := exec.Command(bin, childArgs...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdin = nil
	cmd.Stdout = logFile
	cmd.Stderr = logFile

	if err := cmd.Start(); err != nil {
		return 0, err
	}
	return cmd.Process.Pid, nil
}
