//go:build linux

package meetingdetect

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"steno/hyprland"
)

func fixtureSnapshot(t *testing.T) Snapshot {
	t.Helper()
	var clients []hyprland.ClientWindow
	raw, err := os.ReadFile(filepath.Join("testdata", "hyprland-clients.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &clients); err != nil {
		t.Fatal(err)
	}
	windows := make([]WindowSignal, 0, len(clients))
	for _, c := range clients {
		windows = append(windows, WindowSignal{Class: c.Class, Title: c.Title, PID: c.PID, Hidden: c.Hidden})
	}
	return Snapshot{Windows: windows}
}

func TestParsePwDumpFixture(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "pw-dump.json"))
	if err != nil {
		t.Fatal(err)
	}
	signals, err := parsePwDump(data, 9999)
	if err != nil {
		t.Fatal(err)
	}
	if len(signals) != 4 {
		t.Fatalf("got %d signals %+v, want 4", len(signals), signals)
	}
	got := map[string]int{}
	for _, s := range signals {
		got[s.Binary] = s.PID
	}
	want := map[string]int{"discord-phoenix": 2001, "google-chrome": 2002, "zoom": 2005, "slack": 2008}
	for bin, pid := range want {
		if got[bin] != pid {
			t.Fatalf("binary %q pid = %d, want %d (all %+v)", bin, got[bin], pid, got)
		}
	}
	for _, forbidden := range []string{"pw-record", "steno-dashboard"} {
		if _, ok := got[forbidden]; ok {
			t.Fatalf("ignored process %q in %+v", forbidden, got)
		}
	}
}

func TestParsePactlSourceOutputsFixture(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "pactl-source-outputs.json"))
	if err != nil {
		t.Fatal(err)
	}
	signals, err := parsePactlSourceOutputs(data, 9999)
	if err != nil {
		t.Fatal(err)
	}
	if len(signals) != 2 {
		t.Fatalf("got %d signals %+v, want 2", len(signals), signals)
	}
	got := map[string]int{}
	for _, s := range signals {
		got[s.Binary] = s.PID
	}
	if got["chrome"] != 2002 || got["zoom"] != 2005 {
		t.Fatalf("unexpected signals: %+v", got)
	}
}

func TestParsePwDumpDoesNotTreatSandboxPIDAsSelf(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "pw-dump.json"))
	if err != nil {
		t.Fatal(err)
	}
	// Chrome is PID 2002 in the fixture. On host steno also could be 2002
	// or inside Flatpak both could be PID 2; an unrelated app must not be
	// dropped just because its PID equals our PID.
	signals, err := parsePwDump(data, 2002)
	if err != nil {
		t.Fatal(err)
	}
	var foundChrome bool
	for _, s := range signals {
		if s.Binary == "google-chrome" && s.PID == 2002 {
			foundChrome = true
		}
	}
	if !foundChrome {
		t.Fatalf("Chrome dropped when own PID equals its PID: %+v", signals)
	}
}

func TestParsePactlDoesNotTreatSandboxPIDAsSelf(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "pactl-source-outputs.json"))
	if err != nil {
		t.Fatal(err)
	}
	signals, err := parsePactlSourceOutputs(data, 2002)
	if err != nil {
		t.Fatal(err)
	}
	if len(signals) != 2 {
		t.Fatalf("own PID filtered unrelated source outputs: %+v", signals)
	}
}

func TestHyprlandClientFixture(t *testing.T) {
	w := fixtureSnapshot(t).Windows
	if len(w) == 0 {
		t.Fatal("empty fixture")
	}
	var chrome WindowSignal
	for _, win := range w {
		if win.Class == "google-chrome" {
			chrome = win
		}
	}
	if chrome.PID != 2002 || chrome.Title != "Meet - Design sync - Google Chrome" {
		t.Fatalf("chrome fixture decoded wrong: %+v", chrome)
	}
	for _, win := range w {
		if win.Class == "firefox" && win.Hidden && win.Title == "Hidden Meet - nope - Firefox" {
			return
		}
	}
	t.Fatal("hidden firefox fixture not decoded")
}
