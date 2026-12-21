//go:build linux

package meetingdetect

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func fixtureAudioByBinary(t *testing.T, binary string) []AudioSignal {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "pw-dump.json"))
	if err != nil {
		t.Fatal(err)
	}
	signals, err := parsePwDump(data, 9999)
	if err != nil {
		t.Fatal(err)
	}
	var out []AudioSignal
	for _, sig := range signals {
		if sig.Binary == binary {
			out = append(out, sig)
		}
	}
	return out
}

func fixtureWindows(t *testing.T) []WindowSignal {
	t.Helper()
	s := fixtureSnapshot(t)
	return s.Windows
}

func TestClassifyFixtures(t *testing.T) {
	allWindows := fixtureWindows(t)
	cases := []struct {
		name       string
		windows    []WindowSignal
		audio      []AudioSignal
		detected   bool
		app        string
		label      string
		title      string
		confidence float64
	}{
		{
			name: "discord mic", windows: allWindows, audio: fixtureAudioByBinary(t, "discord-phoenix"),
			detected: true, app: "discord", label: "Discord", title: "Discord", confidence: 0.90,
		},
		{
			name: "google meet web", windows: allWindows, audio: fixtureAudioByBinary(t, "google-chrome"),
			detected: true, app: "google-meet", label: "Google Meet", title: "Meet - Design sync", confidence: 0.86,
		},
		{
			name: "teams web", windows: allWindows,
			audio:    []AudioSignal{{PID: 2006, Binary: "microsoft-edge", Name: "Microsoft Edge"}},
			detected: true, app: "teams-web", label: "Teams Web", title: "Meeting | Microsoft Teams", confidence: 0.86,
		},
		{
			name: "zoom web", windows: allWindows,
			audio:    []AudioSignal{{PID: 2007, Binary: "firefox", Name: "Firefox"}},
			detected: true, app: "zoom-web", label: "Zoom Web", title: "Zoom Meeting", confidence: 0.86,
		},
		{
			name: "zoom native", windows: allWindows, audio: fixtureAudioByBinary(t, "zoom"),
			detected: true, app: "zoom", label: "Zoom", title: "Zoom Meeting", confidence: 0.95,
		},
		{
			name: "slack huddle", windows: allWindows, audio: fixtureAudioByBinary(t, "slack"),
			detected: true, app: "slack", label: "Slack", title: "Huddle | Acme - Slack", confidence: 0.95,
		},
		{
			name: "teams native", windows: allWindows,
			audio:    []AudioSignal{{PID: 2009, Binary: "teams-for-linux", Name: "teams-for-linux"}},
			detected: true, app: "teams", label: "Microsoft Teams", title: "Microsoft Teams Meeting", confidence: 0.95,
		},
		{
			name: "open windows without mic", windows: allWindows,
			detected: false,
		},
		{
			name: "browser mic without meeting title", windows: nil,
			audio:    []AudioSignal{{PID: 2002, Binary: "google-chrome", Name: "Google Chrome"}},
			detected: false, app: "browser-call", label: "Browser call", confidence: 0.45,
		},
		{
			name: "steno ignored", windows: filterWindowsByClass(allWindows, "steno-meetbar"),
			audio:    []AudioSignal{{PID: 9999, Binary: "steno-dashboard", Name: "steno-dashboard"}, {PID: 3000, Binary: "pw-record", Name: "pw-record"}},
			detected: false,
		},
		{
			name: "native beats browser", windows: allWindows,
			audio:    append(fixtureAudioByBinary(t, "google-chrome"), fixtureAudioByBinary(t, "zoom")...),
			detected: true, app: "zoom", label: "Zoom", title: "Zoom Meeting", confidence: 0.95,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := Classify(Snapshot{Windows: tc.windows, Audio: tc.audio})
			if res.Detected != tc.detected {
				t.Fatalf("Detected = %v, want %v (%+v)", res.Detected, tc.detected, res)
			}
			if tc.app != "" && res.App != tc.app {
				t.Fatalf("App = %q, want %q (%+v)", res.App, tc.app, res)
			}
			if tc.label != "" && res.Label != tc.label {
				t.Fatalf("Label = %q, want %q", res.Label, tc.label)
			}
			if tc.title != "" && res.Title != tc.title {
				t.Fatalf("Title = %q, want %q", res.Title, tc.title)
			}
			if tc.confidence > 0 && math.Abs(res.Confidence-tc.confidence) > 0.001 {
				t.Fatalf("Confidence = %v, want %v", res.Confidence, tc.confidence)
			}
			if res.Reason == "" {
				t.Fatal("empty reason")
			}
		})
	}
}

func TestNativeGenericWindowTitleUsesAppLabel(t *testing.T) {
	res := Classify(Snapshot{
		Windows: []WindowSignal{{
			Class: "Discord", Title: "#auto-school | Lochis's server - Discord", PID: 2001,
		}},
		Audio: []AudioSignal{{PID: 2001, Binary: "discord-phoenix", Name: "Discord"}},
	})
	if !res.Detected || res.App != "discord" || res.Title != "Discord" || res.Confidence != 0.90 {
		t.Fatalf("generic Discord window result = %+v, want title Discord at 0.90", res)
	}
}

