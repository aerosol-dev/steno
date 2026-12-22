//go:build windows

package hotkey

import "context"

// BindEscape registers bare Escape with RegisterHotKey while dictation is
// active. The callback runs on a separate goroutine, matching BindRuntime.
func BindEscape(_ context.Context, _ string, onTrigger func()) (Binding, error) {
	return registerWinHotKey(escapeHotkeyID, 0, vkEscape, onTrigger)
}
