//go:build !linux

package platform

import "runtime"

func detect() Info {
	switch runtime.GOOS {
	case "darwin":
		return Info{
			OS: "macos", Session: "quartz", Desktop: "macOS",
			HotkeyNote: "macOS support is coming soon (shortcut will be Cmd + Shift + D).",
		}
	case "windows":
		return Info{
			OS: "windows", Session: "win32", Desktop: "Windows",
			HotkeyNote: "Windows support is coming soon (shortcut will be Win + Shift + D).",
		}
	}
	return Info{OS: runtime.GOOS, Session: "unknown", Desktop: "unknown", HotkeyNote: "Automatic hotkey setup is not supported on this OS yet."}
}