func TestDiscordVoiceTitleIsKept(t *testing.T) {
	res := Classify(Snapshot{
		Windows: []WindowSignal{{
			Class: "Discord", Title: "Voice | General - Discord", PID: 2001,
		}},
		Audio: []AudioSignal{{PID: 2001, Binary: "discord-phoenix", Name: "Discord"}},
	})
	if !res.Detected || res.Title != "Voice | General - Discord" || res.Confidence != 0.95 {
		t.Fatalf("Discord voice title result = %+v", res)
	}
}

func TestRustyTeamsFlatpakPIDMismatch(t *testing.T) {
	// Flatpak apps are PID 2 inside their own namespace; the Hyprland
	// window carries the host PID, so matching must work by class.
	res := Classify(Snapshot{
		Windows: []WindowSignal{
			{Class: "rusty-teams", Title: "Rusty Teams", PID: 526589},
			{Class: "rusty-teams", Title: "test", PID: 526589},
		},
		Audio: []AudioSignal{{PID: 2, Binary: "teams", Name: "WEBRTC VoiceEngine"}},
	})
	if !res.Detected || res.App != "teams" || res.Label != "Microsoft Teams" || res.Title != "Microsoft Teams" || res.Confidence != 0.90 {
		t.Fatalf("Rusty Teams result = %+v, want Microsoft Teams 0.90", res)
	}
}

func TestGenericUnknownAppMicrophone(t *testing.T) {
	res := Classify(Snapshot{
		Windows: []WindowSignal{{Class: "some-voice-app", Title: "Some App", PID: 777}},
		Audio:   []AudioSignal{{PID: 2, Binary: "some-voice-app", Name: "Some Voice App"}},
	})
	if !res.Detected || res.App != "some-voice-app" || res.Label != "Some Voice App" || res.Title != "Some Voice App" || res.Confidence != 0.70 {
		t.Fatalf("generic app result = %+v", res)
	}
	if res.Reason != "Some Voice App microphone stream" {
		t.Fatalf("reason = %q", res.Reason)
	}
}

func TestGenericUnknownAppCallTitle(t *testing.T) {
	res := Classify(Snapshot{
		Windows: []WindowSignal{{Class: "acme-voice", Title: "Team sync call", PID: 1}},
		Audio:   []AudioSignal{{PID: 2, Binary: "acme-voice", Name: "Acme Voice"}},
	})
	if !res.Detected || res.Title != "Team sync call" || res.Confidence != 0.80 {
		t.Fatalf("generic call title result = %+v", res)
	}
}

func TestGenericUnknownAppWithoutWindowUsesBinary(t *testing.T) {
	res := Classify(Snapshot{
		Audio: []AudioSignal{{PID: 2, Binary: "some-voice-app", Name: "WEBRTC VoiceEngine"}},
	})
	if !res.Detected || res.Label != "Some Voice App" || res.Title != "Some Voice App" || res.Confidence != 0.70 {
		t.Fatalf("windowless generic result = %+v", res)
	}
}

func TestGenericDoesNotOverrideBrowserNoTitle(t *testing.T) {
	res := Classify(Snapshot{
		Windows: []WindowSignal{{Class: "firefox", Title: "Search results", PID: 2007}},
		Audio:   []AudioSignal{{PID: 2007, Binary: "firefox", Name: "Firefox"}},
	})
	if res.Detected || res.App != "browser-call" || res.Confidence != 0.45 {
		t.Fatalf("browser generic result = %+v, want low browser-call", res)
	}
}

func TestWindowTitleOnlyDoesNotTrigger(t *testing.T) {
	for _, title := range []string{"Zoom Meeting", "Zoom Webinar", "Microsoft Teams Meeting", "Huddle | Acme - Slack"} {
		res := Classify(Snapshot{Windows: []WindowSignal{{Class: "zoom", Title: title, PID: 1}}})
		if res.Detected {
			t.Fatalf("title %q detected without microphone: %+v", title, res)
		}
	}
}

func TestBrowserSiteTitles(t *testing.T) {
	cases := []struct {
		title string
		app   string
		clean string
	}{
		{"Meet - Design sync - Google Chrome", "google-meet", "Meet - Design sync"},
		{"abc-defg-hij - Google Meet - Brave", "google-meet", "abc-defg-hij - Google Meet"},
		{"Zoom Meeting - Mozilla Firefox", "zoom-web", "Zoom Meeting"},
		{"Meeting | Microsoft Teams - Microsoft Edge", "teams-web", "Meeting | Microsoft Teams"},
	}
	for _, tc := range cases {
		key, _, clean, ok := browserSite(tc.title)
		if !ok || key != tc.app || clean != tc.clean {
			t.Fatalf("browserSite(%q) = %q,%q,%v; want %q,%q,true", tc.title, key, clean, ok, tc.app, tc.clean)
		}
	}
	if _, _, _, ok := browserSite("Google Search - Firefox"); ok {
		t.Fatal("search title detected as meeting")
	}
}

func filterWindowsByClass(windows []WindowSignal, class string) []WindowSignal {
	var out []WindowSignal
	for _, w := range windows {
		if w.Class == class {
			out = append(out, w)
		}
	}
	return out
}
