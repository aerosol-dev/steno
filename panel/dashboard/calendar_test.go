package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"steno/calendar"
	"steno/config"
)

func TestCalendarRange(t *testing.T) {
	from, to := calendarRange(0, 0)
	if !to.After(from) || to.Sub(from) < 30*24*time.Hour {
		t.Fatalf("default range = %s to %s", from, to)
	}
	from, to = calendarRange(to.UnixMilli(), from.UnixMilli())
	if !to.After(from) {
		t.Fatalf("reversed range not fixed: %s to %s", from, to)
	}
}

func TestCalendarSourceLifecycle(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "work.ics")
	if err := os.WriteFile(path, []byte(`BEGIN:VCALENDAR
BEGIN:VEVENT
UID:one
SUMMARY:One
DTSTART:20261223T150000Z
END:VEVENT
END:VCALENDAR`), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	view := a.AddCalendarSource(CalendarSourceInput{Label: "Work", Kind: "ics_file", Location: path})
	if view.Error != "" || len(view.Sources) != 1 {
		t.Fatalf("add = %+v", view)
	}
	src := view.Sources[0]
	if !src.HasLocation || src.Label != "Work" || !src.Enabled {
		t.Fatalf("source = %+v", src)
	}
	view = a.UpdateCalendarSource(src.ID, "Job", false, "")
	if view.Error != "" || len(view.Sources) != 1 || view.Sources[0].Label != "Job" || view.Sources[0].Enabled {
		t.Fatalf("update = %+v", view)
	}
	view = a.RemoveCalendarSource(src.ID)
	if view.Error != "" || len(view.Sources) != 0 {
		t.Fatalf("remove = %+v", view)
	}
}

func TestCalendarUIStatic(t *testing.T) {
	html, err := os.ReadFile("frontend/dist/index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`data-page="calendar"`, `id="page-calendar"`, `id="calendarGrid"`,
		`id="calendarSourceList"`, `id="addCalendarSource"`, `id="calendarRefresh"`, `id="calendarDayPanel"`, `id="calendarDayList"`, `id="calendarDayClose"`, `id="calendarKindSelect"`, `id="calendarKindTrigger"`, `id="calendarKindList"`, `id="homeMeetingPanel"`, `id="homeMeetingJoin"`,
	} {
		if !strings.Contains(string(html), want) {
			t.Fatalf("calendar UI missing %q", want)
		}
	}
	js, err := os.ReadFile("frontend/dist/main.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"loadCalendar", "renderCalendarGrid", "renderCalendarSources",
		"AddCalendarSource", "UpdateCalendarSource", "RemoveCalendarSource",
		"RefreshCalendars", "renderCalendarDayPanel", "selectCalendarDay", "appendLinkified", "nextMeeting", "homeMeetingOpen",
	} {
		if !strings.Contains(string(js), want) {
			t.Fatalf("calendar script missing %q", want)
		}
	}
}

func TestNextCalendarEventAndPromptTitle(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "soon.ics")
	start := time.Now().Add(10 * time.Minute).UTC()
	body := fmt.Sprintf(`BEGIN:VCALENDAR
BEGIN:VEVENT
UID:soon
SUMMARY:Module 14 final exam
DTSTART:%s
DTEND:%s
END:VEVENT
END:VCALENDAR`, start.Format("20060102T150405Z"), start.Add(time.Hour).Format("20060102T150405Z"))
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.Calendar.Sources = []calendar.Source{{ID: "cal-1", Label: "Work", Kind: calendar.KindICSFile, Path: path, Enabled: true}}
	if err := config.Save("", cfg); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	if view := a.RefreshCalendars(0, 0); view.Error != "" {
		t.Fatal(view.Error)
	}
	ev := a.nextCalendarEvent(time.Now())
	if ev == nil || ev.Title != "Module 14 final exam" {
		t.Fatalf("next event = %+v", ev)
	}
	if got := a.calendarPromptTitle(time.Now()); got != "Module 14 final exam" {
		t.Fatalf("prompt title = %q", got)
	}
	if got := a.calendarPromptTitle(time.Now().Add(3 * time.Hour)); got != "" {
		t.Fatalf("far prompt title = %q, want empty", got)
	}
}

