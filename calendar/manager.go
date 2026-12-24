package calendar

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"steno/internal/atomicfile"
	"strings"
	"sync"
	"time"
)

// LocationFunc resolves where a source is read from. URL sources keep their
// address in the OS keyring, so the manager never stores it on disk.
type LocationFunc func(Source) (string, error)

// Options configure a Manager.
type Options struct {
	CacheDir string
	Location LocationFunc
	Client   *http.Client
	Now      func() time.Time
}

// eventWindowWeeks is how far back the current week the manager still
// surfaces events. Older term calendars would otherwise ship hundreds of
// stale events into memory and the UI.
const eventWindowWeeks = 15

// recentEvents drops events that ended more than eventWindowWeeks before
// the current week.
func recentEvents(events []Event, now time.Time) []Event {
	cutoff := now.AddDate(0, 0, -7*eventWindowWeeks)
	out := make([]Event, 0, len(events))
	for _, ev := range events {
		if ev.End.After(cutoff) {
			out = append(out, ev)
		}
	}
	return out
}

type cacheMeta struct {
	ETag         string    `json:"etag,omitempty"`
	LastModified string    `json:"lastModified,omitempty"`
	LastSync     time.Time `json:"lastSync,omitempty"`
}

// Manager keeps parsed events for all sources and refreshes them.
type Manager struct {
	mu        sync.Mutex
	refreshMu sync.Mutex
	opts      Options
	sources   []Source
	events    []Event
	bySource  map[string][]Event
	status    map[string]Status
}

// NewManager builds a manager. CacheDir may be empty to disable disk cache.
func NewManager(opts Options) *Manager {
	if opts.Client == nil {
		opts.Client = &http.Client{Timeout: 20 * time.Second}
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Manager{
		opts:     opts,
		bySource: map[string][]Event{},
		status:   map[string]Status{},
	}
}

// SetSources replaces the configured sources, loads cached bodies and drops
// cache files for removed ids.
func (m *Manager) SetSources(in []Source) error {
	norm, err := NormalizeSources(in)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	next := map[string]bool{}
	for _, src := range norm {
		next[src.ID] = true
	}
	for _, old := range m.sources {
		if next[old.ID] {
			continue
		}
		delete(m.bySource, old.ID)
		delete(m.status, old.ID)
		m.removeCache(old.ID)
	}
	m.sources = norm
	for _, src := range norm {
		if !src.Enabled {
			continue
		}
		if events, skipped, tzfb, meta, err := m.readCache(src); err == nil {
			m.bySource[src.ID] = events
			m.status[src.ID] = Status{
				SourceID:         src.ID,
				LastSync:         meta.LastSync,
				Events:           len(events),
				SkippedRecurring: skipped,
				TZFallbacks:      tzfb,
			}
		}
	}
	m.rebuildLocked()
	return nil
}

// Sources returns a copy of the configured sources.
func (m *Manager) Sources() []Source {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Source(nil), m.sources...)
}

// Events returns events overlapping [from, to], sorted by start.
func (m *Manager) Events(from, to time.Time) []Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Event, 0)
	for _, event := range m.events {
		if event.End.Before(from) || event.Start.After(to) {
			continue
		}
		out = append(out, event)
	}
	return out
}

// Statuses returns one status per source in source order.
func (m *Manager) Statuses() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Status, 0, len(m.sources))
	for _, src := range m.sources {
		st := m.status[src.ID]
		st.SourceID = src.ID
		out = append(out, st)
	}
	return out
}

func (m *Manager) metaPath(id string) (string, string) {
	if m.opts.CacheDir == "" {
		return "", ""
	}
	return filepath.Join(m.opts.CacheDir, id+".ics"), filepath.Join(m.opts.CacheDir, id+".json")
}

func (m *Manager) removeCache(id string) {
	body, meta := m.metaPath(id)
	if body == "" {
		return
	}
	_ = os.Remove(body)
	_ = os.Remove(meta)
}

func readMeta(path string) cacheMeta {
	var meta cacheMeta
	if path == "" {
		return meta
	}
	buf, err := os.ReadFile(path)
	if err != nil {
		return meta
	}
	_ = json.Unmarshal(buf, &meta)
	return meta
}

func (m *Manager) readCache(src Source) ([]Event, int, int, cacheMeta, error) {
	bodyPath, metaPath := m.metaPath(src.ID)
	if bodyPath == "" {
		return nil, 0, 0, cacheMeta{}, os.ErrNotExist
	}
	body, err := os.ReadFile(bodyPath)
	if err != nil {
		return nil, 0, 0, cacheMeta{}, err
	}
	events, skipped, tzfb, err := ParseResult(body, src)
	if err != nil {
		return nil, 0, 0, cacheMeta{}, err
	}
	return recentEvents(events, m.opts.Now()), skipped, tzfb, readMeta(metaPath), nil
}

