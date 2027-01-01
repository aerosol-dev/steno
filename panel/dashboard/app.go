package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"steno"
	"steno/audio"
	"steno/calendar"
	"steno/config"
	"steno/dashboardinstance"
	"steno/dictionary"
	"steno/internal/engines"
	"steno/internal/hotkey"
	"steno/livecontrol"
	"steno/llm"
	"steno/meetbar"
	"steno/meetingprompt"
	"steno/meetings"
	"steno/model"
	"steno/notify"
	"steno/panel/bar"
	"steno/platform"
	"steno/secrets"
	"steno/store"
)

// App is the Wails-bound controller for steno (the Home / dashboard app).
// Modules are pages in the UI: Home (dictation) and Settings (cleanup,
// dictation, advanced, danger zone). The dashboard owns the resident
// dictation bar's lifecycle: opening the app warms it (hidden), closing
// the app stops it.
type App struct {
	ctx          context.Context
	allowExit    atomic.Bool
	shutdownOnce sync.Once
	instance     *dashboardinstance.Owner

	meetingMu       sync.Mutex
	meeting         *meetingPreview
	meetingStopping bool

	promptMu        sync.Mutex
	prompts         *meetingprompt.Machine
	watchMu         sync.Mutex
	watchCancel     context.CancelFunc
	watchDone       chan struct{}
	notifyMu        sync.Mutex
	notifyGen       uint64
	notifyHandle    notify.Notification
	dashboardHidden atomic.Bool

	barMu      sync.Mutex
	barTracker *meetbar.Tracker
	barStop    func()
	barCmd     *exec.Cmd

	hotkeyMu        sync.Mutex
	hotkeyBinding   hotkey.Binding
	hotkeyBackend   hotkey.Backend
	hotkeyOpMu      sync.Mutex
	hotkeyWatchStop chan struct{}
	hotkeyWatchOnce sync.Once

	trayMu   sync.Mutex
	trayStop func()

	calMu   sync.Mutex
	calMgr  *calendar.Manager
	calStop chan struct{}
	calOnce sync.Once

	calPromptMu      sync.Mutex
	calPromptCancel  context.CancelFunc
	calPromptDone    chan struct{}
	calPrompt        *meetingprompt.Prompt
	calPromptEventID string
	calPromptShown   map[string]bool

	dbMu sync.Mutex
	db   *store.Store
}

func NewApp() *App {
	return &App{
		barTracker:      meetbar.NewTracker(),
		prompts:         meetingprompt.New(),
		hotkeyWatchStop: make(chan struct{}),
		calStop:         make(chan struct{}),
	}
}

// Startup implements wails OnStartup: opening the steno app warms the
// resident dictation bar (model loaded, hidden, socket up) so the hotkey
// is active right away. The bar window is never shown until a session
// starts.
func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx
	a.watchExitSignals()
	a.startTray()
	a.startMeetingBarServer()
	a.watchDashboardInstance()
	a.startCalendarWatcher()
	// Offer start-meeting prompts when a calendar event begins.
	a.syncCalendarPromptWatcher()
	// Start optional call detection once startup state is ready.
	a.syncMeetingWatcher()
	// Any meeting left in status=recording from a crash cannot still be
	// capturing; mark it failed so the audio/transcript can be retried.
	a.recoverInterruptedMeetings()
	// Bind the hotkey at runtime while the app is open: Hyprland IPC where
	// available, X11 key grab on X11, or the Global Shortcuts portal on
	// other Wayland desktops. No host config edit is needed, which also
	// makes it work in Flatpak.
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		info, err := a.bindRuntimeHotkey(ctx)
		if err != nil {
			fmt.Fprintln(os.Stderr, "steno: hotkey:", err)
			return
		}
		fmt.Fprintln(os.Stderr, "steno: hotkey backend:", info.Detail)
	}()
	go a.watchRuntimeHotkey()
	go func() {
		time.Sleep(150 * time.Millisecond)
		if !residentRunning() {
			if err := startResident(); err != nil {
				return
			}
		}
	}()
}

// dictationRecordCommand is the command a Hyprland hotkey runs. In Flatpak
// the host has no steno binary, so the bind starts the Flatpak CLI (which
// reaches the running app's sandbox socket). On the host it is the sibling
// steno binary next to the dashboard executable.
func dictationRecordCommand() string {
	if id := os.Getenv("FLATPAK_ID"); id != "" {
		return "flatpak run --command=steno " + id + " record"
	}
	if sib := platform.SiblingBinary("steno"); sib != "" {
		if _, serr := os.Stat(sib); serr == nil {
			return sib + " record"
		}
	}
	return "steno record"
}

// dictationRecordCommands returns the press and release commands a
// Hyprland hotkey runs. Toggle mode has an empty release command; hold
// mode binds press and release separately.
func (a *App) dictationRecordCommands() (string, string) {
	base := dictationRecordCommand()
	cfg, err := config.Load("")
	if err != nil || !cfg.Dictation.HoldToTalk {
		return base, ""
	}
	if idx := strings.LastIndex(base, " record"); idx >= 0 {
		press := base[:idx+len(" record")] + " --press"
		release := base[:idx+len(" record")] + " --release"
		return press, release
	}
	return base, ""
}

// bindRuntimeHotkey reads the configured hotkey and installs the best
// runtime backend for the current desktop.
func (a *App) bindRuntimeHotkey(ctx context.Context) (hotkey.BindingInfo, error) {
	cfg, err := config.Load("")
	if err != nil {
		return hotkey.BindingInfo{}, err
	}
	p, err := hotkey.Parse(cfg.Hotkey)
	if err != nil {
		return hotkey.BindingInfo{}, err
	}
	return a.rebindRuntimeHotkey(ctx, p)
}

func (a *App) rebindRuntimeHotkey(ctx context.Context, p hotkey.Parsed) (hotkey.BindingInfo, error) {
	a.hotkeyOpMu.Lock()
	defer a.hotkeyOpMu.Unlock()
	a.stopRuntimeHotkey()
	pressCmd, releaseCmd := a.dictationRecordCommands()
	info, binding, err := hotkey.BindRuntime(ctx, p, pressCmd, releaseCmd, func() {
		a.toggleDictationFromHotkey()
	})
	if err != nil {
		return info, err
	}
	a.hotkeyMu.Lock()
	a.hotkeyBinding = binding
	a.hotkeyBackend = info.Backend
	a.hotkeyMu.Unlock()
	return info, nil
}

// watchRuntimeHotkey restores the Hyprland runtime bind if a config reload
// clears it. Runtime binds are session-scoped, so without this the hotkey
// silently stops working until the app restarts.
func (a *App) watchRuntimeHotkey() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	lastErr := ""
	for {
		select {
		case <-a.hotkeyWatchStop:
			return
		case <-ticker.C:
		}
		a.hotkeyMu.Lock()
		backend := a.hotkeyBackend
		a.hotkeyMu.Unlock()
		if backend != hotkey.BackendHyprland {
			continue
		}
		cfg, err := config.Load("")
		if err != nil {
			continue
		}
		p, err := hotkey.Parse(cfg.Hotkey)
		if err != nil {
			continue
		}
		a.hotkeyOpMu.Lock()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		pressCmd, releaseCmd := a.dictationRecordCommands()
		err = hotkey.EnsureRuntimeBind(ctx, p, pressCmd, releaseCmd)
		cancel()
		a.hotkeyOpMu.Unlock()
		if err != nil {
			if msg := err.Error(); msg != lastErr {
				fmt.Fprintln(os.Stderr, "steno: hotkey refresh:", msg)
				lastErr = msg
			}
		} else {
			lastErr = ""
		}
	}
}

func (a *App) stopRuntimeHotkey() {
	a.hotkeyMu.Lock()
	binding := a.hotkeyBinding
	a.hotkeyBinding = nil
	a.hotkeyMu.Unlock()
	if binding != nil {
		_ = binding.Close()
	}
}

func (a *App) toggleDictationFromHotkey() {
	if err := livecontrol.SendToggle(); err != nil {
		fmt.Fprintln(os.Stderr, "steno: hotkey toggle:", err)
	}
}

// Shutdown implements wails OnShutdown: closing the steno app stops the
// resident bar too. The bar never runs standalone.
func (a *App) Shutdown(ctx context.Context) {
	a.shutdownOnce.Do(func() {
		a.stopTray()
		if a.instance != nil {
			a.instance.Close()
		}
		a.stopMeetingWatcher()
		a.resetMeetingPrompt()
		// Finalize any in-progress meeting capture so no child recorder
		// outlives the app. Audio stays on disk and the session is marked
		// failed so it can be transcribed later from the Meetings page.
		a.meetingMu.Lock()
		mp := a.meeting
		a.meeting = nil
		a.meetingMu.Unlock()
		if mp != nil {
			a.interruptMeeting(mp)
		}
		a.stopMeetingBar()
		a.stopMeetingBarServer()
		a.calOnce.Do(func() { close(a.calStop) })
		a.stopCalendarPromptWatcher()
		// Remove the session hotkey bind the app added.
		a.hotkeyWatchOnce.Do(func() { close(a.hotkeyWatchStop) })
		a.hotkeyOpMu.Lock()
		a.stopRuntimeHotkey()
		a.hotkeyOpMu.Unlock()
		if residentRunning() {
			_ = livecontrol.SendQuit()
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) && residentRunning() {
				time.Sleep(80 * time.Millisecond)
			}
		}
		a.closeStore()
	})
}

