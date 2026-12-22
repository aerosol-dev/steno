package meetingdetect

import "testing"

func TestClassifyWindowsBrowserBinary(t *testing.T) {
	snap := Snapshot{
		Windows: []WindowSignal{
			{Class: "Chrome_WidgetWin_1", Title: "Meet - abc-defg-hij - Google Chrome", PID: 100, Binary: "chrome"},
			{Class: "Chrome_WidgetWin_1", Title: "Discord", PID: 200, Binary: "discord"},
			{Class: "Chrome_WidgetWin_1", Title: "General - Slack", PID: 300, Binary: "slack"},
		},
		// Chrome audio sessions can live in a child process, so the window
		// matches by binary rather than PID.
		Audio: []AudioSignal{{PID: 500, Binary: "chrome", Name: "chrome"}},
	}
	got := Classify(snap)
	if !got.Detected || got.App != "google-meet" || got.Label != "Google Meet" {
		t.Fatalf("browser detection = %+v, want google-meet", got)
	}
	if got.Title != "Meet - abc-defg-hij" {
		t.Fatalf("browser title = %q, want Meet - abc-defg-hij", got.Title)
	}
}

func TestClassifyWindowsElectronBinary(t *testing.T) {
	snap := Snapshot{
		Windows: []WindowSignal{
			{Class: "Chrome_WidgetWin_1", Title: "Discord", PID: 200, Binary: "discord"},
		},
		Audio: []AudioSignal{{PID: 201, Binary: "discord", Name: "discord"}},
	}
	got := Classify(snap)
	if !got.Detected || got.App != "discord" || got.Label != "Discord" {
		t.Fatalf("discord detection = %+v, want discord", got)
	}
}

func TestClassifyWindowsTeamsBinary(t *testing.T) {
	snap := Snapshot{
		Windows: []WindowSignal{
			{Class: "Chrome_WidgetWin_1", Title: "Microsoft Teams Meeting", PID: 400, Binary: "ms-teams"},
		},
		Audio: []AudioSignal{{PID: 401, Binary: "ms-teams", Name: "ms-teams"}},
	}
	got := Classify(snap)
	if !got.Detected || got.App != "teams" || got.Label != "Microsoft Teams" {
		t.Fatalf("teams detection = %+v, want teams", got)
	}
}
