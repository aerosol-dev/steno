package main

import (
	"bytes"
	"context"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"steno"
	"steno/audio"
	"steno/config"
	"steno/internal/engines"
	"steno/internal/hotkey"
	"steno/livecontrol"
	"steno/llm"
	"steno/meetings"
	"steno/model"
	"steno/platform"
	"steno/secrets"
)

// App is the Wails-bound controller for steno (the Home / dashboard app).
// Modules are pages in the UI: Home (dictation) and Settings (cleanup,
// dictation, advanced, danger zone). The dashboard owns the resident
// dictation bar's lifecycle: opening the app warms it (hidden), closing
// the app stops it.
type App struct {
	ctx context.Context

	meetingMu sync.Mutex
	meeting   *meetingPreview
}

func NewApp() *App { return &App{} }

// Startup implements wails OnStartup: opening the steno app warms the
// resident dictation bar (model loaded, hidden, socket up) so the hotkey
// is active right away. The bar window is never shown until a session
// starts.
func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx
	// Bind the hotkey at runtime over Hyprland IPC while the app is open.
	// No host config edit is needed, which also makes it work in Flatpak.
	go func() { _ = a.bindRuntimeHotkey() }()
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
	if exe, err := os.Executable(); err == nil {
		sib := filepath.Join(filepath.Dir(exe), "steno")
		if _, serr := os.Stat(sib); serr == nil {
			return sib + " record"
		}
	}
	return "steno record"
}

// bindRuntimeHotkey reads the configured hotkey and ensures the Hyprland
// runtime bind points at this app's record command.
func (a *App) bindRuntimeHotkey() error {
	cfg, err := config.Load("")
	if err != nil {
		return err
	}
	p, err := hotkey.Parse(cfg.Hotkey)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return hotkey.EnsureRuntimeBind(ctx, p, dictationRecordCommand())
}

// Shutdown implements wails OnShutdown: closing the steno app stops the
// resident bar too. The bar never runs standalone.
func (a *App) Shutdown(ctx context.Context) {
	// Discard any in-progress meeting preview capture so no child
	// recorder outlives the app.
	a.meetingMu.Lock()
	mp := a.meeting
	a.meeting = nil
	a.meetingMu.Unlock()
	if mp != nil {
		mp.stopLive()
		mp.mic.Cancel()
		mp.system.Cancel()
	}
	// Remove the session hotkey bind the app added (hyprland IPC only;
	// missing/closed IPC is ignored).
	bctx, bcancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	_ = hotkey.ClearRuntimeBind(bctx)
	bcancel()
	if residentRunning() {
		_ = livecontrol.SendQuit()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) && residentRunning() {
			time.Sleep(80 * time.Millisecond)
		}
	}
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
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(exe), "steno-live")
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
		return errString("cannot locate steno-live binary")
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
		return errString("steno-live did not come up (see $XDG_RUNTIME_DIR/steno/live.log)")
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
			return a.dictationState(errString("steno-live did not exit"))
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

// CleanupView is the LLM cleanup card (single "cleanup" profile).
type CleanupView struct {
	Enabled   bool   `json:"enabled"`
	URL       string `json:"url"`
	Model     string `json:"model"`
	KeyStored bool   `json:"keyStored"`
}

// DictationView is the dictation card.
type DictationView struct {
	Hotkey           string   `json:"hotkey"`
	Language         string   `json:"language"`
	ModelPath        string   `json:"modelPath"`
	Models           []string `json:"models"`
	ModelExists      bool     `json:"modelExists"`
	FlatpakAutostart string   `json:"flatpakAutostart,omitempty"`
}

// MeetingsView is the Meetings settings card: which system-audio monitor
// source the "other" channel captures (empty = default output monitor).
type MeetingsView struct {
	MicrophoneDevice   string                   `json:"microphoneDevice"`
	MicrophoneDevices  []audio.MicrophoneSource `json:"microphoneDevices"`
	SystemAudioDevice  string                   `json:"systemAudioDevice"`
	SystemAudioDevices []audio.SystemSource     `json:"systemAudioDevices"`
	DevicesError       string                   `json:"devicesError,omitempty"`
}

// AdvancedView is the collapsed Advanced card (read/write where sensible).
type AdvancedView struct {
	EngineCommand    string `json:"engineCommand"`
	WhisperModelPath string `json:"whisperModelPath"`
	Debug            bool   `json:"debug"`
	AsrMode          string `json:"asrMode"`
	AsrDictation     string `json:"asrDictation"`
	AsrMeetings      string `json:"asrMeetings"`
}

