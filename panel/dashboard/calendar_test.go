package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
		`id="calendarSourceList"`, `id="addCalendarSource"`, `id="calendarRefresh"`, `id="calendarDayPanel"`, `id="calendarDayList"`, `id="calendarDayClose"`,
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
		"RefreshCalendars", "renderCalendarDayPanel", "selectCalendarDay", "appendLinkified",
	} {
		if !strings.Contains(string(js), want) {
			t.Fatalf("calendar script missing %q", want)
		}
	}
}
