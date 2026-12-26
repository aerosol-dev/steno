package main

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"steno/config"
	"steno/meetingdetect"
	"steno/meetingprompt"
	"steno/notify"
)

const (
	meetingDetectInterval = 2 * time.Second
)

func meetingDetectionSupported() bool { return runtime.GOOS == "linux" || runtime.GOOS == "windows" }

// syncMeetingWatcher starts or stops call detection according to
// meetings.auto_detect. Disabling clears any open prompt and dismissal
// state so a later enable starts fresh.
func (a *App) syncMeetingWatcher() {
	enabled := false
	if cfg, err := config.Load(""); err == nil {
		enabled = cfg.Meetings.AutoDetect && meetingDetectionSupported()
	}
	a.watchMu.Lock()
	running := a.watchCancel != nil
	a.watchMu.Unlock()
	if !enabled {
		if running {
			a.stopMeetingWatcher()
		}
		a.resetMeetingPrompt()
		return
	}
	if running {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	a.watchMu.Lock()
	a.watchCancel = cancel
	a.watchDone = done
	a.watchMu.Unlock()
	go func() {
		defer close(done)
		a.watchMeetings(ctx)
	}()
}

func (a *App) stopMeetingWatcher() {
	a.watchMu.Lock()
	cancel := a.watchCancel
	done := a.watchDone
	a.watchCancel = nil
	a.watchDone = nil
	a.watchMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (a *App) resetMeetingPrompt() {
	a.promptMu.Lock()
	u := a.prompts.Reset()
	a.promptMu.Unlock()
	a.handlePromptUpdate(u)
}

func (a *App) watchMeetings(ctx context.Context) {
	observe := func() {
		res := meetingdetect.Detect(ctx)
		if ctx.Err() != nil {
			return
		}
		a.observeMeetingDetection(time.Now(), res)
	}
	observe()
	ticker := time.NewTicker(meetingDetectInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			observe()
		}
	}
}

func (a *App) observeMeetingDetection(at time.Time, res meetingdetect.Result) {
	busy := a.meetingBusy()
	a.promptMu.Lock()
	u := a.prompts.Observe(at, res, busy)
	a.promptMu.Unlock()
	a.handlePromptUpdate(u)
}

func (a *App) meetingBusy() bool {
	a.meetingMu.Lock()
	defer a.meetingMu.Unlock()
	return a.meeting != nil || a.meetingStopping
}

func (a *App) handlePromptUpdate(u meetingprompt.Update) {
	switch u.Kind {
	case meetingprompt.ShowPrompt:
		// A detected call supersedes an open meeting-time ping.
		a.calPromptMu.Lock()
		a.calPrompt = nil
		a.calPromptEventID = ""
		a.calPromptMu.Unlock()
		prompt := a.promptForUI(u.Prompt)
		a.emitMeetingPrompt(prompt)
		if a.dashboardHidden.Load() {
			a.showPromptNotification(prompt)
		}
	case meetingprompt.HidePrompt:
		prompt := a.uiPrompt()
		a.emitMeetingPrompt(prompt)
		if prompt == nil {
			a.hidePromptNotification()
		}
	}
}

// promptForUI copies a prompt and fills the title from the calendar when a
// timed meeting is current or about to start. The stored prompt keeps its
// own default title.
func (a *App) promptForUI(p *meetingprompt.Prompt) *meetingprompt.Prompt {
	if p == nil {
		return nil
	}
	out := *p
	if title := a.calendarPromptTitle(time.Now()); title != "" {
		out.Title = title
	}
	return &out
}

func (a *App) emitMeetingPrompt(p *meetingprompt.Prompt) {
	if a.ctx == nil {
		return
	}
	wailsruntime.EventsEmit(a.ctx, "meeting-prompt", map[string]any{"prompt": p})
}

// MeetingPromptState returns the currently open prompt for the dashboard
// frontend (also used after the window is restored from tray). A detected
// call wins over the meeting-time ping.
func (a *App) MeetingPromptState() *meetingprompt.Prompt {
	return a.uiPrompt()
}

// DismissMeetingPrompt hides the prompt and suppresses that call until the
// detector reports it ended.
func (a *App) DismissMeetingPrompt() {
	a.dismissMeetingPrompt()
}

func (a *App) dismissMeetingPrompt() {
	a.promptMu.Lock()
	u := a.prompts.Dismiss(time.Now())
	a.promptMu.Unlock()
	a.calPromptMu.Lock()
	hadCalendar := a.calPrompt != nil
	a.calPrompt = nil
	a.calPromptEventID = ""
	a.calPromptMu.Unlock()
	if u.Kind != meetingprompt.UpdateNone {
		a.handlePromptUpdate(u)
	}
	if hadCalendar {
		prompt := a.uiPrompt()
		a.emitMeetingPrompt(prompt)
		if prompt == nil {
			a.hidePromptNotification()
		}
	}
}

// AcceptMeetingPrompt starts the detected meeting through the normal
// StartMeeting capture path, using the prompt title when title is empty.
// The call is marked handled so it will not prompt again until it ends.
func (a *App) AcceptMeetingPrompt(title string) MeetingPreviewState {
	cur := a.uiPrompt()
	a.promptMu.Lock()
	u := a.prompts.Accept(time.Now())
	a.promptMu.Unlock()
	a.calPromptMu.Lock()
	hadCalendar := a.calPrompt != nil
	a.calPrompt = nil
	a.calPromptEventID = ""
	a.calPromptMu.Unlock()
	a.handlePromptUpdate(u)
	if strings.TrimSpace(title) == "" && cur != nil {
		title = cur.Title
	}
	st := a.StartMeeting(title)
	if hadCalendar {
		a.emitMeetingPrompt(a.uiPrompt())
		a.hidePromptNotification()
	}
	a.emitMeetingState(st)
	if st.Error != "" {
		if a.dashboardHidden.Load() {
			go a.restoreDashboard()
		}
		return st
	}
	if a.dashboardHidden.Load() {
		a.showMeetingBar()
	}
	return st
}

func promptNotificationTitle(p *meetingprompt.Prompt) string {
	if p != nil && p.Source == "calendar" {
		return "Meeting starting"
	}
	if p != nil && p.Label != "" {
		return p.Label + " call detected"
	}
	return "Meeting detected"
}

func promptNotificationBody(p *meetingprompt.Prompt) string {
	if p != nil && strings.TrimSpace(p.Title) != "" {
		return p.Title
	}
	return "Start recording?"
}

func (a *App) showPromptNotification(p *meetingprompt.Prompt) {
	if a.ctx == nil || p == nil {
		return
	}
	a.notifyMu.Lock()
	a.notifyGen++
	gen := a.notifyGen
	old := a.notifyHandle
	a.notifyHandle = nil
	a.notifyMu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	n, err := notify.Send(notify.Options{
		Title: promptNotificationTitle(p),
		Body:  promptNotificationBody(p),
		Actions: []notify.Action{
			{ID: "start", Label: "Start meeting"},
			{ID: "dismiss", Label: "Dismiss"},
		},
		OnAction:  a.handlePromptNotificationAction,
		OnDismiss: a.handlePromptNotificationDismiss,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "steno: meeting prompt notification:", err)
		return
	}
	a.notifyMu.Lock()
	if a.notifyGen != gen {
		a.notifyMu.Unlock()
		_ = n.Close()
		return
	}
	a.notifyHandle = n
	a.notifyMu.Unlock()
}

func (a *App) hidePromptNotification() {
	a.notifyMu.Lock()
	a.notifyGen++
	n := a.notifyHandle
	a.notifyHandle = nil
	a.notifyMu.Unlock()
	if n != nil {
		_ = n.Close()
	}
}

func (a *App) notifyPromptIfHidden() {
	if !a.dashboardHidden.Load() {
		a.hidePromptNotification()
		return
	}
	p := a.MeetingPromptState()
	if p != nil {
		a.showPromptNotification(p)
	}
}

func (a *App) handlePromptNotificationAction(action string) {
	switch action {
	case "start":
		a.AcceptMeetingPrompt("")
	case "dismiss":
		a.handlePromptNotificationDismiss()
	}
}

func (a *App) handlePromptNotificationDismiss() {
	a.dismissMeetingPrompt()
}