// DangerView is the collapsed Danger zone card.
type DangerView struct {
	GraceMS               int     `json:"graceMs"`
	VadSensitivity        float64 `json:"vadSensitivity"`
	DefaultGraceMS        int     `json:"defaultGraceMs"`
	DefaultVadSensitivity float64 `json:"defaultVadSensitivity"`
}

// SettingsView is everything the Settings page renders. It never includes
// a stored secret - only whether one exists.
type SettingsView struct {
	ConfigPath string        `json:"configPath"`
	Cleanup    CleanupView   `json:"cleanup"`
	Dictation  DictationView `json:"dictation"`
	Meetings   MeetingsView  `json:"meetings"`
	Advanced   AdvancedView  `json:"advanced"`
	Danger     DangerView    `json:"danger"`
	Env        platform.Info `json:"env"`
	Error      string        `json:"error,omitempty"`
}

func cleanupProfileName(cfg *config.Config) string {
	if cfg.Cleanup.Profile != "" {
		return cfg.Cleanup.Profile
	}
	return "cleanup"
}

// localModels scans the models directory for dictation model files.
// The location is per-OS (config.DefaultDataDir: Linux XDG data dir,
// macOS Application Support, Windows AppData). The active model is
// always included even if outside the directory.
func localModels(current string) []string {
	seen := map[string]bool{}
	var out []string
	if dir, err := config.DefaultDataDir(); err == nil {
		mdir := filepath.Join(dir, "models")
		if entries, err := os.ReadDir(mdir); err == nil {
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".bin") {
					continue
				}
				p := filepath.Join(mdir, e.Name())
				if !seen[p] {
					seen[p] = true
					out = append(out, p)
				}
			}
		}
	}
	if current != "" && !seen[current] {
		out = append(out, current)
	}
	sort.Strings(out)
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
	v.Cleanup.Enabled = cfg.Cleanup.Enabled
	name := cleanupProfileName(cfg)
	if p, ok := cfg.LLMByKey(name); ok {
		v.Cleanup.URL = p.URL
		v.Cleanup.Model = p.Model
	}
	if k, kerr := secrets.Get("llm:" + name); kerr == nil && k != "" {
		v.Cleanup.KeyStored = true
	}
	v.Dictation.Hotkey = platform.HotkeyDisplay(cfg.Hotkey)
	v.Dictation.Language = cfg.Language
	v.Dictation.ModelPath = cfg.Asr.ParakeetModelPath
	v.Dictation.Models = localModels(cfg.Asr.ParakeetModelPath)
	v.Dictation.ModelExists = model.Exists(model.Resolve(cfg.Asr.ParakeetModelPath))
	if v.Env.Flatpak {
		_, v.Dictation.FlatpakAutostart =
			platform.FlatpakBindLines(cfg.Hotkey, v.Env.FlatpakID)
	}
	v.Meetings.MicrophoneDevice = cfg.Meetings.MicrophoneDevice
	v.Meetings.SystemAudioDevice = cfg.Meetings.SystemAudioDevice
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
	def := config.Defaults()
	v.Danger.GraceMS = cfg.Delivery.GraceMS
	v.Danger.VadSensitivity = cfg.Asr.VadSensitivity
	v.Danger.DefaultGraceMS = def.Delivery.GraceMS
	v.Danger.DefaultVadSensitivity = def.Asr.VadSensitivity
	return v
}

// CleanupInput is the LLM cleanup card save payload. APIKey empty keeps
// the stored key; ClearKey removes it from the keyring.
type CleanupInput struct {
	Enabled  bool   `json:"enabled"`
	URL      string `json:"url"`
	Model    string `json:"model"`
	APIKey   string `json:"apiKey"`
	ClearKey bool   `json:"clearKey"`
}

