package main

import (
	"context"
	"strings"
	"time"

	"steno/audio"
	"steno/calendar"
	"steno/config"
	"steno/history"
	"steno/model"
	"steno/platform"
	"steno/store"
)

// HomeView is the Home dictation readiness and recent activity payload.
type HomeView struct {
	Resident        bool                     `json:"resident"`
	Hotkey          string                   `json:"hotkey"`
	ModelReady      bool                     `json:"modelReady"`
	ModelName       string                   `json:"modelName"`
	MicrophoneReady bool                     `json:"microphoneReady"`
	MicrophoneName  string                   `json:"microphoneName"`
	CleanupEnabled  bool                     `json:"cleanupEnabled"`
	Onboarding      OnboardingView           `json:"onboarding"`
	NextMeeting     *calendar.Event          `json:"nextMeeting,omitempty"`
	RecentDictation *store.DictationListItem `json:"recentDictation,omitempty"`
	RecentMeeting   *store.Session           `json:"recentMeeting,omitempty"`
	Error           string                   `json:"error,omitempty"`
}

// Home reports dictation readiness plus the newest dictation and meeting
// for the Home page. It never requires network access.
func (a *App) Home() HomeView {
	v := HomeView{Resident: residentRunning()}
	cfg, err := config.Load("")
	if err != nil {
		v.Error = err.Error()
		return v
	}
	v.Hotkey = platform.HotkeyDisplay(cfg.Hotkey)
	if resolved, rerr := model.ResolveConfig(cfg); rerr == nil {
		v.ModelName = resolved.Entry.Name
		v.ModelReady = model.Exists(resolved.Path)
	} else {
		v.ModelName = "Dictation model"
	}
	v.CleanupEnabled = buildCleanupView(cfg, nil).Enabled

	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	mics, merr := audio.MicrophoneSources(ctx)
	cancel()
	selectedMic := strings.TrimSpace(cfg.Meetings.MicrophoneDevice)
	switch {
	case selectedMic != "":
		v.MicrophoneName = selectedMic
		if merr == nil {
			for _, m := range mics {
				if m.ID == selectedMic {
					v.MicrophoneName = m.Label
					v.MicrophoneReady = true
					break
				}
			}
		} else {
			// Device listing can be unavailable under restricted sessions.
			v.MicrophoneReady = true
		}
	case merr != nil:
		v.MicrophoneName = "Default microphone"
		v.MicrophoneReady = true
	case len(mics) == 0:
		v.MicrophoneName = "No microphone found"
	default:
		v.MicrophoneName = "Default microphone"
		for _, m := range mics {
			if m.Default {
				v.MicrophoneName = m.Label
				break
			}
		}
		v.MicrophoneReady = true
	}

	v.Onboarding = onboardingView(currentOnboarding())
	v.NextMeeting = a.nextCalendarEvent(time.Now())

	if st, serr := a.openStore(); serr == nil {
		sctx := context.Background()
		if list, lerr := history.ListDictations(sctx, st, "", 1); lerr == nil && len(list) > 0 {
			item := list[0]
			v.RecentDictation = &item
		}
		if list, lerr := st.ListSessionsByKind(sctx, store.KindMeeting, 1); lerr == nil && len(list) > 0 {
			item := list[0]
			v.RecentMeeting = &item
		}
	}
	return v
}
