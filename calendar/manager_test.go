package calendar

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func writeICS(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestManagerMergesSourcesAndUsesConditionalFetch(t *testing.T) {
	dir := t.TempDir()
	filePath := writeICS(t, dir, "local.ics", `BEGIN:VCALENDAR
BEGIN:VEVENT
UID:shared
SUMMARY:Shared from file
DTSTART:20261223T150000Z
END:VEVENT
BEGIN:VEVENT
UID:file-only
SUMMARY:File only
DTSTART:20261223T160000Z
END:VEVENT
END:VCALENDAR`)

	var requests atomic.Int32
	var sawConditional atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("If-None-Match") == `"v1"` {
			sawConditional.Store(true)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write([]byte(`BEGIN:VCALENDAR
BEGIN:VEVENT
UID:shared
SUMMARY:Shared from URL
DTSTART:20261223T150000Z
END:VEVENT
BEGIN:VEVENT
UID:url-only
SUMMARY:URL only
DTSTART:20261223T170000Z
END:VEVENT
END:VCALENDAR`))
	}))
	defer server.Close()

	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	m := NewManager(Options{
		CacheDir: filepath.Join(dir, "cache"),
		Now:      func() time.Time { return now },
		Location: func(src Source) (string, error) {
			if src.Kind == KindICSFile {
				return filePath, nil
			}
			return server.URL, nil
		},
	})
	if err := m.SetSources([]Source{
		{ID: "file", Label: "File", Kind: KindICSFile, Path: filePath, Enabled: true},
		{ID: "url", Label: "URL", Kind: KindICSURL, Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	statuses := m.Refresh(context.Background())
	if len(statuses) != 2 {
		t.Fatalf("statuses = %+v", statuses)
	}
	for _, st := range statuses {
		if st.Error != "" {
			t.Fatalf("status %s error = %s", st.SourceID, st.Error)
		}
	}
	from := now.Add(-24 * time.Hour)
	to := now.Add(24 * time.Hour)
	events := m.Events(from, to)
	if len(events) != 3 {
		t.Fatalf("events = %+v, want 3 after dedupe", events)
	}
	if events[0].SourceLabel != "File" {
		t.Fatalf("first source = %q, want File", events[0].SourceLabel)
	}

	if statuses := m.Refresh(context.Background()); statuses[1].Error != "" {
		t.Fatalf("second refresh error = %s", statuses[1].Error)
	}
	if requests.Load() < 2 || !sawConditional.Load() {
		t.Fatalf("requests=%d conditional=%v", requests.Load(), sawConditional.Load())
	}
	if events := m.Events(from, to); len(events) != 3 {
		t.Fatalf("events after 304 = %+v", events)
	}
}

func TestManagerKeepsEventsOnFailure(t *testing.T) {
	dir := t.TempDir()
	filePath := writeICS(t, dir, "local.ics", `BEGIN:VCALENDAR
BEGIN:VEVENT
UID:one
SUMMARY:One
DTSTART:20261223T150000Z
END:VEVENT
END:VCALENDAR`)
	m := NewManager(Options{
		CacheDir: filepath.Join(dir, "cache"),
		Location: func(Source) (string, error) { return filePath, nil },
	})
	if err := m.SetSources([]Source{{ID: "file", Label: "File", Kind: KindICSFile, Path: filePath, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	m.Refresh(context.Background())
	if err := os.Remove(filePath); err != nil {
		t.Fatal(err)
	}
	statuses := m.Refresh(context.Background())
	if len(statuses) != 1 || statuses[0].Error == "" {
		t.Fatalf("statuses = %+v, want an error", statuses)
	}
	if events := m.Events(time.Time{}, time.Now().Add(100*time.Hour)); len(events) != 1 {
		t.Fatalf("events after failure = %+v, want the last good parse", events)
	}
}

func TestManagerLoadsCacheBeforeRefresh(t *testing.T) {
	dir := t.TempDir()
	filePath := writeICS(t, dir, "local.ics", `BEGIN:VCALENDAR
BEGIN:VEVENT
UID:cached
SUMMARY:Cached
DTSTART:20261223T150000Z
END:VEVENT
END:VCALENDAR`)
	cache := filepath.Join(dir, "cache")
	first := NewManager(Options{
		CacheDir: cache,
		Location: func(Source) (string, error) { return filePath, nil },
	})
	if err := first.SetSources([]Source{{ID: "file", Label: "File", Kind: KindICSFile, Path: filePath, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	first.Refresh(context.Background())

	second := NewManager(Options{
		CacheDir: cache,
		Location: func(Source) (string, error) { return "", errors.New("offline") },
	})
	if err := second.SetSources([]Source{{ID: "file", Label: "File", Kind: KindICSFile, Path: filePath, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	if events := second.Events(time.Time{}, time.Now().Add(100*time.Hour)); len(events) != 1 || events[0].Title != "Cached" {
		t.Fatalf("events from cache = %+v", events)
	}
}

func TestManagerDropsEventsOutsideWindow(t *testing.T) {
	dir := t.TempDir()
	// The manager clock is pinned to Dec 23, 2026, so the old event ended
	// 20 weeks back and the fresh one is next week.
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	oldEnd := now.AddDate(0, 0, -7*20)
	fresh := now.AddDate(0, 0, 7)
	body := fmt.Sprintf(`BEGIN:VCALENDAR
BEGIN:VEVENT
UID:old
SUMMARY:Last term
DTSTART:%s
DTEND:%s
END:VEVENT
BEGIN:VEVENT
UID:fresh
SUMMARY:Next week sync
DTSTART:%s
DTEND:%s
END:VEVENT
END:VCALENDAR`,
		oldEnd.Add(-1*time.Hour).UTC().Format("20060102T150405Z"), oldEnd.UTC().Format("20060102T150405Z"),
		fresh.UTC().Format("20060102T150405Z"), fresh.Add(1*time.Hour).UTC().Format("20060102T150405Z"))
	filePath := writeICS(t, dir, "terms.ics", body)
	m := NewManager(Options{
		CacheDir: filepath.Join(dir, "cache"),
		Now:      func() time.Time { return now },
		Location: func(Source) (string, error) { return filePath, nil },
	})
	if err := m.SetSources([]Source{{ID: "terms", Label: "Terms", Kind: KindICSFile, Path: filePath, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	m.Refresh(context.Background())
	events := m.Events(now.AddDate(0, 0, -7*16), now.AddDate(0, 0, 14))
	if len(events) != 1 || events[0].Title != "Next week sync" {
		t.Fatalf("events = %+v, want only the fresh one", events)
	}
	if st := m.Statuses()[0]; st.Events != 1 {
		t.Fatalf("status events = %d, want 1", st.Events)
	}
	// A reload from cache applies the same window.
	m2 := NewManager(Options{
		CacheDir: filepath.Join(dir, "cache"),
		Now:      func() time.Time { return now },
		Location: func(Source) (string, error) { return filePath, nil },
	})
	if err := m2.SetSources([]Source{{ID: "terms", Label: "Terms", Kind: KindICSFile, Path: filePath, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	events2 := m2.Events(now.AddDate(0, 0, -7*16), now.AddDate(0, 0, 14))
	if len(events2) != 1 || events2[0].Title != "Next week sync" {
		t.Fatalf("cached events = %+v, want only the fresh one", events2)
	}
}