// SaveCleanup persists cleanup settings and the keyring entry. Empty
// return means success, otherwise the error message for the UI.
func (a *App) SaveCleanup(in CleanupInput) string {
	cfg, err := config.Load("")
	if err != nil {
		return err.Error()
	}
	name := cleanupProfileName(cfg)
	cfg.Cleanup.Enabled = in.Enabled
	cfg.Cleanup.Profile = name

	url := strings.TrimSpace(in.URL)
	model := strings.TrimSpace(in.Model)
	if in.Enabled {
		if url == "" {
			return "Base URL is required to enable cleanup"
		}
		if model == "" {
			return "Model is required to enable cleanup"
		}
	}
	found := false
	for i := range cfg.LLM {
		if cfg.LLM[i].Name == name {
			cfg.LLM[i].URL = url
			cfg.LLM[i].Model = model
			found = true
			break
		}
	}
	if !found && url != "" {
		cfg.LLM = append(cfg.LLM, config.LLMProfile{Name: name, URL: url, Model: model})
	}
	if err := config.Save("", cfg); err != nil {
		return err.Error()
	}
	if in.ClearKey {
		if err := secrets.Delete("llm:" + name); err != nil {
			return "keyring delete: " + err.Error()
		}
	} else if strings.TrimSpace(in.APIKey) != "" {
		if err := secrets.Set("llm:"+name, strings.TrimSpace(in.APIKey)); err != nil {
			return "keyring store: " + err.Error()
		}
	}
	return ""
}

// DictationInput is the dictation card save payload (hotkey is applied
// separately via ApplyHotkey).
type DictationInput struct {
	Language  string `json:"language"`
	ModelPath string `json:"modelPath"`
}

// SaveDictation persists language and dictation model path. Model or
// language changes restart the resident bar if it is running.
func (a *App) SaveDictation(in DictationInput) string {
	cfg, err := config.Load("")
	if err != nil {
		return err.Error()
	}
	oldModel := cfg.Asr.ParakeetModelPath
	oldLang := cfg.Language
	lang := strings.TrimSpace(in.Language)
	if lang == "" {
		lang = "en"
	}
	model := strings.TrimSpace(in.ModelPath)
	if model == "" {
		model = config.DefaultParakeetModelPath()
	}
	if fi, serr := os.Stat(model); serr != nil || fi.IsDir() {
		return "model file not found: " + model
	}
	cfg.Language = lang
	cfg.Asr.ParakeetModelPath = model
	if err := config.Save("", cfg); err != nil {
		return err.Error()
	}
	if (model != oldModel || lang != oldLang) && residentRunning() {
		go restartResident()
	}
	return ""
}

// MeetingsInput is the Meetings card save payload.
type MeetingsInput struct {
	MicrophoneDevice  string `json:"microphoneDevice"`
	SystemAudioDevice string `json:"systemAudioDevice"`
}

// SaveMeetings persists the selected system-audio monitor source ("" =
// follow the default output sink's monitor).
func (a *App) SaveMeetings(in MeetingsInput) string {
	cfg, err := config.Load("")
	if err != nil {
		return err.Error()
	}
	cfg.Meetings.MicrophoneDevice = strings.TrimSpace(in.MicrophoneDevice)
	cfg.Meetings.SystemAudioDevice = strings.TrimSpace(in.SystemAudioDevice)
	if err := config.Save("", cfg); err != nil {
		return err.Error()
	}
	return ""
}

// AdvancedInput is the Advanced card save payload.
type AdvancedInput struct {
	EngineCommand    string `json:"engineCommand"`
	WhisperModelPath string `json:"whisperModelPath"`
	Debug            bool   `json:"debug"`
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
	if err := config.Save("", cfg); err != nil {
		return err.Error()
	}
	return ""
}

// DangerInput is the Danger zone card save payload.
type DangerInput struct {
	GraceMS        int     `json:"graceMs"`
	VadSensitivity float64 `json:"vadSensitivity"`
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
	if err := config.Save("", cfg); err != nil {
		return err.Error()
	}
	return ""
}

