//go:build windows

package tray

import "testing"

func TestTrayProcsResolve(t *testing.T) {
	checks := []struct {
		name string
		find func() error
	}{
		{"RegisterClassExW", procRegisterClassExW.Find},
		{"UnregisterClassW", procUnregisterClassW.Find},
		{"CreateWindowExW", procCreateWindowExW.Find},
		{"DefWindowProcW", procDefWindowProcW.Find},
		{"DestroyWindow", procDestroyWindow.Find},
		{"GetMessageW", procGetMessageW.Find},
		{"TranslateMessage", procTranslateMessage.Find},
		{"DispatchMessageW", procDispatchMessageW.Find},
		{"PostQuitMessage", procPostQuitMessage.Find},
		{"PostMessageW", procPostMessageW.Find},
		{"GetModuleHandleW", procGetModuleHandleW.Find},
		{"LoadIconW", procLoadIconW.Find},
		{"LoadImageW", procLoadImageW.Find},
		{"GetSystemMetrics", procGetSystemMetrics.Find},
		{"GetCursorPos", procGetCursorPos.Find},
		{"SetForegroundWindow", procSetForegroundWindow.Find},
		{"CreatePopupMenu", procCreatePopupMenu.Find},
		{"AppendMenuW", procAppendMenuW.Find},
		{"TrackPopupMenu", procTrackPopupMenu.Find},
		{"DestroyMenu", procDestroyMenu.Find},
		{"RegisterWindowMessageW", procRegisterWindowMessageW.Find},
		{"Shell_NotifyIconW", procShellNotifyIconW.Find},
	}
	for _, tc := range checks {
		if err := tc.find(); err != nil {
			t.Errorf("tray proc %s: %v", tc.name, err)
		}
	}
}