// Refresh fetches every enabled source. A failing source keeps its previous
// events and records the error.
func (m *Manager) Refresh(ctx context.Context) []Status {
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	m.mu.Lock()
	sources := append([]Source(nil), m.sources...)
	m.mu.Unlock()

	for _, src := range sources {
		if !src.Enabled {
			continue
		}
		ectx, cancel := context.WithTimeout(ctx, 20*time.Second)
		events, skipped, tzfb, lastSync, err := m.refreshSource(ectx, src)
		cancel()
		m.mu.Lock()
		st := m.status[src.ID]
		st.SourceID = src.ID
		if err != nil {
			st.Error = err.Error()
		} else {
			m.bySource[src.ID] = events
			st = Status{SourceID: src.ID, LastSync: lastSync, Events: len(events), SkippedRecurring: skipped, TZFallbacks: tzfb}
		}
		m.status[src.ID] = st
		m.mu.Unlock()
	}
	m.mu.Lock()
	m.rebuildLocked()
	m.mu.Unlock()
	return m.Statuses()
}

func (m *Manager) refreshSource(ctx context.Context, src Source) ([]Event, int, int, time.Time, error) {
	if m.opts.Location == nil {
		return nil, 0, 0, time.Time{}, fmt.Errorf("calendar: no location resolver")
	}
	loc, err := m.opts.Location(src)
	if err != nil {
		return nil, 0, 0, time.Time{}, err
	}
	bodyPath, metaPath := m.metaPath(src.ID)
	meta := readMeta(metaPath)
	now := m.opts.Now()

	switch src.Kind {
	case KindICSFile:
		body, err := os.ReadFile(loc)
		if err != nil {
			return nil, 0, 0, meta.LastSync, err
		}
		events, skipped, tzfb, err := ParseResult(body, src)
		if err != nil {
			return nil, 0, 0, meta.LastSync, err
		}
		events = recentEvents(events, now)
		if bodyPath != "" {
			if err := atomicfile.Write(bodyPath, body); err != nil {
				return nil, 0, 0, meta.LastSync, err
			}
			meta = cacheMeta{LastSync: now}
			if buf, err := json.Marshal(meta); err == nil {
				_ = atomicfile.Write(metaPath, buf)
			}
		}
		return events, skipped, tzfb, now, nil

	case KindICSURL:
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, loc, nil)
		if err != nil {
			return nil, 0, 0, meta.LastSync, err
		}
		req.Header.Set("User-Agent", "steno-calendar/1.0")
		if bodyPath != "" {
			if _, err := os.Stat(bodyPath); err == nil {
				if meta.ETag != "" {
					req.Header.Set("If-None-Match", meta.ETag)
				}
				if meta.LastModified != "" {
					req.Header.Set("If-Modified-Since", meta.LastModified)
				}
			}
		}
		resp, err := m.opts.Client.Do(req)
		if err != nil {
			return nil, 0, 0, meta.LastSync, err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode == http.StatusNotModified {
			events, skipped, tzfb, cachedMeta, err := m.readCache(src)
			if err != nil {
				return nil, 0, 0, meta.LastSync, fmt.Errorf("calendar: not modified but no cache: %w", err)
			}
			return events, skipped, tzfb, cachedMeta.LastSync, nil
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, 0, 0, meta.LastSync, fmt.Errorf("calendar: %s returned %s", src.Label, resp.Status)
		}
		const maxBody = 20 << 20
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
		if err != nil {
			return nil, 0, 0, meta.LastSync, err
		}
		if len(body) > maxBody {
			return nil, 0, 0, meta.LastSync, fmt.Errorf("calendar: %s is larger than 20 MB", src.Label)
		}
		events, skipped, tzfb, err := ParseResult(body, src)
		if err != nil {
			return nil, 0, 0, meta.LastSync, err
		}
		events = recentEvents(events, now)
		if bodyPath != "" {
			if err := atomicfile.Write(bodyPath, body); err != nil {
				return nil, 0, 0, meta.LastSync, err
			}
			meta = cacheMeta{
				ETag:         resp.Header.Get("ETag"),
				LastModified: resp.Header.Get("Last-Modified"),
				LastSync:     now,
			}
			if buf, err := json.Marshal(meta); err == nil {
				_ = atomicfile.Write(metaPath, buf)
			}
		}
		return events, skipped, tzfb, now, nil
	}
	return nil, 0, 0, meta.LastSync, fmt.Errorf("calendar: unknown source kind %q", src.Kind)
}

func (m *Manager) rebuildLocked() {
	var merged []Event
	seen := map[string]bool{}
	for _, src := range m.sources {
		if !src.Enabled {
			continue
		}
		for _, event := range m.bySource[src.ID] {
			key := strings.ToLower(event.UID) + "|" + event.Start.UTC().Format(time.RFC3339)
			if event.UID == "" {
				key = strings.ToLower(event.Title) + "|" + event.Start.UTC().Format(time.RFC3339)
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			merged = append(merged, event)
		}
	}
	sort.SliceStable(merged, func(i, j int) bool {
		return merged[i].Start.Before(merged[j].Start)
	})
	m.events = merged
}