// ---------- Home module: dictation ----------

// DictationState is what the Home page renders.
type DictationState struct {
	Resident bool   `json:"resident"` // steno-live control socket reachable
	Hotkey   string `json:"hotkey"`   // display string for this OS
	Error    string `json:"error,omitempty"`
}

func residentRunning() bool {
	conn, err := net.DialTimeout("unix", livecontrol.LiveSocketPath(), 250*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func liveBinPath() string {
	return platform.SiblingBinary("steno-live")
}

func (a *App) dictationState(err error) DictationState {
	st := DictationState{Resident: residentRunning()}
	if cfg, cfgErr := config.Load(""); cfgErr == nil {
		st.Hotkey = platform.HotkeyDisplay(cfg.Hotkey)
	}
	if err != nil {
		st.Error = err.Error()
	}
	return st
}

// State reports whether the resident dictation bar is running.
func (a *App) State() DictationState { return a.dictationState(nil) }

// startResident spawns the sibling steno-live binary detached and waits
// for its control socket (the model warms before the socket comes up).
func startResident() error {
	if residentRunning() {
		return nil
	}
	bin := liveBinPath()
	if bin == "" {
		return errString("Dictation is missing. Reinstall steno")
	}
	cmd := exec.Command(bin)
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return errWrap("start steno-live", err)
	}
	_ = cmd.Process.Release()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) && !residentRunning() {
		time.Sleep(120 * time.Millisecond)
	}
	if !residentRunning() {
		return errString("Dictation did not start. Details in live.log")
	}
	return nil
}

// SetDictation turns the resident dictation bar on/off. On = warm it
// hidden. Off = send {"cmd":"quit"} over the socket.
func (a *App) SetDictation(on bool) DictationState {
	if on {
		if err := startResident(); err != nil {
			return a.dictationState(err)
		}
	} else if residentRunning() {
		if err := livecontrol.SendQuit(); err != nil {
			return a.dictationState(errWrap("quit steno-live", err))
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) && residentRunning() {
			time.Sleep(120 * time.Millisecond)
		}
		if residentRunning() {
			return a.dictationState(errString("Dictation did not stop. Quit steno and reopen it"))
		}
	}
	return a.dictationState(nil)
}

// restartResident stops and re-warms the bar (used after model or
// language changes so the new settings load).
func restartResident() {
	if residentRunning() {
		_ = livecontrol.SendQuit()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) && residentRunning() {
			time.Sleep(100 * time.Millisecond)
		}
	}
	_ = startResident()
}

// ResetBarPosition returns the dictation bar to the top center of its
// monitor. The resident handles the move when running; otherwise the saved
// position is cleared so the next bar start uses the default.
func (a *App) ResetBarPosition() string {
	if residentRunning() {
		if err := livecontrol.SendResetPosition(); err == nil {
			return ""
		}
	}
	if err := bar.ResetPositionFile(); err != nil {
		return err.Error()
	}
	if residentRunning() {
		go restartResident()
	}
	return ""
}

// OpenDictationBar starts a dictation session from the dashboard (same
// toggle as the hotkey). If the resident is off it warms it first.
func (a *App) OpenDictationBar() DictationState {
	if !residentRunning() {
		if err := startResident(); err != nil {
			return a.dictationState(err)
		}
	}
	if err := livecontrol.SendToggle(); err != nil {
		return a.dictationState(errWrap("toggle dictation", err))
	}
	return a.dictationState(nil)
}

// ---------- Settings module ----------

// CleanupProviderView is one configured LLM provider profile. It never
// contains a secret, only whether the OS keyring holds a key for it.
type CleanupProviderView struct {
	Name      string `json:"name"`
	URL       string `json:"url"`
	Model     string `json:"model"`
	KeyStored bool   `json:"keyStored"`
	GatewayID string `json:"gatewayId,omitempty"`
}

// CleanupView is the LLM cleanup card.
type CleanupView struct {
	Enabled          bool                  `json:"enabled"`
	Provider         string                `json:"provider"`
	Providers        []CleanupProviderView `json:"providers"`
	URL              string                `json:"url"`
	Model            string                `json:"model"`
	Style            string                `json:"style"`
	SummarizeBullets bool                  `json:"summarizeBullets"`
	KeyStored        bool                  `json:"keyStored"`
}

// ModelView is one downloadable dictation model in the catalog picker.
type ModelView struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Filename    string   `json:"filename"`
	SizeBytes   int64    `json:"sizeBytes"`
	Languages   []string `json:"languages"`
	Streaming   bool     `json:"streaming"`
	Installed   bool     `json:"installed"`
}

// DictationView is the dictation card.
type DictationView struct {
	Hotkey                 string      `json:"hotkey"`
	Language               string      `json:"language"`
	Model                  string      `json:"model"`
	ModelPath              string      `json:"modelPath"`
	Device                 string      `json:"device"`
	Models                 []ModelView `json:"models"`
	ModelExists            bool        `json:"modelExists"`
	LegacyFallback         bool        `json:"legacyFallback"`
	ActiveModelName        string      `json:"activeModelName"`
	FlatpakAutostart       string      `json:"flatpakAutostart,omitempty"`
	KeepBarVisibleWhenIdle bool        `json:"keepBarVisibleWhenIdle"`
	HoldToTalk             bool        `json:"holdToTalk"`
	HoldSupported          bool        `json:"holdSupported"`
}

// HistoryView is the History settings card (save destination).
type HistoryView struct {
	Mode string `json:"mode"`
}

// MeetingsView is the Meetings settings card: which system-audio monitor
// source the "other" channel captures (empty = default output monitor).
type MeetingsView struct {
	MicrophoneDevice    string                   `json:"microphoneDevice"`
	MicrophoneDevices   []audio.MicrophoneSource `json:"microphoneDevices"`
	SystemAudioDevice   string                   `json:"systemAudioDevice"`
	SystemAudioDevices  []audio.SystemSource     `json:"systemAudioDevices"`
	MicMutedByDefault   bool                     `json:"micMutedByDefault"`
	AutoDetect          bool                     `json:"autoDetect"`
	AutoDetectSupported bool                     `json:"autoDetectSupported"`
	Device              string                   `json:"device"`
	CleanupEnabled      bool                     `json:"cleanupEnabled"`
	NotesEnabled        bool                     `json:"notesEnabled"`
	CalendarPrompt      bool                     `json:"calendarPrompt"`
	DevicesError        string                   `json:"devicesError,omitempty"`
}

// AdvancedView is the collapsed Advanced card (read/write where sensible).
type AdvancedView struct {
	EngineCommand    string `json:"engineCommand"`
	WhisperModelPath string `json:"whisperModelPath"`
	Debug            bool   `json:"debug"`
	AsrMode          string `json:"asrMode"`
	AsrDictation     string `json:"asrDictation"`
	AsrMeetings      string `json:"asrMeetings"`
	Finalize         string `json:"finalize"`
}

// DangerView is the collapsed Danger zone card.
type DangerView struct {
	GraceMS               int     `json:"graceMs"`
	VadSensitivity        float64 `json:"vadSensitivity"`
	LivePreviewMS         int     `json:"livePreviewMs"`
	DefaultGraceMS        int     `json:"defaultGraceMs"`
	DefaultVadSensitivity float64 `json:"defaultVadSensitivity"`
	DefaultLivePreviewMS  int     `json:"defaultLivePreviewMs"`
}

// SettingsView is everything the Settings page renders. It never includes
// a stored secret - only whether one exists.
type SettingsView struct {
	ConfigPath string             `json:"configPath"`
	Cleanup    CleanupView        `json:"cleanup"`
	Dictionary []dictionary.Entry `json:"dictionary"`
	Dictation  DictationView      `json:"dictation"`
	History    HistoryView        `json:"history"`
	Meetings   MeetingsView       `json:"meetings"`
	Advanced   AdvancedView       `json:"advanced"`
	Danger     DangerView         `json:"danger"`
	Theme      string             `json:"theme"`
	Env        platform.Info      `json:"env"`
	Error      string             `json:"error,omitempty"`
}

func cleanupProfileName(cfg *config.Config) string {
	return strings.TrimSpace(cfg.Cleanup.Profile)
}

// buildCleanupView renders configured LLM profiles without creating a
// synthetic placeholder. A selection only appears when cleanup.profile
// names an actual llm[] entry.
func buildCleanupView(cfg *config.Config, hasKey func(string) bool) CleanupView {
	v := CleanupView{
		Enabled:          cfg.Cleanup.Enabled,
		Style:            cfg.Cleanup.Style,
		SummarizeBullets: cfg.Cleanup.SummarizeBullets,
	}
	if v.Style == "" {
		v.Style = config.CleanupStyleProfessional
	}
	name := cleanupProfileName(cfg)
	activeUsable := false
	for _, p := range cfg.LLM {
		stored := hasKey != nil && hasKey(p.Name)
		pv := CleanupProviderView{
			Name: p.Name, URL: p.URL, Model: p.Model, KeyStored: stored,
			GatewayID: strings.TrimSpace(p.Headers["cf-aig-gateway-id"]),
		}
		v.Providers = append(v.Providers, pv)
		if name != "" && p.Name == name {
			v.Provider = p.Name
			v.URL = p.URL
			v.Model = p.Model
			v.KeyStored = stored
			activeUsable = strings.TrimSpace(p.URL) != "" && strings.TrimSpace(p.Model) != ""
		}
	}
	if !activeUsable {
		v.Enabled = false
	}
	return v
}

