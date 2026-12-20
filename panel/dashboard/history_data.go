package main

import (
	"context"

	"steno/history"
	"steno/store"
)

// HistoryListResult is the History page list payload.
type HistoryListResult struct {
	Dictations []store.DictationListItem `json:"dictations"`
	Error      string                    `json:"error,omitempty"`
}

// HistoryDetailResult is one saved dictation with its segment.
type HistoryDetailResult struct {
	Detail *store.SessionDetail `json:"detail,omitempty"`
	Error  string               `json:"error,omitempty"`
}

// ListHistory returns completed dictations newest first with optional
// case-insensitive search over title, cleaned text and raw text.
func (a *App) ListHistory(query string, limit int) HistoryListResult {
	st, err := a.openStore()
	if err != nil {
		return HistoryListResult{Error: err.Error()}
	}
	list, err := history.ListDictations(context.Background(), st, query, limit)
	if err != nil {
		return HistoryListResult{Error: err.Error()}
	}
	if list == nil {
		list = []store.DictationListItem{}
	}
	return HistoryListResult{Dictations: list}
}

// GetHistory returns one saved dictation detail, rejecting meeting ids.
func (a *App) GetHistory(id string) HistoryDetailResult {
	st, err := a.openStore()
	if err != nil {
		return HistoryDetailResult{Error: err.Error()}
	}
	detail, err := history.GetDictation(context.Background(), st, id)
	if err != nil {
		return HistoryDetailResult{Error: err.Error()}
	}
	return HistoryDetailResult{Detail: &detail}
}

// DeleteHistory removes one dictation row (segment cascades), rejecting
// meeting ids.
func (a *App) DeleteHistory(id string) string {
	st, err := a.openStore()
	if err != nil {
		return err.Error()
	}
	if err := history.DeleteDictation(context.Background(), st, id); err != nil {
		return err.Error()
	}
	return ""
}
