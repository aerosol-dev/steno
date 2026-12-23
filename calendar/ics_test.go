package calendar

import (
	"strings"
	"testing"
	"time"
)

const sampleICS = `BEGIN:VCALENDAR
VERSION:2.0
PRODID:-//test//EN
BEGIN:VEVENT
UID:standup
SUMMARY:Team standup
DTSTART;TZID=America/New_York:20261223T090000
DTEND;TZID=America/New_York:20261223T093000
LOCATION:https://meet.google.com/abc-defg-hij
DESCRIPTION:Daily sync
END:VEVENT
BEGIN:VEVENT
UID:review
SUMMARY:Folded summary that
  continues here
DTSTART:20261224T140000Z
DURATION:PT45M
END:VEVENT
BEGIN:VEVENT
UID:recurring
SUMMARY:Weekly sync
DTSTART:20261225T100000Z
RRULE:FREQ=WEEKLY
END:VEVENT
BEGIN:VEVENT
UID:cancelled
SUMMARY:Cancelled event
DTSTART:20261226T100000Z
STATUS:CANCELLED
END:VEVENT
END:VCALENDAR`

func TestParseEvents(t *testing.T) {
	events, skipped, err := Parse([]byte(sampleICS), Source{ID: "src", Label: "Work"})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || skipped != 2 {
		t.Fatalf("events=%d skipped=%d", len(events), skipped)
	}
	standup := events[0]
	if standup.Title != "Team standup" || standup.SourceLabel != "Work" {
		t.Fatalf("standup = %+v", standup)
	}
	if standup.JoinURL != "https://meet.google.com/abc-defg-hij" {
		t.Fatalf("join url = %q", standup.JoinURL)
	}
	if standup.Start.Location().String() != "America/New_York" {
		t.Fatalf("location = %s", standup.Start.Location())
	}
	if standup.End.Sub(standup.Start) != 30*time.Minute {
		t.Fatalf("duration = %s", standup.End.Sub(standup.Start))
	}
	review := events[1]
	if review.Title != "Folded summary that continues here" {
		t.Fatalf("folded title = %q", review.Title)
	}
	if review.End.Sub(review.Start) != 45*time.Minute {
		t.Fatalf("duration = %s", review.End.Sub(review.Start))
	}
}

func TestParseAllDayAndJoinFallback(t *testing.T) {
	ics := `BEGIN:VCALENDAR
BEGIN:VEVENT
UID:holiday
SUMMARY:Holiday
DTSTART;VALUE=DATE:20261225
DESCRIPTION:Join at https://zoom.us/j/12345
END:VEVENT
END:VCALENDAR`
	events, _, err := Parse([]byte(ics), Source{ID: "src", Label: "Home"})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	e := events[0]
	if !e.AllDay {
		t.Fatal("want all-day event")
	}
	if e.End.Sub(e.Start) != 24*time.Hour {
		t.Fatalf("all-day duration = %s", e.End.Sub(e.Start))
	}
	if e.JoinURL != "https://zoom.us/j/12345" {
		t.Fatalf("join = %q", e.JoinURL)
	}
}

func TestParseSkipsBadEvent(t *testing.T) {
	ics := `BEGIN:VCALENDAR
BEGIN:VEVENT
UID:bad
SUMMARY:No start
END:VEVENT
BEGIN:VEVENT
UID:good
SUMMARY:Good
DTSTART:20261223T100000Z
END:VEVENT
END:VCALENDAR`
	events, skipped, err := Parse([]byte(ics), Source{ID: "src", Label: "Work"})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || skipped != 1 || !strings.EqualFold(events[0].Title, "Good") {
		t.Fatalf("events=%+v skipped=%d", events, skipped)
	}
}

func TestParseDuration(t *testing.T) {
	cases := map[string]time.Duration{
		"PT1H":   time.Hour,
		"PT45M":  45 * time.Minute,
		"P1D":    24 * time.Hour,
		"P1DT2H": 26 * time.Hour,
		"PT30S":  30 * time.Second,
	}
	for in, want := range cases {
		got, ok := parseICSDuration(in)
		if !ok || got != want {
			t.Fatalf("parseICSDuration(%q) = %s, %v, want %s", in, got, ok, want)
		}
	}
	if _, ok := parseICSDuration("nope"); ok {
		t.Fatal("bad duration accepted")
	}
}
