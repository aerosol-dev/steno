package main

import (
	"context"

	"steno/meetbar"
)

// App is the thin Wails bridge for the compact meeting bar. All state
// lives in the dashboard and is read or changed through the private
// meeting bar socket.
type App struct {
	ctx context.Context
}

func NewApp() *App { return &App{} }

func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx
}

func (a *App) Shutdown(context.Context) {
	// Closing the bar never stops capture. The dashboard owns the meeting.
}

// State returns the current dashboard meeting bar snapshot. Errors are
// encoded as a phase=error state so the frontend can retry or exit cleanly.
func (a *App) State() meetbar.State {
	st, err := meetbar.Status()
	if err != nil {
		return meetbar.State{Phase: "error", Error: err.Error()}
	}
	return st
}

// SetMicMuted forwards mute changes to the dashboard.
func (a *App) SetMicMuted(muted bool) string {
	_, err := meetbar.SetMicMuted(muted)
	if err != nil {
		return err.Error()
	}
	return ""
}

// StopMeeting asks the dashboard to stop and save the active meeting. The
// dashboard runs transcription asynchronously, so this returns immediately.
func (a *App) StopMeeting() string {
	_, err := meetbar.Stop()
	if err != nil {
		return err.Error()
	}
	return ""
}

// OpenDashboard asks the dashboard window to reveal and focus itself.
func (a *App) OpenDashboard() string {
	if err := meetbar.ShowDashboard(); err != nil {
		return err.Error()
	}
	return ""
}

// CloseBar exits only this compact bar window. Meeting capture keeps
// running in the dashboard.
func (a *App) CloseBar() {
	closeBarProcess()
}
