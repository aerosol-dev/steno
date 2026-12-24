// Package calendar reads local and subscribed calendar sources for meeting
// awareness. It never uploads calendar data.
package calendar

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// SourceKind is where a calendar source comes from.
type SourceKind string

const (
	// KindICSURL is a subscribed ICS address. The URL itself is a secret and
	// lives in the OS keyring, not in config.
	KindICSURL SourceKind = "ics_url"
	// KindICSFile is a local .ics file.
	KindICSFile SourceKind = "ics_file"
)

// Source is one configured calendar.
type Source struct {
	ID      string     `json:"id"`
	Label   string     `json:"label"`
	Kind    SourceKind `json:"kind"`
	Path    string     `json:"path,omitempty"`
	Enabled bool       `json:"enabled"`
	Color   string     `json:"color,omitempty"`
}

// Event is one calendar event after parsing.
type Event struct {
	ID          string    `json:"id"`
	SourceID    string    `json:"sourceId"`
	SourceLabel string    `json:"sourceLabel"`
	Title       string    `json:"title"`
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	AllDay      bool      `json:"allDay"`
	Location    string    `json:"location,omitempty"`
	JoinURL     string    `json:"joinUrl,omitempty"`
	Description string    `json:"description,omitempty"`
	UID         string    `json:"uid,omitempty"`
}

// Status is the last sync result for one source.
type Status struct {
	SourceID         string    `json:"sourceId"`
	LastSync         time.Time `json:"lastSync"`
	Error            string    `json:"error,omitempty"`
	Events           int       `json:"events"`
	SkippedRecurring int       `json:"skippedRecurring"`
	TZFallbacks      int       `json:"tzFallbacks,omitempty"`
}

var sourceIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// NormalizeSources trims labels and paths, validates ids and kinds and
// rejects duplicate ids. It returns a new slice.
func NormalizeSources(in []Source) ([]Source, error) {
	out := make([]Source, 0, len(in))
	seen := map[string]bool{}
	for _, raw := range in {
		src := raw
		src.ID = strings.TrimSpace(src.ID)
		src.Label = strings.TrimSpace(src.Label)
		src.Path = strings.TrimSpace(src.Path)
		src.Color = strings.TrimSpace(src.Color)
		if src.ID == "" {
			return nil, fmt.Errorf("calendar: source id required")
		}
		if !sourceIDPattern.MatchString(src.ID) {
			return nil, fmt.Errorf("calendar: invalid source id %q", src.ID)
		}
		if seen[src.ID] {
			return nil, fmt.Errorf("calendar: duplicate source id %q", src.ID)
		}
		seen[src.ID] = true
		switch src.Kind {
		case KindICSURL:
			src.Path = ""
		case KindICSFile:
			if src.Path == "" {
				return nil, fmt.Errorf("calendar: source %q needs a file path", src.ID)
			}
		default:
			return nil, fmt.Errorf("calendar: source %q has unknown kind %q", src.ID, src.Kind)
		}
		if src.Label == "" {
			src.Label = "Calendar"
		}
		out = append(out, src)
	}
	return out, nil
}
