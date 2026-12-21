// Package runtimedir resolves the per-user runtime directory for control
// sockets, logs and diagnostic audio.
//
// Linux keeps the XDG_RUNTIME_DIR behavior. Windows uses
// %LOCALAPPDATA%\steno\run so sockets and logs live in a per-user writable
// folder instead of the shared temp directory. Other platforms fall back
// to <temp>/steno.
package runtimedir

import (
	"os"
	"path/filepath"
	"runtime"
)

// Dir returns the steno runtime directory. Callers create it as needed.
func Dir() string {
	return dirFor(runtime.GOOS, os.Getenv("XDG_RUNTIME_DIR"), os.Getenv("LOCALAPPDATA"), os.TempDir())
}

func dirFor(goos, xdgRuntimeDir, localAppData, tempDir string) string {
	if goos == "windows" {
		if localAppData != "" {
			return filepath.Join(localAppData, "steno", "run")
		}
		return filepath.Join(tempDir, "steno")
	}
	if xdgRuntimeDir != "" {
		return filepath.Join(xdgRuntimeDir, "steno")
	}
	return filepath.Join(tempDir, "steno")
}