func TestNextEventPrefersTimedOverAllDay(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "mix.ics")
	now := time.Now()
	allStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local).UTC()
	timed := now.Add(5 * time.Minute).UTC()
	body := fmt.Sprintf(`BEGIN:VCALENDAR
BEGIN:VEVENT
UID:all1
SUMMARY:Out of office
DTSTART;VALUE=DATE:%s
DTEND;VALUE=DATE:%s
END:VEVENT
BEGIN:VEVENT
UID:timed1
SUMMARY:Module 14 final exam
DTSTART:%s
DTEND:%s
END:VEVENT
END:VCALENDAR`,
		allStart.Format("20060102"), allStart.AddDate(0, 0, 1).Format("20060102"),
		timed.Format("20060102T150405Z"), timed.Add(time.Hour).Format("20060102T150405Z"))
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.Calendar.Sources = []calendar.Source{{ID: "cal-1", Label: "Work", Kind: calendar.KindICSFile, Path: path, Enabled: true}}
	if err := config.Save("", cfg); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	if view := a.RefreshCalendars(0, 0); view.Error != "" {
		t.Fatal(view.Error)
	}
	ev := a.nextCalendarEvent(now)
	if ev == nil || ev.AllDay || ev.Title != "Module 14 final exam" {
		t.Fatalf("next event = %+v, want the timed exam", ev)
	}
	if got := a.calendarPromptTitle(now); got != "Module 14 final exam" {
		t.Fatalf("prompt title = %q, want the timed event title", got)
	}
	if got := a.calendarPromptTitle(timed.Add(time.Hour + 5*time.Minute)); got != "Module 14 final exam" {
		t.Fatalf("post-event prompt title = %q", got)
	}
	if got := a.calendarPromptTitle(timed.Add(time.Hour + 20*time.Minute)); got != "" {
		t.Fatalf("late prompt title = %q, want empty", got)
	}
}

func TestPromptTitleIgnoresAllDayOnly(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "allday.ics")
	now := time.Now()
	allStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local).UTC()
	body := fmt.Sprintf(`BEGIN:VCALENDAR
BEGIN:VEVENT
UID:all1
SUMMARY:Holiday
DTSTART;VALUE=DATE:%s
DTEND;VALUE=DATE:%s
END:VEVENT
END:VCALENDAR`,
		allStart.Format("20060102"), allStart.AddDate(0, 0, 1).Format("20060102"))
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.Calendar.Sources = []calendar.Source{{ID: "cal-1", Label: "Work", Kind: calendar.KindICSFile, Path: path, Enabled: true}}
	if err := config.Save("", cfg); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	if view := a.RefreshCalendars(0, 0); view.Error != "" {
		t.Fatal(view.Error)
	}
	if got := a.calendarPromptTitle(now); got != "" {
		t.Fatalf("prompt title = %q, want empty on an all-day-only day", got)
	}
	ev := a.nextCalendarEvent(now)
	if ev == nil || !ev.AllDay {
		t.Fatalf("next event = %+v, want the all-day fallback", ev)
	}
}

func TestTZIDWindowsNameMapsToIANA(t *testing.T) {
	body := "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:tz1\r\nSUMMARY:Outlook meeting\r\n" +
		"DTSTART;TZID=Eastern Standard Time:20260601T100000\r\n" +
		"DTEND;TZID=Eastern Standard Time:20260601T110000\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	events, skipped, tzfb, err := calendar.ParseResult([]byte(body), calendar.Source{ID: "s1", Kind: calendar.KindICSURL})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || skipped != 0 || tzfb != 0 {
		t.Fatalf("events=%d skipped=%d tzfb=%d", len(events), skipped, tzfb)
	}
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 6, 1, 10, 0, 0, 0, ny)
	if !events[0].Start.Equal(want) {
		t.Fatalf("start = %v, want %v", events[0].Start, want)
	}

	bodyBad := "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:tz2\r\nSUMMARY:Unknown zone\r\n" +
		"DTSTART;TZID=Made Up Zone:20260601T100000\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	_, _, tzfbBad, err := calendar.ParseResult([]byte(bodyBad), calendar.Source{ID: "s1", Kind: calendar.KindICSURL})
	if err != nil {
		t.Fatal(err)
	}
	if tzfbBad != 1 {
		t.Fatalf("tzfb = %d, want 1", tzfbBad)
	}
}
