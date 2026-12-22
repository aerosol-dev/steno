//go:build windows

package meetingdetect

import "testing"

func TestProcessBaseName(t *testing.T) {
	cases := map[string]string{
		`C:\Program Files\Google\Chrome\Application\chrome.exe`:    "chrome",
		`C:\Users\test\AppData\Local\Microsoft\Teams\ms-teams.exe`: "ms-teams",
		`C:\Program Files\Zoom\bin\Zoom.exe`:                       "zoom",
		`C:\Program Files\Discord\Discord.exe`:                     "discord",
		`/mixed/slashes/Firefox.EXE`:                               "firefox",
		`ms-teams`:                                                 "ms-teams",
		``:                                                         "",
	}
	for in, want := range cases {
		if got := processBaseName(in); got != want {
			t.Errorf("processBaseName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIgnoreWindowsSystemAudio(t *testing.T) {
	for _, ignored := range []string{"audiodg", "svchost", "System", "SearchHost"} {
		if !ignoreWindowsSystemAudio(ignored) {
			t.Errorf("ignoreWindowsSystemAudio(%q) = false, want true", ignored)
		}
	}
	for _, kept := range []string{"chrome", "ms-teams", "discord", "zoom", "slack"} {
		if ignoreWindowsSystemAudio(kept) {
			t.Errorf("ignoreWindowsSystemAudio(%q) = true, want false", kept)
		}
	}
}