// ApplyHotkey validates the hotkey, saves it to config and (when the
// environment supports auto-install: Hyprland on Linux) runs the installer
// to rewrite the compositor bind. Other environments never call this -
// the UI shows per-desktop instructions instead.
func (a *App) ApplyHotkey(hotkeyStr string) string {
	env := platform.Detect()
	if !env.CanAutoHotkey {
		return "automatic hotkey setup is not available on this desktop: " + env.HotkeyNote
	}
	parsed, err := hotkey.Parse(hotkeyStr)
	if err != nil {
		return err.Error()
	}
	cfg, err := config.Load("")
	if err != nil {
		return err.Error()
	}
	cfg.Hotkey = parsed.String()
	if err := config.Save("", cfg); err != nil {
		return err.Error()
	}
	if env.Flatpak {
		// No host config writes in the sandbox: re-bind at runtime.
		if err := a.bindRuntimeHotkey(); err != nil {
			return "bind hotkey: " + err.Error()
		}
		return ""
	}
	exe, err := os.Executable()
	if err != nil {
		return err.Error()
	}
	cliBin := filepath.Join(filepath.Dir(exe), "steno")
	out, err := exec.Command(cliBin, "hotkey", "--install").CombinedOutput()
	if err != nil {
		return "install hotkey: " + err.Error() + ": " + strings.TrimSpace(string(out))
	}
	return ""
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
		if k, kerr := secrets.Get("llm:" + cleanupProfileName(cfg)); kerr == nil {
			return k
		}
	}
	return ""
}

// FetchModels fetches the endpoint's model list using the current form
// values (unsaved key allowed, in memory only; falls back to the keyring).
func (a *App) FetchModels(url, apiKey string) ModelsResult {
	url = strings.TrimSpace(url)
	if url == "" {
		return ModelsResult{Error: "Base URL is required"}
	}
	key := resolveKey(apiKey)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ids, err := llm.ListModels(ctx, url, key)
	if err != nil {
		return ModelsResult{Error: err.Error()}
	}
	return ModelsResult{Models: ids}
}

// DownloadModel downloads the dictation model into the app data dir and
// emits "model-progress" events (done/total/percent) for the UI. After a
// successful download the resident bar is restarted so it loads warm.
func (a *App) DownloadModel() string {
	cfg, err := config.Load("")
	if err != nil {
		return err.Error()
	}
	dest := cfg.Asr.ParakeetModelPath
	if dest == "" {
		dest = config.DefaultParakeetModelPath()
	}
	err = model.Parakeet.Download(context.Background(), dest, func(done, total int64) {
		if a.ctx == nil {
			return
		}
		pct := -1
		if total > 0 {
			pct = int(done * 100 / total)
		}
		wailsruntime.EventsEmit(a.ctx, "model-progress", map[string]any{
			"done": done, "total": total, "percent": pct,
		})
	})
	if err != nil {
		return err.Error()
	}
	go restartResident()
	return ""
}

