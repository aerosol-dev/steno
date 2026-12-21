package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// SiblingBinary returns the path of a sibling executable next to the
// current process. Windows adds the .exe suffix when it is missing.
func SiblingBinary(name string) string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(exe), siblingBinaryName(name, runtime.GOOS))
}

func siblingBinaryName(name, goos string) string {
	if goos == "windows" && !strings.HasSuffix(strings.ToLower(name), ".exe") {
		return name + ".exe"
	}
	return name
}
