//go:build windows

package clipboard

import "testing"

func TestIsTerminalClassWindows(t *testing.T) {
	yes := []string{"CASCADIA_HOSTING_WINDOW_CLASS", "ConsoleWindowClass", "mintty", "WindowsTerminal"}
	for _, class := range yes {
		if !IsTerminalClass(class) {
			t.Errorf("IsTerminalClass(%q) = false", class)
		}
	}
	for _, class := range []string{"Notepad", "Chrome_WidgetWin_1", ""} {
		if IsTerminalClass(class) {
			t.Errorf("IsTerminalClass(%q) = true", class)
		}
	}
}
