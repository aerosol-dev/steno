//go:build !linux

// App-owned global hotkey - non-Linux stubs. Each platform registers its
// own way (Windows: RegisterHotKey; macOS: Carbon/CGEvent hotkeys) behind
// this facade.
package hotkey

// RegisterToggle is a stub on non-Linux platforms.
func RegisterToggle(id, description, preferredTrigger string, onActivate func()) (stop func(), err error) {
	return nil, nil
}
