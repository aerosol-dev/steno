package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"steno/calendar"
	"steno/config"
	"steno/meetingdetect"
)

// setupCalendarPromptApp writes a config with the ping on and a calendar
// holding one timed event around the given clock.
func setupCalendarPromptApp(t *testing.T, now time.Time, start, end time.Time) *App {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "event.ics")
	body := fmt.Sprintf(`BEGIN:VCALENDAR
BEGIN:VEVENT
UID:ping1
SUMMARY:Module 14 final exam
DTSTART:%s
DTEND:%s
END:VEVENT
END:VCALENDAR`,
		start.UTC().Format("20060102T150405Z"), end.UTC().Format("20060102T150405Z"))
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	if !cfg.Meetings.CalendarPrompt {
		t.Fatal("calendar_prompt default should be on")
	}
	cfg.Calendar.Sources = []calendar.Source{{ID: "cal-1", Label: "Work", Kind: calendar.KindICSFile, Path: path, Enabled: true}}
	if err := config.Save("", cfg); err != nil {
		t.Fatal(err)
	}
	a := NewApp()
	if view := a.RefreshCalendars(0, 0); view.Error != "" {
		t.Fatal(view.Error)
	}
	return a
}

func TestCalendarPromptShowsOnceAndDismisses(t *testing.T) {
	now := time.Now()
	a := setupCalendarPromptApp(t, now, now.Add(-time.Minute), now.Add(30*time.Minute))
	a.calendarPromptTick(now)
	p := a.uiPrompt()
	if p == nil || p.Source != "calendar" || p.Title != "Module 14 final exam" {
		t.Fatalf("prompt = %+v, want the calendar ping", p)
	}
	// A second tick keeps the same prompt and does not re-fire anything.
	a.calendarPromptTick(now.Add(30 * time.Second))
	if got := a.uiPrompt(); got != p {
		t.Fatalf("second tick changed the prompt: %+v", got)
	}
	// Dismissal clears it and the event never pings again.
	a.dismissMeetingPrompt()
	if got := a.uiPrompt(); got != nil {
		t.Fatalf("prompt after dismiss = %+v, want none", got)
	}
	a.calendarPromptTick(now.Add(time.Minute))
	if got := a.uiPrompt(); got != nil {
		t.Fatalf("prompt after re-tick = %+v, want none", got)
	}
}

func TestCalendarPromptHidesWhenEventEnds(t *testing.T) {
	now := time.Now()
	a := setupCalendarPromptApp(t, now, now.Add(-time.Minute), now.Add(30*time.Minute))
	a.calendarPromptTick(now)
	if a.uiPrompt() == nil {
		t.Fatal("no prompt while the event runs")
	}
	a.calendarPromptTick(now.Add(45 * time.Minute))
	if got := a.uiPrompt(); got != nil {
		t.Fatalf("prompt = %+v, want it hidden after the event ended", got)
	}
}

func TestCalendarPromptSkipsBusyAndLateStart(t *testing.T) {
	now := time.Now()
	a := setupCalendarPromptApp(t, now, now.Add(-time.Minute), now.Add(30*time.Minute))
	a.meetingStopping = true
	a.calendarPromptTick(now)
	if got := a.uiPrompt(); got != nil {
		t.Fatalf("prompt while busy = %+v, want none", got)
	}
	a.meetingStopping = false
	// Started 20 minutes ago: past the ping window.
	late := setupCalendarPromptApp(t, now, now.Add(-20*time.Minute), now.Add(30*time.Minute))
	late.calendarPromptTick(now)
	if got := late.uiPrompt(); got != nil {
		t.Fatalf("prompt for a late event = %+v, want none", got)
	}
}

func TestCalendarPromptDetectionWins(t *testing.T) {
	now := time.Now()
	a := setupCalendarPromptApp(t, now, now.Add(-time.Minute), now.Add(30*time.Minute))
	// A stable detected call opens its own prompt.
	res := meetingdetect.Result{Detected: true, App: "zoom", Label: "Zoom", Confidence: 0.9}
	a.observeMeetingDetection(now, res)
	a.observeMeetingDetection(now.Add(3*time.Second), res)
	if !a.detectionPromptShowing() {
		t.Fatal("detection prompt did not appear")
	}
	a.calendarPromptTick(now.Add(4 * time.Second))
	if got := a.uiPrompt(); got == nil || got.Source == "calendar" {
		t.Fatalf("prompt = %+v, want the detection prompt", got)
	}
}

func TestSaveMeetingsPersistsCalendarPrompt(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	a := NewApp()
	if err := a.SaveMeetings(MeetingsInput{Device: "auto", CalendarPrompt: false}); err != "" {
		t.Fatal(err)
	}
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Meetings.CalendarPrompt {
		t.Fatal("calendar_prompt should persist as off")
	}
	if err := a.SaveMeetings(MeetingsInput{Device: "auto", CalendarPrompt: true}); err != "" {
		t.Fatal(err)
	}
	cfg, err = config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Meetings.CalendarPrompt {
		t.Fatal("calendar_prompt should persist as on")
	}
}