// modelCatalogViews builds the Settings > Dictation model list with
// installed state for each catalog entry.
func modelCatalogViews() []ModelView {
	out := make([]ModelView, 0, len(model.Catalog))
	for _, e := range model.Catalog {
		out = append(out, ModelView{
			ID:          e.ID,
			Name:        e.Name,
			Description: e.Description,
			Filename:    e.Filename,
			SizeBytes:   e.SizeBytes,
			Languages:   append([]string(nil), e.Languages...),
			Streaming:   e.Streaming,
			Installed:   model.Exists(model.ResolveEntry(e)),
		})
	}
	return out
}

// LoadSettings returns the current settings from config.json + keyring
// presence + detected environment.
func (a *App) LoadSettings() SettingsView {
	v := SettingsView{Env: platform.Detect()}
	if p, err := config.DefaultConfigPath(); err == nil {
		v.ConfigPath = p
	}
	cfg, err := config.Load("")
	if err != nil {
		v.Error = err.Error()
		return v
	}
	v.Cleanup = buildCleanupView(cfg, func(name string) bool {
		k, kerr := secrets.Get("llm:" + name)
		return kerr == nil && k != ""
	})
	v.Dictionary = append([]dictionary.Entry(nil), cfg.Dictionary...)
	v.Dictation.Hotkey = platform.HotkeyDisplay(cfg.Hotkey)
	v.Dictation.Language = cfg.Language
	selectedModel := strings.TrimSpace(cfg.Asr.Model)
	if selectedModel == "" {
		selectedModel = model.ModelAuto
	}
	if _, merr := model.EntryForSelection(selectedModel, cfg.Language); merr != nil {
		selectedModel = model.ModelAuto
	}
	v.Dictation.Model = selectedModel
	v.Dictation.Device = cfg.Asr.DictationBackend()
	v.Dictation.Models = modelCatalogViews()
	v.Dictation.KeepBarVisibleWhenIdle = cfg.Dictation.KeepBarVisibleWhenIdle
	holdSupported := strings.Contains(platform.Detect().HotkeyBackend, "Hyprland")
	v.Dictation.HoldToTalk = cfg.Dictation.HoldToTalk && holdSupported
	v.Dictation.HoldSupported = holdSupported
	if resolved, rerr := model.ResolveConfig(cfg); rerr == nil {
		v.Dictation.ModelPath = resolved.Path
		v.Dictation.ModelExists = model.Exists(resolved.Path)
		v.Dictation.LegacyFallback = resolved.LegacyFallback
		v.Dictation.ActiveModelName = resolved.Entry.Name
	} else {
		v.Dictation.ModelPath = cfg.Asr.ParakeetModelPath
		v.Dictation.ModelExists = model.Exists(model.Resolve(cfg.Asr.ParakeetModelPath))
	}
	v.History.Mode = cfg.History.Mode
	if v.History.Mode == "" {
		v.History.Mode = "local"
	}
	if v.Env.Flatpak {
		_, v.Dictation.FlatpakAutostart =
			platform.FlatpakBindLines(cfg.Hotkey, v.Env.FlatpakID)
	}
	v.Meetings.MicrophoneDevice = cfg.Meetings.MicrophoneDevice
	v.Meetings.SystemAudioDevice = cfg.Meetings.SystemAudioDevice
	v.Meetings.MicMutedByDefault = cfg.Meetings.MicMutedByDefault
	supportedDetect := meetingDetectionSupported()
	v.Meetings.AutoDetectSupported = supportedDetect
	v.Meetings.AutoDetect = cfg.Meetings.AutoDetect && supportedDetect
	v.Meetings.Device = cfg.Asr.MeetingsBackend()
	v.Meetings.CleanupEnabled = cfg.Meetings.CleanupEnabled
	v.Meetings.NotesEnabled = cfg.Meetings.NotesEnabled
	v.Meetings.CalendarPrompt = cfg.Meetings.CalendarPrompt
	dctx, dcancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	devices, derr := audio.SystemSources(dctx)
	mics, merr := audio.MicrophoneSources(dctx)
	dcancel()
	if derr == nil {
		v.Meetings.SystemAudioDevices = devices
	}
	if merr == nil {
		v.Meetings.MicrophoneDevices = mics
	}
	if derr != nil || merr != nil {
		if derr != nil {
			v.Meetings.DevicesError = derr.Error()
		}
		if merr != nil {
			if v.Meetings.DevicesError != "" {
				v.Meetings.DevicesError += "; "
			}
			v.Meetings.DevicesError += merr.Error()
		}
	}
	v.Advanced.EngineCommand = cfg.Engine.Command
	v.Advanced.WhisperModelPath = cfg.ModelPath
	v.Advanced.Debug = cfg.Debug
	v.Advanced.AsrMode = cfg.Asr.Mode
	v.Advanced.AsrDictation = cfg.Asr.Dictation
	v.Advanced.AsrMeetings = cfg.Asr.Meetings
	v.Advanced.Finalize = cfg.Asr.Finalize
	def := config.Defaults()
	v.Danger.GraceMS = cfg.Delivery.GraceMS
	v.Danger.VadSensitivity = cfg.Asr.VadSensitivity
	v.Danger.LivePreviewMS = cfg.Meetings.LivePreviewMS
	v.Danger.DefaultGraceMS = def.Delivery.GraceMS
	v.Danger.DefaultVadSensitivity = def.Asr.VadSensitivity
	v.Danger.DefaultLivePreviewMS = def.Meetings.LivePreviewMS
	v.Theme = cfg.UI.Theme
	return v
}

// CleanupInput is the LLM cleanup card save payload. APIKey empty keeps
// the stored key; ClearKey removes it from the keyring.
type CleanupInput struct {
	Enabled          bool   `json:"enabled"`
	Provider         string `json:"provider"`     // selected existing profile, empty or __add__ for new
	ProviderName     string `json:"providerName"` // desired name, editable on existing profiles
	URL              string `json:"url"`
	Model            string `json:"model"`
	Style            string `json:"style"`
	SummarizeBullets bool   `json:"summarizeBullets"`
	APIKey           string `json:"apiKey"`
	ClearKey         bool   `json:"clearKey"`
	GatewayID        string `json:"gatewayId"`
	KeyOptional      bool   `json:"keyOptional"`
}

// SaveCleanup persists cleanup settings and the keyring entry. Empty
// return means success, otherwise the error message for the UI.
func (a *App) SaveCleanup(in CleanupInput) string {
	cfg, err := config.Load("")
	if err != nil {
		return err.Error()
	}
	oldName := strings.TrimSpace(in.Provider)
	if oldName == "__add__" {
		oldName = ""
	}
	name := strings.TrimSpace(in.ProviderName)
	if name == "" {
		name = oldName
	}
	if name == "" || name == "__add__" {
		return "Provider name is required"
	}
	style, err := config.NormalizeCleanupStyle(in.Style)
	if err != nil {
		return err.Error()
	}
	url := strings.TrimSpace(in.URL)
	model := strings.TrimSpace(in.Model)
	idx := -1
	if oldName != "" {
		for i := range cfg.LLM {
			if cfg.LLM[i].Name == oldName {
				idx = i
				break
			}
		}
	}
	renamed := false
	if idx >= 0 {
		if oldName != name {
			if _, exists := cfg.LLMByKey(name); exists {
				return "Provider name already exists"
			}
			cfg.LLM[idx].Name = name
			renamed = true
		}
		if url != "" {
			cfg.LLM[idx].URL = url
		}
		cfg.LLM[idx].Model = model
		cfg.LLM[idx].KeyOptional = in.KeyOptional
	} else {
		if _, exists := cfg.LLMByKey(name); exists {
			return "Provider name already exists"
		}
		if url == "" {
			return "Base URL is required for a new provider"
		}
		cfg.LLM = append(cfg.LLM, config.LLMProfile{Name: name, URL: url, Model: model, KeyOptional: in.KeyOptional})
		idx = len(cfg.LLM) - 1
	}
	if in.Enabled {
		if strings.TrimSpace(cfg.LLM[idx].URL) == "" {
			return "Base URL is required to enable cleanup"
		}
		if strings.TrimSpace(cfg.LLM[idx].Model) == "" {
			return "Model is required to enable cleanup"
		}
	}
	gatewayID := strings.TrimSpace(in.GatewayID)
	headers := cfg.LLM[idx].Headers
	if gatewayID != "" {
		if headers == nil {
			headers = map[string]string{}
		}
		headers["cf-aig-gateway-id"] = gatewayID
	} else if headers != nil {
		delete(headers, "cf-aig-gateway-id")
		if len(headers) == 0 {
			headers = nil
		}
	}
	cfg.LLM[idx].Headers = headers
	cfg.Cleanup.Enabled = in.Enabled
	cfg.Cleanup.Profile = name
	cfg.Cleanup.Style = style
	cfg.Cleanup.SummarizeBullets = in.SummarizeBullets
	if err := config.Save("", cfg); err != nil {
		return err.Error()
	}
	if in.ClearKey {
		if err := secrets.Delete("llm:" + name); err != nil {
			return "keyring delete: " + err.Error()
		}
		if renamed {
			_ = secrets.Delete("llm:" + oldName)
		}
	} else if key := strings.TrimSpace(in.APIKey); key != "" {
		if err := secrets.Set("llm:"+name, key); err != nil {
			return "keyring store: " + err.Error()
		}
		if renamed {
			_ = secrets.Delete("llm:" + oldName)
		}
	} else if renamed {
		if oldKey, kerr := secrets.Get("llm:" + oldName); kerr == nil && oldKey != "" {
			if err := secrets.Set("llm:"+name, oldKey); err != nil {
				return "keyring store: " + err.Error()
			}
			_ = secrets.Delete("llm:" + oldName)
		}
	}
	return ""
}

