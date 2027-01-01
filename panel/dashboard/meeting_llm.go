package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"steno/config"
	"steno/llm"
	"steno/meetings"
	"steno/secrets"
	"steno/store"
)

// MeetingNotesResult is the manual notes generation response.
type MeetingNotesResult struct {
	Notes string `json:"notes,omitempty"`
	Error string `json:"error,omitempty"`
}

func meetingLLMCompleter(cfg *config.Config) (meetings.CompleteFunc, error) {
	name := cleanupProfileName(cfg)
	if name == "" {
		return nil, fmt.Errorf("no AI provider. Set one up in Settings > AI cleanup")
	}
	p, ok := cfg.LLMByKey(name)
	if !ok || strings.TrimSpace(p.URL) == "" || strings.TrimSpace(p.Model) == "" {
		return nil, fmt.Errorf("no AI provider. Set one up in Settings > AI cleanup")
	}
	key := ""
	if p.KeyEnv != "" {
		key = os.Getenv(p.KeyEnv)
	}
	if key == "" {
		if k, err := secrets.Get("llm:" + p.Name); err == nil {
			key = k
		}
	}
	if key == "" && p.KeyRequired() {
		return nil, fmt.Errorf("no API key for %q. Add it in Settings > AI cleanup", p.Name)
	}
	return func(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
		return llm.CompleteWithHeaders(ctx, p.URL, p.Model, key, p.Headers, systemPrompt, userPrompt)
	}, nil
}

// applyMeetingLLM runs optional transcript cleanup and notes generation
// over a saved meeting. Errors are non-fatal and return a short notice so
// the raw transcript remains the source of truth.
func (a *App) applyMeetingLLM(ctx context.Context, st *store.Store, id string, cfg *config.Config) string {
	if cfg == nil || (!cfg.Meetings.CleanupEnabled && !cfg.Meetings.NotesEnabled) {
		return ""
	}
	detail, err := st.GetSession(ctx, id)
	if err != nil || len(detail.Segments) == 0 {
		return ""
	}
	complete, err := meetingLLMCompleter(cfg)
	if err != nil {
		return "AI cleanup skipped: " + err.Error()
	}
	llmCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	var notices []string
	if cfg.Meetings.CleanupEnabled {
		a.emitMeetingProgress("ai_cleanup")
		cleaned, cerr := meetings.CleanSegments(llmCtx, complete, detail.Segments, cfg.Cleanup.Style)
		if cerr != nil {
			notices = append(notices, "cleanup skipped: "+llm.DescribeError(cerr))
		} else if rerr := st.ReplaceSegments(ctx, id, cleaned); rerr != nil {
			notices = append(notices, "cleanup save failed: "+rerr.Error())
		} else {
			detail.Segments = cleaned
		}
	}
	if cfg.Meetings.NotesEnabled {
		a.emitMeetingProgress("ai_notes")
		notes, nerr := meetings.Notes(llmCtx, complete, detail)
		if nerr != nil {
			notices = append(notices, "notes skipped: "+llm.DescribeError(nerr))
		} else if serr := st.SetSessionNotes(ctx, id, notes); serr != nil {
			notices = append(notices, "notes save failed: "+serr.Error())
		}
	}
	return strings.Join(notices, ", ")
}

// GenerateMeetingNotes regenerates and stores notes for one saved meeting
// using the shared LLM profile. Manual actions are explicit opt-in even
// when automatic notes are disabled.
func (a *App) GenerateMeetingNotes(id string) MeetingNotesResult {
	id = strings.TrimSpace(id)
	if id == "" {
		return MeetingNotesResult{Error: "meeting id required"}
	}
	st, err := a.openStore()
	if err != nil {
		return MeetingNotesResult{Error: err.Error()}
	}
	ctx := context.Background()
	detail, err := st.GetSession(ctx, id)
	if err != nil {
		return MeetingNotesResult{Error: err.Error()}
	}
	if detail.Kind != store.KindMeeting {
		return MeetingNotesResult{Error: "session is not a meeting"}
	}
	cfg, err := config.Load("")
	if err != nil {
		return MeetingNotesResult{Error: err.Error()}
	}
	complete, err := meetingLLMCompleter(cfg)
	if err != nil {
		return MeetingNotesResult{Error: err.Error()}
	}
	llmCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	notes, err := meetings.Notes(llmCtx, complete, detail)
	if err != nil {
		return MeetingNotesResult{Error: llm.DescribeError(err)}
	}
	if err := st.SetSessionNotes(ctx, id, notes); err != nil {
		return MeetingNotesResult{Error: err.Error()}
	}
	return MeetingNotesResult{Notes: notes}
}

// SaveMeetingNotes stores manual notes edits for a saved meeting.
func (a *App) SaveMeetingNotes(id, notes string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return "meeting id required"
	}
	if len(notes) > 500_000 {
		return "notes too long"
	}
	st, err := a.openStore()
	if err != nil {
		return err.Error()
	}
	ctx := context.Background()
	detail, err := st.GetSession(ctx, id)
	if err != nil {
		return err.Error()
	}
	if detail.Kind != store.KindMeeting {
		return "session is not a meeting"
	}
	if err := st.SetSessionNotes(ctx, id, strings.TrimSpace(notes)); err != nil {
		return err.Error()
	}
	return ""
}
