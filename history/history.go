// Package history routes completed dictations to local History storage or
// the optional cloud history sink. Local-first: cloud failures fall back to
// a local row marked pending so nothing is lost while offline.
package history

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"steno/config"
	"steno/store"
)

// Outcome says where a completed dictation was saved.
type Outcome string

const (
	OutcomeOff           Outcome = "off"
	OutcomeLocal         Outcome = "local"
	OutcomeCloud         Outcome = "cloud"
	OutcomeLocalFallback Outcome = "local-fallback"
)

// ErrCloudNotConfigured is returned by the cloud stub until real cloud
// history sync is wired.
var ErrCloudNotConfigured = errors.New("history: cloud sync not configured")

// ErrNotDictation is returned when a History binding receives a meeting id.
var ErrNotDictation = errors.New("history: session is not a dictation")

// CloudSaver is the cloud history seam. A future Ingest client replaces
// StubCloudSaver without changing the dictation save path or UI settings.
type CloudSaver interface {
	SaveDictation(ctx context.Context, in store.DictationInput) error
}

// StubCloudSaver reports cloud unavailable so cloud mode falls back locally.
type StubCloudSaver struct{}

func (StubCloudSaver) SaveDictation(context.Context, store.DictationInput) error {
	return ErrCloudNotConfigured
}

// DefaultTitle is the saved History title for a dictation started at t.
func DefaultTitle(t time.Time) string {
	if t.IsZero() {
		t = time.Now()
	}
	return "Dictation " + t.Format("2006-01-02 15:04")
}

// SaveDictation applies cfg.History.Mode. Off discards, local saves locally,
// cloud tries cloud first and falls back to a pending local row on any cloud
// error. A successful cloud save does not create a local row.
func SaveDictation(ctx context.Context, st *store.Store, cfg *config.Config, in store.DictationInput, cloud CloudSaver) (Outcome, error) {
	mode := "local"
	if cfg != nil {
		if m := strings.ToLower(strings.TrimSpace(cfg.History.Mode)); m != "" {
			mode = m
		}
	}
	switch mode {
	case "off":
		return OutcomeOff, nil
	case "local":
		if st == nil {
			return "", errors.New("history: store required")
		}
		in.SyncState = store.SyncNone
		if _, err := st.SaveDictation(ctx, in); err != nil {
			return "", err
		}
		return OutcomeLocal, nil
	case "cloud":
		if cloud == nil {
			cloud = StubCloudSaver{}
		}
		if err := cloud.SaveDictation(ctx, in); err == nil {
			return OutcomeCloud, nil
		}
		if st == nil {
			return "", errors.New("history: store required for cloud fallback")
		}
		in.SyncState = store.SyncPending
		if _, err := st.SaveDictation(ctx, in); err != nil {
			return OutcomeLocalFallback, fmt.Errorf("history: cloud failed and local fallback failed: %w", err)
		}
		return OutcomeLocalFallback, nil
	default:
		return "", fmt.Errorf("history: invalid mode %q", mode)
	}
}

// ListDictations returns completed dictations newest first with optional
// case-insensitive search over title, cleaned text and raw text.
func ListDictations(ctx context.Context, st *store.Store, query string, limit int) ([]store.DictationListItem, error) {
	if st == nil {
		return nil, errors.New("history: store required")
	}
	return st.ListDictations(ctx, query, limit)
}

// GetDictation returns one dictation detail, rejecting non-dictation rows.
func GetDictation(ctx context.Context, st *store.Store, id string) (store.SessionDetail, error) {
	if st == nil {
		return store.SessionDetail{}, errors.New("history: store required")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return store.SessionDetail{}, errors.New("history: dictation id required")
	}
	detail, err := st.GetSession(ctx, id)
	if err != nil {
		return store.SessionDetail{}, err
	}
	if detail.Kind != store.KindDictation {
		return store.SessionDetail{}, ErrNotDictation
	}
	return detail, nil
}

// DeleteDictation removes one dictation row (segment cascades), rejecting
// non-dictation rows so Meetings cannot be deleted through History.
func DeleteDictation(ctx context.Context, st *store.Store, id string) error {
	if st == nil {
		return errors.New("history: store required")
	}
	if _, err := GetDictation(ctx, st, id); err != nil {
		return err
	}
	return st.DeleteSession(ctx, strings.TrimSpace(id))
}