// SetCleanupEnabled flips cleanup on/off immediately without touching the
// URL, model or stored API key. The resident reads config per dictation, so
// the change applies without a restart.
func (a *App) SetCleanupEnabled(enabled bool) string {
	cfg, err := config.Load("")
	if err != nil {
		return err.Error()
	}
	if enabled {
		name := cleanupProfileName(cfg)
		p, ok := cfg.LLMByKey(name)
		if name == "" || !ok || strings.TrimSpace(p.URL) == "" || strings.TrimSpace(p.Model) == "" {
			return "Add an AI provider first"
		}
	}
	cfg.Cleanup.Enabled = enabled
	if err := config.Save("", cfg); err != nil {
		return err.Error()
	}
	return ""
}

// CleanupOptionsInput persists the auto-saved cleanup style and bullet
// summary choice without changing provider configuration or credentials.
type CleanupOptionsInput struct {
	Style            string `json:"style"`
	SummarizeBullets bool   `json:"summarizeBullets"`
}

// SetCleanupOptions saves style and bullet summary immediately.
func (a *App) SetCleanupOptions(in CleanupOptionsInput) string {
	cfg, err := config.Load("")
	if err != nil {
		return err.Error()
	}
	style, serr := config.NormalizeCleanupStyle(in.Style)
	if serr != nil {
		return serr.Error()
	}
	cfg.Cleanup.Style = style
	cfg.Cleanup.SummarizeBullets = in.SummarizeBullets
	if err := config.Save("", cfg); err != nil {
		return err.Error()
	}
	return ""
}

// SetCleanupProvider switches cleanup.profile to an existing provider
// without touching its URL, model, headers or stored key.
func (a *App) SetCleanupProvider(name string) string {
	name = strings.TrimSpace(name)
	if name == "" || name == "__add__" {
		return "Provider name is required"
	}
	cfg, err := config.Load("")
	if err != nil {
		return err.Error()
	}
	profile, ok := cfg.LLMByKey(name)
	if !ok {
		return "unknown provider " + name
	}
	if cfg.Cleanup.Enabled && (strings.TrimSpace(profile.URL) == "" || strings.TrimSpace(profile.Model) == "") {
		return "Base URL and model are required to enable cleanup"
	}
	cfg.Cleanup.Profile = name
	if err := config.Save("", cfg); err != nil {
		return err.Error()
	}
	return ""
}

// SetKeepBarVisibleWhenIdle persists whether the resident bar stays visible
// at rest and asks a running bar to apply it right away.
func (a *App) SetKeepBarVisibleWhenIdle(enabled bool) string {
	cfg, err := config.Load("")
	if err != nil {
		return err.Error()
	}
	cfg.Dictation.KeepBarVisibleWhenIdle = enabled
	if err := config.Save("", cfg); err != nil {
		return err.Error()
	}
	if residentRunning() {
		if err := livecontrol.SendRefreshBar(); err != nil {
			return "saved, bar refresh failed: " + err.Error()
		}
	}
	return ""
}

// DictionaryInput is the dictionary editor save payload.
type DictionaryInput struct {
	Entries []dictionary.Entry `json:"entries"`
}

// DictionaryResult returns normalized entries or a validation error.
type DictionaryResult struct {
	Entries []dictionary.Entry `json:"entries"`
	Error   string             `json:"error,omitempty"`
}

// SaveDictionary persists the personal dictionary after normalization and
// duplicate validation.
func (a *App) SaveDictionary(in DictionaryInput) DictionaryResult {
	cfg, err := config.Load("")
	if err != nil {
		return DictionaryResult{Error: err.Error()}
	}
	cfg.Dictionary = in.Entries
	norm, err := dictionary.Normalize(cfg.Dictionary)
	if err != nil {
		return DictionaryResult{Error: err.Error()}
	}
	cfg.Dictionary = norm
	if err := config.Save("", cfg); err != nil {
		return DictionaryResult{Error: err.Error()}
	}
	return DictionaryResult{Entries: append([]dictionary.Entry(nil), cfg.Dictionary...)}
}

// DictionarySuggestionsResult is the history scan for proposed entries.
type DictionarySuggestionsResult struct {
	Suggestions []dictionary.Suggestion `json:"suggestions"`
	Scanned     int                     `json:"scanned"`
	Error       string                  `json:"error,omitempty"`
}

// SuggestDictionaryTerms compares the raw and cleaned text of recent
// dictations and proposes entries. It never writes the dictionary.
func (a *App) SuggestDictionaryTerms(limit int) DictionarySuggestionsResult {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	st, err := a.openStore()
	if err != nil {
		return DictionarySuggestionsResult{Error: err.Error()}
	}
	items, err := st.ListDictations(context.Background(), "", limit)
	if err != nil {
		return DictionarySuggestionsResult{Error: err.Error()}
	}
	cfg, err := config.Load("")
	if err != nil {
		return DictionarySuggestionsResult{Error: err.Error()}
	}
	pairs := make([]dictionary.Pair, 0, len(items))
	for _, item := range items {
		if strings.TrimSpace(item.RawText) == "" || strings.TrimSpace(item.Text) == "" {
			continue
		}
		if item.RawText == item.Text {
			continue
		}
		pairs = append(pairs, dictionary.Pair{Raw: item.RawText, Cleaned: item.Text})
	}
	return DictionarySuggestionsResult{
		Suggestions: dictionary.Suggest(pairs, cfg.Dictionary),
		Scanned:     len(pairs),
	}
}

// DictationInput is the dictation card save payload (hotkey is applied
// separately via ApplyHotkey).
type DictationInput struct {
	Language   string `json:"language"`
	Model      string `json:"model"`
	Device     string `json:"device"`
	HoldToTalk bool   `json:"holdToTalk"`
}

func normalizeASRDevice(device string) (string, error) {
	device = strings.TrimSpace(device)
	if device == "" {
		device = "auto"
	}
	switch device {
	case "auto", "gpu", "cpu":
		return device, nil
	default:
		return "", fmt.Errorf("device must be auto, gpu or cpu, got %q", device)
	}
}

// SaveDictation persists language, model selection and dictation device.
// Model or language changes restart the resident bar if it is running.
func (a *App) SaveDictation(in DictationInput) string {
	cfg, err := config.Load("")
	if err != nil {
		return err.Error()
	}
	oldModelID := strings.TrimSpace(cfg.Asr.Model)
	oldLang := cfg.Language
	oldDevice := cfg.Asr.DictationBackend()
	oldResolved, _ := model.ResolveConfig(cfg)
	oldPath := oldResolved.Path
	device, derr := normalizeASRDevice(in.Device)
	if derr != nil {
		return derr.Error()
	}
	lang := strings.TrimSpace(in.Language)
	if lang == "" {
		lang = "en"
	}
	modelID := strings.TrimSpace(in.Model)
	if modelID == "" {
		modelID = model.ModelAuto
	}
	entry, merr := model.EntryForSelection(modelID, lang)
	if merr != nil {
		return merr.Error()
	}
	if !entry.SupportsLanguage(lang) {
		return entry.Name + " does not support " + model.NormalizeLanguage(lang)
	}
	resolved, rerr := model.ResolveModel(modelID, lang, cfg.Asr.ParakeetModelPath)
	if rerr != nil {
		return rerr.Error()
	}
	if !model.Exists(resolved.Path) {
		return "model not downloaded: " + entry.Name
	}
	oldHold := cfg.Dictation.HoldToTalk
	cfg.Language = lang
	cfg.Asr.Model = modelID
	cfg.Asr.DictationDevice = device
	cfg.Dictation.HoldToTalk = in.HoldToTalk
	if err := config.Save("", cfg); err != nil {
		return err.Error()
	}
	changed := modelID != oldModelID || lang != oldLang || device != oldDevice || resolved.Path != oldPath
	if changed && residentRunning() {
		go restartResident()
	}
	if holdChanged := in.HoldToTalk != oldHold; holdChanged {
		go func() { _, _ = a.bindRuntimeHotkey(context.Background()) }()
	}
	return ""
}

// HistoryInput is the History card save payload.
type HistoryInput struct {
	Mode string `json:"mode"`
}

// SaveHistory persists where completed dictations are saved. The resident
// reads config per completed dictation, so no restart is needed.
func (a *App) SaveHistory(in HistoryInput) string {
	cfg, err := config.Load("")
	if err != nil {
		return err.Error()
	}
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	switch mode {
	case "off", "local", "cloud":
	default:
		return "history mode must be off, local or cloud"
	}
	cfg.History.Mode = mode
	if err := config.Save("", cfg); err != nil {
		return err.Error()
	}
	return ""
}

