package main

import (
	"context"
	"strings"
	"time"

	"steno/config"
	"steno/meetings"
	"steno/store"
)

// MeetingSummaryResult is returned by an on-demand live meeting summary.
// Summaries is the full saved list in chronological order.
type MeetingSummaryResult struct {
	Summary   *store.Summary  `json:"summary,omitempty"`
	Summaries []store.Summary `json:"summaries,omitempty"`
	Error     string          `json:"error,omitempty"`
}

func (a *App) listMeetingSummaries(sessionID string) []store.Summary {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}
	st, err := a.openStore()
	if err != nil {
		return nil
	}
	list, err := st.ListSummaries(context.Background(), sessionID)
	if err != nil {
		return nil
	}
	return list
}

// SummarizeMeeting generates an on-demand summary of the live recording.
// fromStart covers every live segment from elapsed 0. Otherwise only
// segments after the last saved summary's coverage are included. The final
// transcript, cleanup and full notes at Stop are untouched.
func (a *App) SummarizeMeeting(fromStart bool) MeetingSummaryResult {
	a.meetingMu.Lock()
	mp := a.meeting
	stopping := a.meetingStopping
	a.meetingMu.Unlock()
	if mp == nil {
		return MeetingSummaryResult{Error: "no meeting is recording"}
	}
	if stopping {
		return MeetingSummaryResult{Error: "meeting is saving"}
	}
	cfg, err := config.Load("")
	if err != nil {
		return MeetingSummaryResult{Error: err.Error()}
	}
	complete, err := meetingLLMCompleter(cfg)
	if err != nil {
		return MeetingSummaryResult{Error: err.Error()}
	}
	st, err := a.openStore()
	if err != nil {
		return MeetingSummaryResult{Error: err.Error()}
	}
	existing, err := st.ListSummaries(context.Background(), mp.sessionID)
	if err != nil {
		return MeetingSummaryResult{Error: err.Error()}
	}
	var checkpoint int64
	for _, sum := range existing {
		if sum.RangeEndMS > checkpoint {
			checkpoint = sum.RangeEndMS
		}
	}
	mp.liveTextMu.Lock()
	liveSegs := append([]meetings.LiveSegment(nil), mp.liveSegments...)
	mp.liveTextMu.Unlock()
	selected, startMS, endMS := meetings.SelectSummaryWindow(liveSegs, fromStart, checkpoint)
	if len(selected) == 0 {
		if !fromStart && len(existing) > 0 {
			return MeetingSummaryResult{Error: "no new transcript since last summary", Summaries: existing}
		}
		return MeetingSummaryResult{Error: "no transcript yet", Summaries: existing}
	}
	ctx, cleanup, err := mp.beginSummary()
	if err != nil {
		return MeetingSummaryResult{Error: err.Error(), Summaries: existing}
	}
	defer cleanup()
	text, err := meetings.LiveSummary(ctx, complete, selected)
	if err != nil {
		if ctx.Err() != nil {
			return MeetingSummaryResult{Error: "summary cancelled", Summaries: existing}
		}
		return MeetingSummaryResult{Error: err.Error(), Summaries: existing}
	}
	a.meetingMu.Lock()
	still := a.meeting == mp && !a.meetingStopping
	a.meetingMu.Unlock()
	if !still {
		return MeetingSummaryResult{Error: "meeting is no longer recording", Summaries: existing}
	}
	sum, err := st.AppendSummary(context.Background(), store.Summary{
		SessionID:    mp.sessionID,
		CreatedAt:    time.Now(),
		RangeStartMS: startMS,
		RangeEndMS:   endMS,
		Text:         text,
	})
	if err != nil {
		return MeetingSummaryResult{Error: err.Error(), Summaries: existing}
	}
	all, lerr := st.ListSummaries(context.Background(), mp.sessionID)
	if lerr != nil {
		all = append(existing, sum)
	}
	return MeetingSummaryResult{Summary: &sum, Summaries: all}
}
