package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"steno/calendar"
	"steno/config"
	"steno/secrets"
)

// CalendarSourceInput is the add form payload.
type CalendarSourceInput struct {
	Label    string `json:"label"`
	Kind     string `json:"kind"`
	Location string `json:"location"`
	Color    string `json:"color,omitempty"`
}

// CalendarSourceView is one source plus its last sync state.
type CalendarSourceView struct {
	ID          string          `json:"id"`
	Label       string          `json:"label"`
	Kind        string          `json:"kind"`
	Path        string          `json:"path,omitempty"`
	Enabled     bool            `json:"enabled"`
	Color       string          `json:"color,omitempty"`
	HasLocation bool            `json:"hasLocation"`
	Status      calendar.Status `json:"status"`
}

// CalendarView is the Calendar page payload.
type CalendarView struct {
	Sources []CalendarSourceView `json:"sources"`
	Events  []calendar.Event     `json:"events"`
	Error   string               `json:"error,omitempty"`
}

func newCalendarID() string {
	var b [5]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("cal-%d", time.Now().UnixNano())
	}
	return "cal-" + hex.EncodeToString(b[:])
}

func (a *App) calendarLocation(src calendar.Source) (string, error) {
	if src.Kind == calendar.KindICSFile {
		if strings.TrimSpace(src.Path) == "" {
			return "", fmt.Errorf("calendar %q has no file path", src.Label)
		}
		return src.Path, nil
	}
	url, err := secrets.Get("calendar:" + src.ID)
	if err != nil || strings.TrimSpace(url) == "" {
		return "", fmt.Errorf("calendar %q has no saved URL, add it again", src.Label)
	}
	return url, nil
}

func (a *App) calendarManager() *calendar.Manager {
	a.calMu.Lock()
	defer a.calMu.Unlock()
	if a.calMgr != nil {
		return a.calMgr
	}
	cacheDir := ""
	if dir, err := config.DefaultDataDir(); err == nil {
		cacheDir = filepath.Join(dir, "calendar")
	}
	m := calendar.NewManager(calendar.Options{
		CacheDir: cacheDir,
		Location: a.calendarLocation,
	})
	if cfg, err := config.Load(""); err == nil {
		_ = m.SetSources(cfg.Calendar.Sources)
	}
	a.calMgr = m
	return m
}

func (a *App) startCalendarWatcher() {
	m := a.calendarManager()
	interval := 5 * time.Minute
	if cfg, err := config.Load(""); err == nil && cfg.Calendar.PollMinutes > 0 {
		interval = time.Duration(cfg.Calendar.PollMinutes) * time.Minute
	}
	go func() {
		a.refreshCalendars(m, 2*time.Minute)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-a.calStop:
				return
			case <-ticker.C:
				a.refreshCalendars(m, 2*time.Minute)
			}
		}
	}()
}

func (a *App) refreshCalendars(m *calendar.Manager, timeout time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	_ = m.Refresh(ctx)
}

// nextCalendarEvent returns the current or next event in the next week.
// Timed events win over a running all-day entry so the Home card shows the
// upcoming meeting, not a holiday.
func (a *App) nextCalendarEvent(at time.Time) *calendar.Event {
	m := a.calendarManager()
	events := m.Events(at.Add(-12*time.Hour), at.AddDate(0, 0, 7))
	var allDay *calendar.Event
	for i := range events {
		if !events[i].End.After(at) {
			continue
		}
		if events[i].AllDay {
			if allDay == nil {
				allDay = &events[i]
			}
			continue
		}
		return &events[i]
	}
	return allDay
}

// calendarPromptTitle is the calendar title to prefill a detected call.
// Only timed events count, running or within 15 minutes of either edge, so
// an unrelated call is not mislabeled and an all-day entry shadows nothing.
func (a *App) calendarPromptTitle(at time.Time) string {
	m := a.calendarManager()
	events := m.Events(at.Add(-12*time.Hour), at.AddDate(0, 0, 7))
	for i := range events {
		ev := events[i]
		if ev.AllDay || !ev.End.After(at.Add(-15*time.Minute)) {
			continue
		}
		if at.Before(ev.Start.Add(-15 * time.Minute)) {
			return ""
		}
		return ev.Title
	}
	return ""
}

func calendarRange(fromMS, toMS int64) (time.Time, time.Time) {
	now := time.Now()
	if fromMS == 0 && toMS == 0 {
		return now.AddDate(0, 0, -7), now.AddDate(0, 0, 30)
	}
	from := time.UnixMilli(fromMS)
	to := time.UnixMilli(toMS)
	if to.Before(from) {
		from, to = to, from
	}
	if to.Sub(from) > 400*24*time.Hour {
		to = from.Add(400 * 24 * time.Hour)
	}
	return from, to
}