// MeetingsInput is the Meetings card save payload.
type MeetingsInput struct {
	MicrophoneDevice  string `json:"microphoneDevice"`
	SystemAudioDevice string `json:"systemAudioDevice"`
	MicMutedByDefault bool   `json:"micMutedByDefault"`
	AutoDetect        bool   `json:"autoDetect"`
	Device            string `json:"device"`
	CleanupEnabled    bool   `json:"cleanupEnabled"`
	NotesEnabled      bool   `json:"notesEnabled"`
	CalendarPrompt    bool   `json:"calendarPrompt"`
}

// SaveMeetings persists the selected system-audio monitor source ("" =
// follow the default output sink's monitor).
func (a *App) SaveMeetings(in MeetingsInput) string {
	cfg, err := config.Load("")
	if err != nil {
		return err.Error()
	}
	device, derr := normalizeASRDevice(in.Device)
	if derr != nil {
		return derr.Error()
	}
	cfg.Meetings.MicrophoneDevice = strings.TrimSpace(in.MicrophoneDevice)
	cfg.Meetings.SystemAudioDevice = strings.TrimSpace(in.SystemAudioDevice)
	cfg.Meetings.MicMutedByDefault = in.MicMutedByDefault
	if meetingDetectionSupported() {
		cfg.Meetings.AutoDetect = in.AutoDetect
	} else {
		cfg.Meetings.AutoDetect = false
	}
	cfg.Meetings.CleanupEnabled = in.CleanupEnabled
	cfg.Meetings.NotesEnabled = in.NotesEnabled
	cfg.Meetings.CalendarPrompt = in.CalendarPrompt
	cfg.Asr.MeetingsDevice = device
	if err := config.Save("", cfg); err != nil {
		return err.Error()
	}
	a.syncMeetingWatcher()
	a.syncCalendarPromptWatcher()
	return ""
}

// AdvancedInput is the Advanced card save payload.
type AdvancedInput struct {
	EngineCommand    string `json:"engineCommand"`
	WhisperModelPath string `json:"whisperModelPath"`
	Debug            bool   `json:"debug"`
	Finalize         string `json:"finalize"`
}

// SaveAdvanced persists engine command, whisper model path and debug.
func (a *App) SaveAdvanced(in AdvancedInput) string {
	cfg, err := config.Load("")
	if err != nil {
		return err.Error()
	}
	cfg.Engine.Command = strings.TrimSpace(in.EngineCommand)
	cfg.ModelPath = strings.TrimSpace(in.WhisperModelPath)
	cfg.Debug = in.Debug
	cfg.Asr.Finalize = strings.TrimSpace(in.Finalize)
	if err := config.Save("", cfg); err != nil {
		return err.Error()
	}
	return ""
}

// DangerInput is the Danger zone card save payload.
type DangerInput struct {
	GraceMS        int     `json:"graceMs"`
	VadSensitivity float64 `json:"vadSensitivity"`
	LivePreviewMS  int     `json:"livePreviewMs"`
}

// SaveAppearance stores the theme shared by the dashboard and both bars.
func (a *App) SaveAppearance(theme string) string {
	cfg, err := config.Load("")
	if err != nil {
		return err.Error()
	}
	cfg.UI.Theme = strings.TrimSpace(theme)
	if err := config.Save("", cfg); err != nil {
		return err.Error()
	}
	return ""
}

// SetBarTheme pushes a resolved theme to the resident dictation bar so it
// changes without a restart. No resident means nothing to do.
func (a *App) SetBarTheme(theme string) string {
	if !residentRunning() {
		return ""
	}
	theme = strings.ToLower(strings.TrimSpace(theme))
	if theme != config.ThemeDark && theme != config.ThemeLight {
		return "theme must be dark or light"
	}
	if err := livecontrol.SendTheme(theme); err != nil {
		return err.Error()
	}
	return ""
}

// SaveDanger persists grace and VAD sensitivity. Values are re-read by
// the resident per delivery / per session, no restart needed.
func (a *App) SaveDanger(in DangerInput) string {
	cfg, err := config.Load("")
	if err != nil {
		return err.Error()
	}
	cfg.Delivery.GraceMS = in.GraceMS
	cfg.Asr.VadSensitivity = in.VadSensitivity
	cfg.Meetings.LivePreviewMS = in.LivePreviewMS
	if err := config.Save("", cfg); err != nil {
		return err.Error()
	}
	return ""
}

