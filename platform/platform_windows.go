//go:build windows

package platform

func detect() Info {
	return Info{
		OS:            "windows",
		Session:       "win32",
		Desktop:       "Windows",
		CanAutoHotkey: true,
		HotkeyBackend: "win32",
		HotkeyNote:    "Win + Shift + D is registered while the steno app is open.",
	}
}
