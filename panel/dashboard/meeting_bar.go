package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"steno/hyprland"
	"steno/meetbar"
)

func meetbarBinPath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(exe), "steno-meetbar")
}

func (a *App) startMeetingBarServer() {
	stop, ok := meetbar.Listen(a.handleMeetingBarCommand)
	if !ok {
		fmt.Fprintln(os.Stderr, "steno: meeting bar socket already owned")
		return
	}
	a.barMu.Lock()
	a.barStop = stop
	a.barMu.Unlock()
}

func (a *App) stopMeetingBarServer() {
	a.barMu.Lock()
	stop := a.barStop
	a.barStop = nil
	a.barMu.Unlock()
	if stop != nil {
		stop()
	}
}

func (a *App) startMeetingBar(sessionID, title string, started time.Time, muted bool) {
	a.stopMeetingBarProcess()
	a.barTracker.Start(sessionID, title, started, muted)
}

// showMeetingBar spawns the compact bar window when the dashboard is closed
// or minimized during an active recording. The bar is not shown while the
// dashboard itself is open.
func (a *App) showMeetingBar() {
	st := a.barTracker.Snapshot()
	if !st.Active || !st.Recording {
		return
	}
	a.barMu.Lock()
	if a.barCmd != nil {
		a.barMu.Unlock()
		return
	}
	bin := meetbarBinPath()
	if bin == "" {
		a.barMu.Unlock()
		fmt.Fprintln(os.Stderr, "steno: cannot locate steno-meetbar binary")
		return
	}
	cmd := exec.Command(bin)
	detach(cmd)
	if err := cmd.Start(); err != nil {
		a.barMu.Unlock()
		fmt.Fprintln(os.Stderr, "steno: start steno-meetbar:", err)
		return
	}
	a.barCmd = cmd
	a.barMu.Unlock()
	go func() {
		_ = cmd.Wait()
		a.barMu.Lock()
		if a.barCmd == cmd {
			a.barCmd = nil
		}
		a.barMu.Unlock()
	}()
}

func (a *App) stopMeetingBar() {
	a.barTracker.Complete()
	a.stopMeetingBarProcess()
}

func (a *App) stopMeetingBarProcess() {
	a.barMu.Lock()
	cmd := a.barCmd
	a.barCmd = nil
	a.barMu.Unlock()
	if cmd != nil {
		stopBarProcess(cmd)
	}
}

func (a *App) handleMeetingBarCommand(c meetbar.Cmd) meetbar.Reply {
	switch c.Cmd {
	case meetbar.CmdStatus:
		st := a.barTracker.Snapshot()
		return meetbar.Reply{Ok: true, State: &st}
	case meetbar.CmdSetMicMuted:
		st := a.barTracker.Snapshot()
		if !st.Active || !st.Recording {
			return meetbar.Reply{Ok: false, Error: "no meeting is recording"}
		}
		if c.Muted == nil {
			return meetbar.Reply{Ok: false, Error: "muted required"}
		}
		pst := a.SetMeetingMicMuted(*c.Muted)
		if pst.Error != "" {
			return meetbar.Reply{Ok: false, Error: pst.Error}
		}
		a.emitMeetingState(pst)
		st = a.barTracker.Snapshot()
		return meetbar.Reply{Ok: true, State: &st}
	case meetbar.CmdStop:
		st := a.barTracker.Snapshot()
		if !st.Active {
			return meetbar.Reply{Ok: false, Error: "no meeting is recording"}
		}
		if !st.Recording {
			return meetbar.Reply{Ok: true, State: &st}
		}
		if err := a.requestMeetingStopFromBar(); err != nil {
			if err == errMeetingStopping {
				return meetbar.Reply{Ok: true, State: &st}
			}
			return meetbar.Reply{Ok: false, Error: err.Error()}
		}
		st = a.barTracker.Snapshot()
		return meetbar.Reply{Ok: true, State: &st}
	case meetbar.CmdShowDashboard:
		go a.focusDashboardWindow()
		a.stopMeetingBarProcess()
		return meetbar.Reply{Ok: true}
	default:
		return meetbar.Reply{Ok: false, Error: "unknown command"}
	}
}

func (a *App) requestMeetingStopFromBar() error {
	mp, err := a.claimMeetingStop()
	if err != nil {
		return err
	}
	go a.focusDashboardWindow()
	go func() {
		res := a.stopMeetingCaptured(mp)
		a.emitMeetingSaved(res)
	}()
	return nil
}

func (a *App) emitMeetingSaved(res MeetingSaveResult) {
	if a.ctx == nil {
		return
	}
	wailsruntime.EventsEmit(a.ctx, "meeting-saved", res)
}

func (a *App) emitMeetingState(st MeetingPreviewState) {
	if a.ctx == nil {
		return
	}
	wailsruntime.EventsEmit(a.ctx, "meeting-state", st)
}

func (a *App) focusDashboardWindow() {
	if a.ctx != nil {
		wailsruntime.WindowShow(a.ctx)
		wailsruntime.WindowUnminimise(a.ctx)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, err := hyprland.New()
	if err != nil {
		return
	}
	clients, err := c.Clients(ctx)
	if err != nil {
		return
	}
	for _, w := range clients {
		if w.Class == "dev.aerosol.Steno" || w.Class == "steno-dashboard" {
			_ = c.FocusWindow(ctx, w.Address)
			return
		}
	}
}

// BeforeClose handles a dashboard window close request. A visible dashboard
// minimizes to the taskbar so resident dictation and active meetings stay
// alive. Closing from the taskbar while already minimized exits normally.
func (a *App) BeforeClose(ctx context.Context) (prevent bool) {
	if a.allowExit.Load() || wailsruntime.WindowIsMinimised(ctx) {
		return false
	}
	wailsruntime.WindowMinimise(ctx)
	a.showMeetingBar()
	return true
}
