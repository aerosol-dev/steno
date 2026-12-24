package main

import (
	"context"
	"time"

	"steno/calendar"
	"steno/config"
	"steno/meetingprompt"
)

// calendarPromptInterval is how often the meeting-time ping looks for a
// calendar event that just started.
const calendarPromptInterval = 30 * time.Second

// calendarPromptWindow is how long after an event's start the ping still
// fires. Joining halfway through should not resurrect a prompt.
const calendarPromptWindow = 10 * time.Minute

// syncCalendarPromptWatcher starts or stops the meeting-time ping according
// to meetings.calendar_prompt. Disabling hides an open ping.
func (a *App) syncCalendarPromptWatcher() {
	enabled := false
	if cfg, err := config.Load(""); err == nil {
		enabled = cfg.Meetings.CalendarPrompt
	}
	a.calPromptMu.Lock()
	running := a.calPromptCancel != nil
	a.calPromptMu.Unlock()
	if !enabled {
		if running {
			a.stopCalendarPromptWatcher()
		}
		a.clearCalendarPrompt()
		return
	}
	if running {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	a.calPromptMu.Lock()
	a.calPromptCancel = cancel
	a.calPromptDone = done
	a.calPromptMu.Unlock()
	go func() {
		defer close(done)
		a.watchCalendarPrompt(ctx)
	}()
}

func (a *App) stopCalendarPromptWatcher() {
	a.calPromptMu.Lock()
	cancel := a.calPromptCancel
	done := a.calPromptDone
	a.calPromptCancel = nil
	a.calPromptDone = nil
	a.calPromptMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (a *App) watchCalendarPrompt(ctx context.Context) {
	tick := func() {
		if ctx.Err() != nil {
			return
		}
		a.calendarPromptTick(time.Now())
	}
	tick()
	ticker := time.NewTicker(calendarPromptInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tick()
		}
	}
}

// calendarPromptTick offers a start-meeting prompt for a calendar event
// that just began. The ping fires once per event, never while recording,
// and never while a detected-call prompt is showing.
func (a *App) calendarPromptTick(now time.Time) {
	cfg, err := config.Load("")
	if err != nil || !cfg.Meetings.CalendarPrompt {
		return
	}
	m := a.calendarManager()
	events := m.Events(now.Add(-24*time.Hour), now.Add(24*time.Hour))
	var current *calendar.Event
	for i := range events {
		ev := events[i]
		if ev.AllDay || ev.Start.After(now) || !ev.End.After(now) {
			continue
		}
		current = &events[i]
		break
	}

	a.calPromptMu.Lock()
	live := a.calPrompt
	a.calPromptMu.Unlock()
	if live != nil {
		if current == nil || current.ID != a.calPromptEventID {
			a.clearCalendarPrompt()
			return
		}
	}

	if current == nil || a.meetingBusy() || a.detectionPromptShowing() {
		return
	}
	if a.calPromptShown == nil {
		a.calPromptShown = map[string]bool{}
	}
	if a.calPromptShown[current.ID] {
		return
	}
	deadline := current.Start.Add(calendarPromptWindow)
	if current.End.Before(deadline) {
		deadline = current.End
	}
	if now.After(deadline) {
		a.calPromptShown[current.ID] = true
		return
	}
	a.calPromptShown[current.ID] = true
	a.calPromptEventID = current.ID
	prompt := &meetingprompt.Prompt{
		App:        "calendar",
		Label:      current.SourceLabel,
		Title:      current.Title,
		Confidence: 1,
		Source:     "calendar",
	}
	a.calPromptMu.Lock()
	a.calPrompt = prompt
	a.calPromptMu.Unlock()
	a.emitMeetingPrompt(prompt)
	if a.dashboardHidden.Load() {
		a.showPromptNotification(prompt)
	}
}

// clearCalendarPrompt hides an open meeting-time ping.
func (a *App) clearCalendarPrompt() {
	a.calPromptMu.Lock()
	had := a.calPrompt != nil
	a.calPrompt = nil
	a.calPromptEventID = ""
	a.calPromptMu.Unlock()
	if had {
		a.emitMeetingPrompt(a.uiPrompt())
		a.hidePromptNotification()
	}
}

// uiPrompt returns the prompt the frontend should show. A detected call
// wins over the meeting-time ping.
func (a *App) uiPrompt() *meetingprompt.Prompt {
	a.promptMu.Lock()
	cur := a.prompts.Current()
	a.promptMu.Unlock()
	if cur != nil {
		return a.promptForUI(cur)
	}
	a.calPromptMu.Lock()
	p := a.calPrompt
	a.calPromptMu.Unlock()
	return p
}

// detectionPromptShowing reports whether a detected-call prompt is open.
func (a *App) detectionPromptShowing() bool {
	a.promptMu.Lock()
	defer a.promptMu.Unlock()
	return a.prompts.Current() != nil
}