// Calendar returns sources, their sync state and events in the range.
func (a *App) Calendar(fromMS, toMS int64) CalendarView {
	m := a.calendarManager()
	from, to := calendarRange(fromMS, toMS)
	status := map[string]calendar.Status{}
	for _, st := range m.Statuses() {
		status[st.SourceID] = st
	}
	view := CalendarView{Events: m.Events(from, to)}
	for _, src := range m.Sources() {
		has := src.Kind == calendar.KindICSFile && src.Path != ""
		if !has {
			if url, err := secrets.Get("calendar:" + src.ID); err == nil && strings.TrimSpace(url) != "" {
				has = true
			}
		}
		view.Sources = append(view.Sources, CalendarSourceView{
			ID: src.ID, Label: src.Label, Kind: string(src.Kind), Path: src.Path,
			Enabled: src.Enabled, Color: src.Color, HasLocation: has, Status: status[src.ID],
		})
	}
	if view.Events == nil {
		view.Events = []calendar.Event{}
	}
	if view.Sources == nil {
		view.Sources = []CalendarSourceView{}
	}
	return view
}

// RefreshCalendars fetches every enabled source now and returns the view
// for the given range so the open month does not lose its events.
func (a *App) RefreshCalendars(fromMS, toMS int64) CalendarView {
	m := a.calendarManager()
	a.refreshCalendars(m, 90*time.Second)
	return a.Calendar(fromMS, toMS)
}

func (a *App) saveCalendarConfig(cfg *config.Config) error {
	if err := config.Save("", cfg); err != nil {
		return err
	}
	return a.calendarManager().SetSources(cfg.Calendar.Sources)
}

// AddCalendarSource stores a new source. URL values go to the keyring.
func (a *App) AddCalendarSource(in CalendarSourceInput) CalendarView {
	kind := calendar.SourceKind(strings.TrimSpace(in.Kind))
	location := strings.TrimSpace(in.Location)
	label := strings.TrimSpace(in.Label)
	if label == "" {
		label = "Calendar"
	}
	if location == "" {
		return CalendarView{Error: "Calendar URL or file path is required."}
	}
	cfg, err := config.Load("")
	if err != nil {
		return CalendarView{Error: err.Error()}
	}
	id := newCalendarID()
	src := calendar.Source{ID: id, Label: label, Kind: kind, Enabled: true, Color: strings.TrimSpace(in.Color)}
	switch kind {
	case calendar.KindICSURL:
		if err := secrets.Set("calendar:"+id, location); err != nil {
			return CalendarView{Error: "Could not save the calendar URL: " + err.Error()}
		}
	case calendar.KindICSFile:
		src.Path = location
	default:
		return CalendarView{Error: "Choose a calendar URL or file."}
	}
	cfg.Calendar.Sources = append(cfg.Calendar.Sources, src)
	if err := a.saveCalendarConfig(cfg); err != nil {
		if kind == calendar.KindICSURL {
			_ = secrets.Delete("calendar:" + id)
		}
		return CalendarView{Error: err.Error()}
	}
	return a.Calendar(0, 0)
}

// UpdateCalendarSource edits the label, enabled state or colour.
func (a *App) UpdateCalendarSource(id, label string, enabled bool, color string) CalendarView {
	cfg, err := config.Load("")
	if err != nil {
		return CalendarView{Error: err.Error()}
	}
	found := false
	for i := range cfg.Calendar.Sources {
		if cfg.Calendar.Sources[i].ID != id {
			continue
		}
		cfg.Calendar.Sources[i].Label = strings.TrimSpace(label)
		cfg.Calendar.Sources[i].Enabled = enabled
		cfg.Calendar.Sources[i].Color = strings.TrimSpace(color)
		found = true
		break
	}
	if !found {
		return CalendarView{Error: "Calendar not found."}
	}
	if err := a.saveCalendarConfig(cfg); err != nil {
		return CalendarView{Error: err.Error()}
	}
	return a.Calendar(0, 0)
}

// RemoveCalendarSource deletes the config entry, its keyring secret and its
// cache.
func (a *App) RemoveCalendarSource(id string) CalendarView {
	cfg, err := config.Load("")
	if err != nil {
		return CalendarView{Error: err.Error()}
	}
	next := cfg.Calendar.Sources[:0]
	var removed *calendar.Source
	for _, src := range cfg.Calendar.Sources {
		if src.ID == id {
			removed = &src
			continue
		}
		next = append(next, src)
	}
	if removed == nil {
		return CalendarView{Error: "Calendar not found."}
	}
	cfg.Calendar.Sources = next
	if err := a.saveCalendarConfig(cfg); err != nil {
		return CalendarView{Error: err.Error()}
	}
	if removed.Kind == calendar.KindICSURL {
		if err := secrets.Delete("calendar:" + id); err != nil {
			return CalendarView{Error: "Calendar removed, but its saved URL could not be deleted: " + err.Error()}
		}
	}
	return a.Calendar(0, 0)
}
