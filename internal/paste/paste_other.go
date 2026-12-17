//go:build !linux

// Non-Linux paste is unimplemented until the Linux path is proven.
// (Windows: win32 clipboard + SendInput; macOS: NSPasteboard + CGEvent with
// Accessibility permission — both behind this same Paste signature.)
package paste

import "context"

// Paste delivers text to the focused window. Unimplemented off-Linux.
func Paste(ctx context.Context, text string) error { return ErrUnsupportedOS }