// DeleteModel removes the downloaded dictation model from the app-managed
// path so it can be downloaded again (testing the download flow). The
// resident bar is stopped if it is running; the Settings card then offers
// Download model until the file is back.
func (a *App) DeleteModel() string {
	cfg, err := config.Load("")
	if err != nil {
		return err.Error()
	}
	dest := cfg.Asr.ParakeetModelPath
	if dest == "" {
		dest = config.DefaultParakeetModelPath()
	}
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
func (a *App) TestCleanup(sample, url, model, apiKey string) string {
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
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	out, err := llm.Clean(ctx, url, model, key, sample)
	if err != nil {
		return "error: " + err.Error()
	}
	return out
}

// ---------- Meetings module: live capture preview (not saved yet) ----------

// meetingPreview is one in-progress dashboard preview capture. PCM is
// streamed into buffers while read loops emit RMS level events; Stop
// transcodes both channels with the configured meetings engine and returns
// preview text without touching the SQLite store.
type meetingPreview struct {
	mic, system  *audio.Stream
	start        time.Time
	micDevice    string
	systemDevice string

	micMu, systemMu   sync.Mutex
	micBuf, systemBuf bytes.Buffer
	wg                sync.WaitGroup

	liveStop   chan struct{}
	liveDone   chan struct{}
	liveCancel context.CancelFunc
	liveOnce   sync.Once
	engMu      sync.Mutex
	eng        steno.Engine
	tx         steno.Transcriber
	decodeMu   sync.Mutex
	liveTextMu sync.Mutex
	liveMic    string
	liveSystem string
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

// MeetingPreviewState is what the Meetings page renders while idle/recording.
type MeetingPreviewState struct {
	Recording        bool   `json:"recording"`
	MicrophoneDevice string `json:"microphoneDevice,omitempty"`
	SystemDevice     string `json:"systemDevice,omitempty"`
	StartedAtMillis  int64  `json:"startedAtMillis,omitempty"`
	MicText          string `json:"micText,omitempty"`
	SystemText       string `json:"systemText,omitempty"`
	Error            string `json:"error,omitempty"`
}

// MeetingPreviewResult is the final transcript preview (not persisted).
type MeetingPreviewResult struct {
	Error      string `json:"error,omitempty"`
	Segments   int    `json:"segments"`
	MicText    string `json:"micText"`
	SystemText string `json:"systemText"`
}

func (a *App) meetingPreviewStateLocked() MeetingPreviewState {
	if a.meeting != nil {
		mp := a.meeting
		mp.liveTextMu.Lock()
		mic, sys := mp.liveMic, mp.liveSystem
		mp.liveTextMu.Unlock()
		return MeetingPreviewState{
			Recording:        true,
			MicrophoneDevice: mp.micDevice,
			SystemDevice:     mp.systemDevice,
			StartedAtMillis:  mp.start.UnixMilli(),
			MicText:          mic,
			SystemText:       sys,
		}
	}
	st := MeetingPreviewState{}
	if cfg, err := config.Load(""); err == nil {
		st.MicrophoneDevice = cfg.Meetings.MicrophoneDevice
		st.SystemDevice = cfg.Meetings.SystemAudioDevice
	} else {
		st.Error = err.Error()
	}
	return st
}

// MeetingPreviewState reports current preview capture status and the
// configured/resolved system audio device.
func (a *App) MeetingPreviewState() MeetingPreviewState {
	a.meetingMu.Lock()
	defer a.meetingMu.Unlock()
	return a.meetingPreviewStateLocked()
}

// StartMeetingPreview begins dual-channel capture without saving: mic as
// channel "me", configured system monitor as "other" (default output
// monitor when unset). Levels stream through "meeting-level" Wails events.
func (a *App) StartMeetingPreview() MeetingPreviewState {
	a.meetingMu.Lock()
	defer a.meetingMu.Unlock()
	if a.meeting != nil {
		st := a.meetingPreviewStateLocked()
		st.Error = "a meeting preview is already recording"
		return st
	}
	cfg, err := config.Load("")
	if err != nil {
		return MeetingPreviewState{Error: err.Error()}
	}
	micDevice := strings.TrimSpace(cfg.Meetings.MicrophoneDevice)
	sysDevice := strings.TrimSpace(cfg.Meetings.SystemAudioDevice)
	if sysDevice == "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		dev, derr := audio.DefaultSystemSource(ctx)
		cancel()
		if derr != nil {
			return MeetingPreviewState{Error: "system audio source: " + derr.Error()}
		}
		sysDevice = dev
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
	liveCtx, liveCancel := context.WithCancel(context.Background())
	mp := &meetingPreview{
		mic:          mic,
		system:       system,
		start:        time.Now(),
		micDevice:    micDevice,
		systemDevice: sysDevice,
		liveStop:     make(chan struct{}),
		liveDone:     make(chan struct{}),
		liveCancel:   liveCancel,
	}
	a.meeting = mp
	mp.wg.Add(2)
	go a.readMeetingStream(mp, "me", mic, &mp.micMu, &mp.micBuf)
	go a.readMeetingStream(mp, "other", system, &mp.systemMu, &mp.systemBuf)
	go a.runMeetingLive(mp, liveCtx)
	return MeetingPreviewState{
		Recording:        true,
		MicrophoneDevice: micDevice,
		SystemDevice:     sysDevice,
		StartedAtMillis:  mp.start.UnixMilli(),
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
// state (which decodes just the small uncommitted window with overlap,
// commits finished chunks, and keeps a provisional tail), then emits
// "meeting-live" text updates. Stop cancels it and the final pass replaces
// these provisional previews.
func (a *App) runMeetingLive(mp *meetingPreview, liveCtx context.Context) {
	defer close(mp.liveDone)
	cfg, err := config.Load("")
	if err != nil {
		a.emitMeetingLive("", "", err.Error())
		return
	}
	eng, err := engines.BuildMeetings(cfg)
	if err != nil {
		a.emitMeetingLive("", "", err.Error())
		return
	}
	loadCtx, loadCancel := context.WithTimeout(liveCtx, 120*time.Second)
	tx, err := eng.Load(loadCtx)
	loadCancel()
	if err != nil {
		if liveCtx.Err() == nil {
			a.emitMeetingLive("", "", "engine load: "+err.Error())
		}
		return
	}
	mp.engMu.Lock()
	mp.eng = eng
	mp.tx = tx
	mp.engMu.Unlock()

	ticker := time.NewTicker(time.Second)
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
			mp.liveTextMu.Lock()
			mp.liveMic, mp.liveSystem = micText, sysText
			mp.liveTextMu.Unlock()
			a.emitMeetingLive(micText, sysText, "")
		}
	}
}

func (a *App) emitMeetingLive(mic, system, errMsg string) {
	if a.ctx == nil {
		return
	}
	payload := map[string]any{"micText": mic, "systemText": system}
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
			mu.Lock()
			buf.Write(c)
			mu.Unlock()
			if now := time.Now(); now.Sub(lastEmit) >= 45*time.Millisecond && a.ctx != nil {
				lastEmit = now
				wailsruntime.EventsEmit(a.ctx, "meeting-level", map[string]any{
					"channel": channel,
					"level":   meetingLevel(c),
				})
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

// StopMeetingPreview stops capture, runs final-pass chunked ASR over both
// channels in memory, and returns the preview transcript. Nothing is
// written to the session store yet.
func (a *App) StopMeetingPreview() MeetingPreviewResult {
	a.meetingMu.Lock()
	mp := a.meeting
	a.meetingMu.Unlock()
	if mp == nil {
		return MeetingPreviewResult{Error: "no meeting preview is recording"}
	}
	// Stop provisional live decoding first so it cannot contend with the
	// final pass or keep running after Stop returns.
	mp.stopLive()
	<-mp.liveDone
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

	mp.micMu.Lock()
	if len(micRes.tail) > 0 {
		mp.micBuf.Write(micRes.tail)
	}
	micPCM := bytes.Clone(mp.micBuf.Bytes())
	mp.micMu.Unlock()
	mp.systemMu.Lock()
	if len(sysRes.tail) > 0 {
		mp.systemBuf.Write(sysRes.tail)
	}
	sysPCM := bytes.Clone(mp.systemBuf.Bytes())
	mp.systemMu.Unlock()

	a.meetingMu.Lock()
	if a.meeting == mp {
		a.meeting = nil
	}
	a.meetingMu.Unlock()

	if micRes.err != nil && sysRes.err != nil {
		return MeetingPreviewResult{Error: "capture stop: " + micRes.err.Error() + " / " + sysRes.err.Error()}
	}
	cfg, err := config.Load("")
	if err != nil {
		return MeetingPreviewResult{Error: err.Error()}
	}
	mp.engMu.Lock()
	eng := mp.eng
	tx := mp.tx
	mp.engMu.Unlock()
	if eng == nil || tx == nil {
		eng, err = engines.BuildMeetings(cfg)
		if err != nil {
			return MeetingPreviewResult{Error: err.Error()}
		}
		loadCtx, loadCancel := context.WithTimeout(context.Background(), 120*time.Second)
		tx, err = eng.Load(loadCtx)
		loadCancel()
		if err != nil {
			return MeetingPreviewResult{Error: "engine load: " + err.Error()}
		}
	}
	defer func() {
		mp.engMu.Lock()
		mp.eng, mp.tx = nil, nil
		mp.engMu.Unlock()
		_ = eng.Unload()
	}()

	txCtx, txCancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer txCancel()
	opts := meetings.TranscribeOptions{
		MaxChunk:       10 * time.Second,
		Overlap:        time.Second,
		VadSensitivity: cfg.Asr.VadSensitivity,
		Model:          eng.Name(),
	}
	stx := serialTranscriber{mu: &mp.decodeMu, tx: tx}
	micSegs, err := meetings.TranscribeChannel(txCtx, stx, meetings.ChannelMe, micPCM, 16000, opts)
	if err != nil {
		return MeetingPreviewResult{Error: "mic ASR: " + err.Error()}
	}
	sysSegs, err := meetings.TranscribeChannel(txCtx, stx, meetings.ChannelOther, sysPCM, 16000, opts)
	if err != nil {
		return MeetingPreviewResult{Error: "system ASR: " + err.Error()}
	}
	out := MeetingPreviewResult{Segments: len(micSegs) + len(sysSegs)}
	out.MicText = joinTranscribed(micSegs)
	out.SystemText = joinTranscribed(sysSegs)
	return out
}

func joinTranscribed(segs []meetings.TranscribedSegment) string {
	parts := make([]string, 0, len(segs))
	for _, s := range segs {
		if t := strings.TrimSpace(s.Text); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " ")
}