// HotkeyApplyResult is returned by ApplyHotkey so Settings can report
// which backend handled the shortcut or a clear error.
type HotkeyApplyResult struct {
	Error   string `json:"error,omitempty"`
	Backend string `json:"backend,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// ApplyHotkey validates the hotkey, saves it to config and rebinds the
// runtime backend. The UI reports the selected backend and any backend
// error without hiding the manual setup fallback.
func (a *App) ApplyHotkey(hotkeyStr string) HotkeyApplyResult {
	env := platform.Detect()
	if !env.CanAutoHotkey {
		return HotkeyApplyResult{Error: "automatic hotkey setup is not available on this desktop: " + env.HotkeyNote}
	}
	parsed, err := hotkey.Parse(hotkeyStr)
	if err != nil {
		return HotkeyApplyResult{Error: err.Error()}
	}
	cfg, err := config.Load("")
	if err != nil {
		return HotkeyApplyResult{Error: err.Error()}
	}
	cfg.Hotkey = parsed.String()
	if err := config.Save("", cfg); err != nil {
		return HotkeyApplyResult{Error: err.Error()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	info, err := a.rebindRuntimeHotkey(ctx, parsed)
	if err != nil {
		return HotkeyApplyResult{Error: "bind hotkey: " + err.Error(), Backend: string(info.Backend), Detail: info.Detail}
	}
	return HotkeyApplyResult{Backend: string(info.Backend), Detail: info.Detail}
}

// ModelsResult is the endpoint model list fetch result.
type ModelsResult struct {
	Models []string `json:"models"`
	Error  string   `json:"error,omitempty"`
}

// resolveKey uses the provided key or falls back to the keyring entry for
// the cleanup profile.
func resolveKey(apiKey string) string {
	if k := strings.TrimSpace(apiKey); k != "" {
		return k
	}
	if cfg, err := config.Load(""); err == nil {
		if name := cleanupProfileName(cfg); name != "" {
			if k, kerr := secrets.Get("llm:" + name); kerr == nil {
				return k
			}
		}
	}
	return ""
}

func gatewayHeaders(gatewayID string) map[string]string {
	gatewayID = strings.TrimSpace(gatewayID)
	if gatewayID == "" {
		return nil
	}
	return map[string]string{"cf-aig-gateway-id": gatewayID}
}

// FetchModels fetches the endpoint's model list using the current form
// values (unsaved key allowed, in memory only; falls back to the keyring).
// Cloudflare REST bases use the Cloudflare model search route.
func (a *App) FetchModels(url, apiKey, gatewayID string) ModelsResult {
	url = strings.TrimSpace(url)
	if url == "" {
		return ModelsResult{Error: "Base URL is required"}
	}
	key := resolveKey(apiKey)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ids, err := llm.ListModelsWithHeaders(ctx, url, key, gatewayHeaders(gatewayID))
	if err != nil {
		return ModelsResult{Error: llm.DescribeError(err)}
	}
	return ModelsResult{Models: ids}
}

// resolveModelSelection resolves a Settings model selection (auto or an
// explicit catalog id) and language; empty model/language use the saved
// config. Returns a clear error for unknown ids.
func resolveModelSelection(modelID, language string) (model.CatalogEntry, error) {
	cfg, err := config.Load("")
	if err != nil {
		cfg = config.Defaults()
	}
	if strings.TrimSpace(modelID) == "" {
		modelID = cfg.Asr.Model
	}
	if strings.TrimSpace(language) == "" {
		language = cfg.Language
	}
	return model.EntryForSelection(modelID, language)
}

// DownloadModel downloads the selected catalog model (auto resolves from
// language) into the app data dir and emits "model-progress" events. After
// a successful download the resident bar is restarted so it loads warm.
func (a *App) DownloadModel(modelID, language string) string {
	entry, err := resolveModelSelection(modelID, language)
	if err != nil {
		return err.Error()
	}
	dest := model.Destination(entry)
	err = entry.Artifact().Download(context.Background(), dest, func(done, total int64) {
		if a.ctx == nil {
			return
		}
		pct := -1
		if total > 0 {
			pct = int(done * 100 / total)
		}
		wailsruntime.EventsEmit(a.ctx, "model-progress", map[string]any{
			"done": done, "total": total, "percent": pct, "modelId": entry.ID, "name": entry.Name,
		})
	})
	if err != nil {
		return err.Error()
	}
	if residentRunning() {
		go restartResident()
	}
	return ""
}

// DeleteModel removes the downloaded catalog model from the app data dir so
// it can be downloaded again. The resident bar is stopped if running.
func (a *App) DeleteModel(modelID, language string) string {
	entry, err := resolveModelSelection(modelID, language)
	if err != nil {
		return err.Error()
	}
	dest := model.Destination(entry)
	if !model.Exists(dest) {
		return "model file not found at " + dest
	}
	if err := os.Remove(dest); err != nil {
		return err.Error()
	}
	_ = os.Remove(dest + ".part")
	if residentRunning() {
		_ = livecontrol.SendQuit()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) && residentRunning() {
			time.Sleep(80 * time.Millisecond)
		}
	}
	return ""
}

// TestCleanup runs a sample through the cleanup prompt using the current
// form values (unsaved URL/model/key allowed, key stays in memory; empty
// key falls back to the keyring). Returns "error: ..." on failure.
func (a *App) TestCleanup(sample, url, model, apiKey, style string, summarizeBullets bool, gatewayID string) string {
	url = strings.TrimSpace(url)
	model = strings.TrimSpace(model)
	if url == "" {
		return "error: Base URL is required"
	}
	if model == "" {
		return "error: Model is required"
	}
	key := resolveKey(apiKey)
	sample = strings.TrimSpace(sample)
	if sample == "" {
		sample = "um so like yeah I think we should probably you know start on the panel"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var dictEntries []dictionary.Entry
	if cfg, cerr := config.Load(""); cerr == nil {
		dictEntries = cfg.Dictionary
	}
	out, err := llm.CleanWithOptions(ctx, llm.CleanOptions{
		BaseURL:          url,
		Model:            model,
		APIKey:           key,
		Headers:          gatewayHeaders(gatewayID),
		Style:            style,
		SummarizeBullets: summarizeBullets,
		DictionaryPrompt: dictionary.Prompt(dictEntries),
	}, sample)
	if err != nil {
		return "error: " + llm.DescribeError(err)
	}
	return dictionary.Replace(out, dictEntries)
}

// ---------- Meetings module ----------

// meetingPreview is one in-progress meeting capture. PCM is streamed both
// to disk (SessionAudio WAV writers) and to the live preview buffers while
// read loops emit RMS level events. Stop finalizes the WAVs, marks the
// session, and runs the final-pass ASR over the stored files.
type meetingPreview struct {
	mic, system  *audio.Stream
	start        time.Time
	sessionID    string
	title        string
	micDevice    string
	systemDevice string
	micLabel     string
	systemLabel  string
	micMuteMu    sync.Mutex
	micMuted     bool
	audio        *meetings.SessionAudio

	audioErrMu sync.Mutex
	audioErr   error

	micMu, systemMu   sync.Mutex
	micBuf, systemBuf bytes.Buffer
	wg                sync.WaitGroup

	liveStop     chan struct{}
	liveDone     chan struct{}
	liveCancel   context.CancelFunc
	liveOnce     sync.Once
	engMu        sync.Mutex
	eng          steno.Engine
	tx           steno.Transcriber
	decodeMu     sync.Mutex
	liveTextMu   sync.Mutex
	liveMic      string
	liveSystem   string
	liveSegments []meetings.LiveSegment

	liveStateMu sync.Mutex
	micLive     *meetings.LiveChannel
	sysLive     *meetings.LiveChannel

	summaryMu      sync.Mutex
	summaryRunning bool
	summaryCancel  context.CancelFunc
}

func (mp *meetingPreview) stopLive() {
	mp.liveOnce.Do(func() {
		if mp.liveCancel != nil {
			mp.liveCancel()
		}
		if mp.liveStop != nil {
			close(mp.liveStop)
		}
	})
}

func (mp *meetingPreview) recordAudioError(err error) {
	if err == nil {
		return
	}
	mp.audioErrMu.Lock()
	if mp.audioErr == nil {
		mp.audioErr = err
	}
	mp.audioErrMu.Unlock()
}

func (mp *meetingPreview) audioError() error {
	mp.audioErrMu.Lock()
	defer mp.audioErrMu.Unlock()
	return mp.audioErr
}

func (mp *meetingPreview) isMicMuted() bool {
	mp.micMuteMu.Lock()
	defer mp.micMuteMu.Unlock()
	return mp.micMuted
}

func (mp *meetingPreview) setMicMuted(muted bool) {
	mp.micMuteMu.Lock()
	mp.micMuted = muted
	mp.micMuteMu.Unlock()
}

func (mp *meetingPreview) writeAudio(channel string, pcm []byte) error {
	if mp.audio == nil || len(pcm) == 0 {
		return nil
	}
	if channel == "me" {
		return mp.audio.WriteMic(pcm)
	}
	return mp.audio.WriteSystem(pcm)
}

// MeetingPreviewState is what the Meetings page renders while idle/recording.
type MeetingPreviewState struct {
	Recording        bool                   `json:"recording"`
	SessionID        string                 `json:"sessionId,omitempty"`
	Title            string                 `json:"title,omitempty"`
	MicrophoneDevice string                 `json:"microphoneDevice,omitempty"`
	SystemDevice     string                 `json:"systemDevice,omitempty"`
	StartedAtMillis  int64                  `json:"startedAtMillis,omitempty"`
	MicMuted         bool                   `json:"micMuted"`
	MicText          string                 `json:"micText,omitempty"`
	SystemText       string                 `json:"systemText,omitempty"`
	Segments         []meetings.LiveSegment `json:"segments,omitempty"`
	Summaries        []store.Summary        `json:"summaries,omitempty"`
	Error            string                 `json:"error,omitempty"`
}

// MeetingSaveResult is returned by StopMeeting and RetryMeetingTranscribe.
type MeetingSaveResult struct {
	SessionID  string               `json:"sessionId,omitempty"`
	Error      string               `json:"error,omitempty"`
	Notice     string               `json:"notice,omitempty"`
	Segments   int                  `json:"segments"`
	MicText    string               `json:"micText"`
	SystemText string               `json:"systemText"`
	Detail     *store.SessionDetail `json:"detail,omitempty"`
}

func (a *App) meetingPreviewStateLocked() MeetingPreviewState {
	if a.meeting != nil {
		mp := a.meeting
		mp.liveTextMu.Lock()
		mic, sys := mp.liveMic, mp.liveSystem
		segs := append([]meetings.LiveSegment(nil), mp.liveSegments...)
		mp.liveTextMu.Unlock()
		return MeetingPreviewState{
			Recording:        true,
			SessionID:        mp.sessionID,
			Title:            mp.title,
			MicrophoneDevice: mp.micLabel,
			SystemDevice:     mp.systemLabel,
			StartedAtMillis:  mp.start.UnixMilli(),
			MicMuted:         mp.isMicMuted(),
			MicText:          mic,
			SystemText:       sys,
			Segments:         segs,
			Summaries:        a.listMeetingSummaries(mp.sessionID),
		}
	}
	st := MeetingPreviewState{}
	if cfg, err := config.Load(""); err == nil {
		st.MicrophoneDevice, st.SystemDevice = meetingDeviceLabels(context.Background(), cfg.Meetings.MicrophoneDevice, cfg.Meetings.SystemAudioDevice)
		st.MicMuted = cfg.Meetings.MicMutedByDefault
	} else {
		st.Error = err.Error()
	}
	return st
}

// MeetingPreviewState reports current capture status and configured devices.
func (a *App) MeetingPreviewState() MeetingPreviewState {
	a.meetingMu.Lock()
	defer a.meetingMu.Unlock()
	return a.meetingPreviewStateLocked()
}

// StartMeeting begins dual-channel capture and streams it to disk:
// mic as channel "me", configured system monitor as "other" (default output
// monitor when unset). A session row starts in status=recording.
func (a *App) StartMeeting(title string) MeetingPreviewState {
	a.meetingMu.Lock()
	defer a.meetingMu.Unlock()
	if a.meeting != nil {
		st := a.meetingPreviewStateLocked()
		st.Error = "a meeting is already recording"
		return st
	}
	cfg, err := config.Load("")
	if err != nil {
		return MeetingPreviewState{Error: err.Error()}
	}
	micDevice := strings.TrimSpace(cfg.Meetings.MicrophoneDevice)
	sysDevice := strings.TrimSpace(cfg.Meetings.SystemAudioDevice)
	micLabel, sysLabel := meetingDeviceLabels(context.Background(), micDevice, sysDevice)
	if sysDevice == "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		dev, derr := audio.DefaultSystemSource(ctx)
		cancel()
		if derr != nil {
			return MeetingPreviewState{Error: "computer audio source: " + derr.Error()}
		}
		sysDevice = dev
	}
	start := time.Now()
	title = strings.TrimSpace(title)
	if title == "" {
		title = meetings.DefaultTitle(start)
	}
	mic, err := audio.StartStream(context.Background(), audio.Options{Device: micDevice})
	if err != nil {
		return MeetingPreviewState{Error: "mic capture: " + err.Error()}
	}
	system, err := audio.StartStream(context.Background(), audio.Options{Device: sysDevice})
	if err != nil {
		mic.Cancel()
		return MeetingPreviewState{Error: "system capture: " + err.Error()}
	}
	dataDir, err := config.DefaultDataDir()
	if err != nil {
		mic.Cancel()
		system.Cancel()
		return MeetingPreviewState{Error: err.Error()}
	}
	st, err := a.openStore()
	if err != nil {
		mic.Cancel()
		system.Cancel()
		return MeetingPreviewState{Error: err.Error()}
	}
	sess, err := st.CreateSession(context.Background(), store.Session{
		Title:        title,
		Kind:         store.KindMeeting,
		Status:       store.StatusRecording,
		StartedAt:    start,
		MicDevice:    micDevice,
		SystemDevice: sysDevice,
	})
	if err != nil {
		mic.Cancel()
		system.Cancel()
		return MeetingPreviewState{Error: err.Error()}
	}
	sa, err := meetings.OpenSessionAudio(dataDir, sess.ID, 16000, 1)
	if err != nil {
		_ = st.DeleteSession(context.Background(), sess.ID)
		mic.Cancel()
		system.Cancel()
		return MeetingPreviewState{Error: err.Error()}
	}
	if err := st.SetSessionAudio(context.Background(), sess.ID, micDevice, sysDevice, sa.MicPath, sa.SystemPath); err != nil {
		_ = sa.Discard()
		_ = st.DeleteSession(context.Background(), sess.ID)
		mic.Cancel()
		system.Cancel()
		return MeetingPreviewState{Error: err.Error()}
	}
	liveCtx, liveCancel := context.WithCancel(context.Background())
	mp := &meetingPreview{
		mic:          mic,
		system:       system,
		start:        start,
		sessionID:    sess.ID,
		title:        title,
		micDevice:    micDevice,
		systemDevice: sysDevice,
		micLabel:     micLabel,
		systemLabel:  sysLabel,
		micMuted:     cfg.Meetings.MicMutedByDefault,
		audio:        sa,
		liveStop:     make(chan struct{}),
		liveDone:     make(chan struct{}),
		liveCancel:   liveCancel,
	}
	a.meeting = mp
	mp.wg.Add(2)
	go a.readMeetingStream(mp, "me", mic, &mp.micMu, &mp.micBuf)
	go a.readMeetingStream(mp, "other", system, &mp.systemMu, &mp.systemBuf)
	go a.runMeetingLive(mp, liveCtx)
	a.startMeetingBar(sess.ID, title, start, cfg.Meetings.MicMutedByDefault)
	return MeetingPreviewState{
		Recording:        true,
		SessionID:        sess.ID,
		Title:            title,
		MicrophoneDevice: micLabel,
		SystemDevice:     sysLabel,
		StartedAtMillis:  start.UnixMilli(),
		MicMuted:         cfg.Meetings.MicMutedByDefault,
	}
}

// serialTranscriber serializes Transcribe calls so the live preview pass
// and the final pass never use the model state concurrently.
type serialTranscriber struct {
	mu *sync.Mutex
	tx steno.Transcriber
}

func (s serialTranscriber) Transcribe(ctx context.Context, pcm []byte, format steno.AudioFormat) (steno.Transcript, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tx.Transcribe(ctx, pcm, format)
}

// runMeetingLive is the incremental provisional live pass: every ~1s it
// feeds only newly captured PCM into per-channel meetings.LiveChannel
// state and emits "meeting-live" text updates. Stop cancels it and the
// final pass replaces these provisional previews.
func (a *App) runMeetingLive(mp *meetingPreview, liveCtx context.Context) {
	defer close(mp.liveDone)
	cfg, err := config.Load("")
	if err != nil {
		a.emitMeetingLive("", "", nil, err.Error())
		return
	}
	eng, err := engines.BuildMeetings(cfg)
	if err != nil {
		a.emitMeetingLive("", "", nil, err.Error())
		return
	}
	loadCtx, loadCancel := context.WithTimeout(liveCtx, 120*time.Second)
	tx, err := eng.Load(loadCtx)
	loadCancel()
	if err != nil {
		if liveCtx.Err() == nil {
			a.emitMeetingLive("", "", nil, "engine load: "+err.Error())
		}
		return
	}
	mp.engMu.Lock()
	mp.eng = eng
	mp.tx = tx
	mp.engMu.Unlock()

	backend := "cpu"
	if b, ok := eng.(interface{ Backend() string }); ok && b.Backend() == "gpu" {
		backend = "gpu"
	}
	bar.Logf("meetings engine backend: %s", backend)
	intervalMS := meetings.LivePreviewIntervalMS(cfg.Meetings.LivePreviewMS, backend == "gpu")
	ticker := time.NewTicker(time.Duration(intervalMS) * time.Millisecond)
	defer ticker.Stop()
	stx := serialTranscriber{mu: &mp.decodeMu, tx: tx}
	opts := meetings.TranscribeOptions{
		MaxChunk:       10 * time.Second,
		Overlap:        time.Second,
		VadSensitivity: cfg.Asr.VadSensitivity,
		Model:          eng.Name(),
	}
	micLive := meetings.NewLiveChannel(meetings.ChannelMe, 16000, opts)
	sysLive := meetings.NewLiveChannel(meetings.ChannelOther, 16000, opts)
	mp.liveStateMu.Lock()
	mp.micLive, mp.sysLive = micLive, sysLive
	mp.liveStateMu.Unlock()
	micFed, sysFed := 0, 0
	for {
		select {
		case <-mp.liveStop:
			return
		case <-ticker.C:
			if liveCtx.Err() != nil {
				return
			}
			mp.micMu.Lock()
			micAll := mp.micBuf.Bytes()
			if micFed > len(micAll) {
				micFed = 0
			}
			micNew := bytes.Clone(micAll[micFed:])
			micFed = len(micAll)
			mp.micMu.Unlock()
			mp.systemMu.Lock()
			sysAll := mp.systemBuf.Bytes()
			if sysFed > len(sysAll) {
				sysFed = 0
			}
			sysNew := bytes.Clone(sysAll[sysFed:])
			sysFed = len(sysAll)
			mp.systemMu.Unlock()
			if len(micNew) == 0 && len(sysNew) == 0 {
				continue
			}
			micText := micLive.Snapshot()
			sysText := sysLive.Snapshot()
			if len(micNew) > 0 {
				micLive.Feed(micNew)
				if _, _, terr := micLive.Tick(liveCtx, stx); terr != nil {
					if liveCtx.Err() != nil {
						return
					}
					continue
				}
				micText = micLive.Snapshot()
			}
			if len(sysNew) > 0 {
				sysLive.Feed(sysNew)
				if _, _, terr := sysLive.Tick(liveCtx, stx); terr != nil {
					if liveCtx.Err() != nil {
						return
					}
					continue
				}
				sysText = sysLive.Snapshot()
			}
			merged := meetings.MergeLiveSegments(micLive.Segments(), sysLive.Segments())
			mp.liveTextMu.Lock()
			mp.liveMic, mp.liveSystem = micText, sysText
			mp.liveSegments = merged
			mp.liveTextMu.Unlock()
			a.emitMeetingLive(micText, sysText, merged, "")
		}
	}
}

func (mp *meetingPreview) beginSummary() (context.Context, func(), error) {
	mp.summaryMu.Lock()
	defer mp.summaryMu.Unlock()
	if mp.summaryRunning {
		return nil, nil, errors.New("summary already in progress")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	mp.summaryRunning = true
	mp.summaryCancel = cancel
	cleanup := func() {
		cancel()
		mp.summaryMu.Lock()
		mp.summaryRunning = false
		mp.summaryCancel = nil
		mp.summaryMu.Unlock()
	}
	return ctx, cleanup, nil
}

func (mp *meetingPreview) cancelSummary() {
	mp.summaryMu.Lock()
	cancel := mp.summaryCancel
	mp.summaryMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (a *App) emitMeetingProgress(stage string) {
	a.barTracker.Stage(stage)
	if a.ctx == nil {
		return
	}
	wailsruntime.EventsEmit(a.ctx, "meeting-progress", map[string]string{"stage": stage})
}

func (a *App) emitMeetingLive(mic, system string, segments []meetings.LiveSegment, errMsg string) {
	if a.ctx == nil {
		return
	}
	payload := map[string]any{"micText": mic, "systemText": system, "segments": segments}
	if errMsg != "" {
		payload["error"] = errMsg
	}
	wailsruntime.EventsEmit(a.ctx, "meeting-live", payload)
}

func (a *App) readMeetingStream(mp *meetingPreview, channel string, stream *audio.Stream, mu *sync.Mutex, buf *bytes.Buffer) {
	defer mp.wg.Done()
	chunk := make([]byte, 8192)
	var lastEmit time.Time
	for {
		n, err := stream.ReadChunk(chunk)
		if n > 0 {
			c := bytes.Clone(chunk[:n])
			if channel == "me" && mp.isMicMuted() {
				// Keep draining the mic stream (so it never blocks) while
				// feeding silence, preserving timeline alignment and VAD.
				c = make([]byte, n)
			}
			if werr := mp.writeAudio(channel, c); werr != nil {
				mp.recordAudioError(werr)
			}
			mu.Lock()
			buf.Write(c)
			mu.Unlock()
			if now := time.Now(); now.Sub(lastEmit) >= 45*time.Millisecond {
				lastEmit = now
				lvl := meetingLevel(c)
				a.barTracker.SetLevel(channel, lvl)
				if a.ctx != nil {
					wailsruntime.EventsEmit(a.ctx, "meeting-level", map[string]any{
						"channel": channel,
						"level":   lvl,
					})
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func meetingLevel(pcm []byte) float64 {
	n := len(pcm) / 2
	if n == 0 {
		return 0
	}
	var sum float64
	for i := 0; i < n; i++ {
		v := float64(int16(uint16(pcm[i*2])|uint16(pcm[i*2+1])<<8)) / 32768
		sum += v * v
	}
	rms := math.Sqrt(sum / float64(n))
	lvl := (rms - 0.015) * 10 // same gain mapping as the dictation bar
	if lvl < 0 {
		lvl = 0
	}
	return math.Min(1, lvl)
}

// stopCapture stops the live loop and both capture streams, flushes tails
// into buffers and WAV writers, and closes the WAV files.
func (a *App) stopCapture(mp *meetingPreview) error {
	mp.stopLive()
	if mp.liveDone != nil {
		<-mp.liveDone
	}
	type stopRes struct {
		tail []byte
		err  error
	}
	micCh := make(chan stopRes, 1)
	sysCh := make(chan stopRes, 1)
	go func() { p, e := mp.mic.Stop(); micCh <- stopRes{p, e} }()
	go func() { p, e := mp.system.Stop(); sysCh <- stopRes{p, e} }()
	micRes := <-micCh
	sysRes := <-sysCh
	mp.wg.Wait()

	var errs []error
	mp.micMu.Lock()
	if len(micRes.tail) > 0 {
		mp.micBuf.Write(micRes.tail)
	}
	mp.micMu.Unlock()
	mp.systemMu.Lock()
	if len(sysRes.tail) > 0 {
		mp.systemBuf.Write(sysRes.tail)
	}
	mp.systemMu.Unlock()
	if len(micRes.tail) > 0 {
		if err := mp.writeAudio("me", micRes.tail); err != nil {
			errs = append(errs, err)
		}
	}
	if len(sysRes.tail) > 0 {
		if err := mp.writeAudio("other", sysRes.tail); err != nil {
			errs = append(errs, err)
		}
	}
	errs = append(errs, micRes.err, sysRes.err, mp.audioError())
	if mp.audio != nil {
		errs = append(errs, mp.audio.Close())
	}
	return errors.Join(errs...)
}

// SetMeetingMicMuted mutes or unmutes only steno's mic channel for the
// active meeting. Silent frames keep timestamps aligned while muted.
func (a *App) SetMeetingMicMuted(muted bool) MeetingPreviewState {
	a.meetingMu.Lock()
	defer a.meetingMu.Unlock()
	if a.meeting == nil {
		return MeetingPreviewState{Error: "no meeting is recording"}
	}
	a.meeting.setMicMuted(muted)
	a.barTracker.SetMuted(muted)
	st := a.meetingPreviewStateLocked()
	st.Error = ""
	return st
}

func detailPointer(st *store.Store, ctx context.Context, sessionID string) *store.SessionDetail {
	detail, err := st.GetSession(ctx, sessionID)
	if err != nil {
		return nil
	}
	return &detail
}

var errMeetingStopping = errors.New("meeting is already stopping")

// claimMeetingStop marks the active meeting as stopping so the dashboard
// and compact bar cannot start two final passes for one capture.
func (a *App) claimMeetingStop() (*meetingPreview, error) {
	a.meetingMu.Lock()
	defer a.meetingMu.Unlock()
	if a.meeting == nil {
		return nil, errString("no meeting is recording")
	}
	if a.meetingStopping {
		return nil, errMeetingStopping
	}
	a.meetingStopping = true
	a.meeting.cancelSummary()
	return a.meeting, nil
}

// StopMeeting stops capture, finalizes the stored WAVs, marks the session
// completed, and runs the final-pass chunked ASR over both stored channels.
// On transcription failure the audio and session row stay saved as failed.
func (a *App) StopMeeting() MeetingSaveResult {
	mp, err := a.claimMeetingStop()
	if err != nil {
		return MeetingSaveResult{Error: err.Error()}
	}
	return a.stopMeetingCaptured(mp)
}

func (a *App) stopMeetingCaptured(mp *meetingPreview) MeetingSaveResult {
	defer func() {
		a.meetingMu.Lock()
		if a.meeting == mp {
			a.meeting = nil
		}
		a.meetingStopping = false
		a.meetingMu.Unlock()
		a.stopMeetingBar()
	}()
	a.emitMeetingProgress("stopping")
	// Once saving starts the dashboard owns the flow and shows progress.
	// Close the compact bar immediately instead of showing save state twice.
	a.stopMeetingBar()
	captureErr := a.stopCapture(mp)
	duration := time.Since(mp.start).Milliseconds()
	if duration < 0 {
		duration = 0
	}
	a.meetingMu.Lock()
	if a.meeting == mp {
		a.meeting = nil
	}
	a.meetingMu.Unlock()

	ctx := context.Background()
	st, err := a.openStore()
	if err != nil {
		return MeetingSaveResult{SessionID: mp.sessionID, Error: err.Error()}
	}
	if captureErr != nil {
		_ = st.EndSession(ctx, mp.sessionID, duration, store.StatusFailed)
		res := MeetingSaveResult{SessionID: mp.sessionID, Error: "capture failed: " + captureErr.Error()}
		res.Detail = detailPointer(st, ctx, mp.sessionID)
		return res
	}
	if err := st.EndSession(ctx, mp.sessionID, duration, store.StatusCompleted); err != nil {
		res := MeetingSaveResult{SessionID: mp.sessionID, Error: err.Error()}
		res.Detail = detailPointer(st, ctx, mp.sessionID)
		return res
	}

	var eng steno.Engine
	mp.engMu.Lock()
	eng = mp.eng
	tx := mp.tx
	mp.engMu.Unlock()
	cfg, err := config.Load("")
	if err != nil {
		return a.failTranscription(st, ctx, mp, nil, err)
	}
	if eng == nil || tx == nil {
		eng, err = engines.BuildMeetings(cfg)
		if err != nil {
			return a.failTranscription(st, ctx, mp, nil, err)
		}
		loadCtx, loadCancel := context.WithTimeout(context.Background(), 120*time.Second)
		tx, err = eng.Load(loadCtx)
		loadCancel()
		if err != nil {
			_ = eng.Unload()
			return a.failTranscription(st, ctx, mp, nil, err)
		}
	}
	defer func() {
		mp.engMu.Lock()
		mp.eng, mp.tx = nil, nil
		mp.engMu.Unlock()
		_ = eng.Unload()
	}()

	txCtx, txCancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer txCancel()
	stx := serialTranscriber{mu: &mp.decodeMu, tx: tx}
	a.emitMeetingProgress("transcribing")
	mp.liveStateMu.Lock()
	micLive, sysLive := mp.micLive, mp.sysLive
	mp.liveStateMu.Unlock()
	if micLive != nil && sysLive != nil {
		// Reuse committed live chunks and finalize only the uncommitted
		// tail instead of re-decoding the whole meeting.
		mp.micMu.Lock()
		micPCM := bytes.Clone(mp.micBuf.Bytes())
		mp.micMu.Unlock()
		mp.systemMu.Lock()
		sysPCM := bytes.Clone(mp.systemBuf.Bytes())
		mp.systemMu.Unlock()
		micSegs, ferr := micLive.Finalize(txCtx, stx, micPCM)
		if ferr != nil {
			return a.failTranscription(st, ctx, mp, nil, ferr)
		}
		sysSegs, ferr := sysLive.Finalize(txCtx, stx, sysPCM)
		if ferr != nil {
			return a.failTranscription(st, ctx, mp, nil, ferr)
		}
		all := append(micSegs, sysSegs...)
		segs, serr := meetings.ReplaceTranscribedSegments(txCtx, st, mp.sessionID, all)
		if serr != nil {
			return a.failTranscription(st, ctx, mp, nil, serr)
		}
		return a.finishMeetingSave(ctx, st, mp.sessionID, len(segs), cfg)
	}
	opts := meetings.TranscribeOptions{
		MaxChunk:       10 * time.Second,
		Overlap:        time.Second,
		VadSensitivity: cfg.Asr.VadSensitivity,
		Model:          eng.Name(),
	}
	segs, err := meetings.TranscribeSession(txCtx, st, stx, mp.sessionID, opts)
	if err != nil {
		return a.failTranscription(st, ctx, mp, segs, err)
	}
	return a.finishMeetingSave(ctx, st, mp.sessionID, len(segs), cfg)
}

func (a *App) finishMeetingSave(ctx context.Context, st *store.Store, sessionID string, segmentCount int, cfg *config.Config) MeetingSaveResult {
	a.emitMeetingProgress("cleanup")
	cleanupErr := meetings.RemoveSessionAudio(ctx, st, sessionID)
	res := MeetingSaveResult{SessionID: sessionID, Segments: segmentCount}
	if cleanupErr != nil {
		res.Error = "transcript saved, audio cleanup failed: " + cleanupErr.Error()
	}
	if cfg != nil && (cfg.Meetings.CleanupEnabled || cfg.Meetings.NotesEnabled) {
		res.Notice = a.applyMeetingLLM(ctx, st, sessionID, cfg)
	}
	detail := detailPointer(st, ctx, sessionID)
	if detail != nil {
		res.MicText = sessionChannelText(*detail, store.ChannelMe)
		res.SystemText = sessionChannelText(*detail, store.ChannelOther)
		res.Detail = detail
	}
	return res
}

func (a *App) failTranscription(st *store.Store, ctx context.Context, mp *meetingPreview, _ []store.Segment, err error) MeetingSaveResult {
	_ = st.SetSessionStatus(ctx, mp.sessionID, store.StatusFailed)
	res := MeetingSaveResult{SessionID: mp.sessionID, Error: "transcription failed (audio saved): " + err.Error()}
	res.Detail = detailPointer(st, ctx, mp.sessionID)
	return res
}

// interruptMeeting finalizes an in-progress capture on shutdown without
// running ASR; the session is marked failed so it can be retried later.
func (a *App) interruptMeeting(mp *meetingPreview) {
	mp.cancelSummary()
	_ = a.stopCapture(mp)
	st, err := a.openStore()
	if err != nil {
		return
	}
	duration := time.Since(mp.start).Milliseconds()
	if duration < 0 {
		duration = 0
	}
	_ = st.EndSession(context.Background(), mp.sessionID, duration, store.StatusFailed)
}
