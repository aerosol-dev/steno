package main

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"steno/config"
	"steno/livecontrol"
	"steno/llm"
	"steno/secrets"
)

// App is the Wails-bound controller for the steno desktop app. Modules are
// pages in the UI; this file holds the bindings for the Home (dictation)
// and Settings (cleanup/BYOK) modules.
type App struct{ ctx context.Context }

func NewApp() *App                         { return &App{} }
func (a *App) Startup(ctx context.Context) { a.ctx = ctx }
func (a *App) Shutdown(context.Context)    {}

// ---------- Home module: dictation ----------

// DictationState is what the Home page renders.
type DictationState struct {
	Resident bool   `json:"resident"` // steno-live control socket reachable
	Hotkey   string `json:"hotkey"`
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

// hotkeyDisplay maps the stored modifier name to the current OS key name:
// Linux SUPER, Windows WIN, macOS CMD (a note to verify the binding names
// when the Windows/macOS facades land).
func hotkeyDisplay(h string) string {
	switch runtime.GOOS {
	case "darwin":
		return strings.ReplaceAll(h, "SUPER", "CMD")
	case "windows":
		return strings.ReplaceAll(h, "SUPER", "WIN")
	}
	return h
}

func (a *App) dictationState(err error) DictationState {
	st := DictationState{Resident: residentRunning()}
	if cfg, cfgErr := config.Load(""); cfgErr == nil {
		st.Hotkey = hotkeyDisplay(cfg.Hotkey)
	}
	if err != nil {
		st.Error = err.Error()
	}
	return st
}

// State reports whether the resident dictation bar is running.
func (a *App) State() DictationState { return a.dictationState(nil) }

// SetDictation turns the resident dictation bar on/off. On = spawn the
// sibling steno-live binary detached and wait for its control socket;
// off = send {"cmd":"quit"} over the socket.
func (a *App) SetDictation(on bool) DictationState {
	if on {
		if !residentRunning() {
			bin := liveBinPath()
			if bin == "" {
				return a.dictationState(errString("cannot locate steno-live binary"))
			}
			cmd := exec.Command(bin)
			detach(cmd)
			if err := cmd.Start(); err != nil {
				return a.dictationState(errWrap("start steno-live", err))
			}
			_ = cmd.Process.Release()
			deadline := time.Now().Add(6 * time.Second)
			for time.Now().Before(deadline) && !residentRunning() {
				time.Sleep(120 * time.Millisecond)
			}
			if !residentRunning() {
				return a.dictationState(errString("steno-live did not come up (see $XDG_RUNTIME_DIR/steno/live.log)"))
			}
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

// OpenDictationBar starts a dictation session from the dashboard - the
// same toggle the hotkey sends. If the resident bar is off it starts it
// first so the bar actually appears.
func (a *App) OpenDictationBar() DictationState {
	if !residentRunning() {
		st := a.SetDictation(true)
		if st.Error != "" {
			return st
		}
	}
	if err := livecontrol.SendToggle(); err != nil {
		return a.dictationState(errWrap("toggle dictation", err))
	}
	return a.dictationState(nil)
}

// ---------- Settings module: LLM cleanup (BYOK) ----------

// SettingsView is everything the Settings page needs. It never includes
// a stored secret - only whether one exists.
type SettingsView struct {
	ConfigPath     string `json:"configPath"`
	Hotkey         string `json:"hotkey"`
	CleanupEnabled bool   `json:"cleanupEnabled"`
	Profile        string `json:"profile"`
	URL            string `json:"url"`
	Model          string `json:"model"`
	KeyEnv         string `json:"keyEnv"`
	KeyStored      bool   `json:"keyStored"`
	Error          string `json:"error,omitempty"`
}

// LoadSettings returns the current settings from config.json + keyring
// presence.
func (a *App) LoadSettings() SettingsView {
	v := SettingsView{}
	if p, err := config.DefaultConfigPath(); err == nil {
		v.ConfigPath = p
	}
	cfg, err := config.Load("")
	if err != nil {
		v.Error = err.Error()
		return v
	}
	v.Hotkey = hotkeyDisplay(cfg.Hotkey)
	v.CleanupEnabled = cfg.Cleanup.Enabled
	v.Profile = cfg.Cleanup.Profile
	if v.Profile == "" {
		v.Profile = "cleanup"
	}
	if p, ok := cfg.LLMByKey(v.Profile); ok {
		v.URL = p.URL
		v.Model = p.Model
		v.KeyEnv = p.KeyEnv
	}
	if k, err := secrets.Get("llm:" + v.Profile); err == nil && k != "" {
		v.KeyStored = true
	}
	return v
}

// SettingsInput is the save payload from the UI. APIKey empty = keep the
// existing stored key; ClearKey removes it from the keyring.
type SettingsInput struct {
	CleanupEnabled bool   `json:"cleanupEnabled"`
	URL            string `json:"url"`
	Model          string `json:"model"`
	APIKey         string `json:"apiKey"`
	ClearKey       bool   `json:"clearKey"`
}

// SaveSettings writes the config file (config.Save validates) and the
// keyring entry. Returns "" on success or an error message for the UI.
func (a *App) SaveSettings(in SettingsInput) string {
	cfg, err := config.Load("")
	if err != nil {
		return err.Error()
	}
	name := cfg.Cleanup.Profile
	if name == "" {
		name = "cleanup"
	}
	cfg.Cleanup.Enabled = in.CleanupEnabled
	cfg.Cleanup.Profile = name

	url := strings.TrimSpace(in.URL)
	model := strings.TrimSpace(in.Model)
	if in.CleanupEnabled {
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

// TestCleanup runs a sample through the configured cleanup profile and
// returns either the cleaned text or "error: …".
func (a *App) TestCleanup(sample string) string {
	cfg, err := config.Load("")
	if err != nil {
		return "error: " + err.Error()
	}
	name := cfg.Cleanup.Profile
	if name == "" {
		name = "cleanup"
	}
	profile, ok := cfg.LLMByKey(name)
	if !ok {
		return "error: no llm profile named " + name + " configured (save first)"
	}
	key := ""
	if profile.KeyEnv != "" {
		key = os.Getenv(profile.KeyEnv)
	}
	if key == "" {
		if k, kerr := secrets.Get("llm:" + name); kerr == nil {
			key = k
		}
	}
	if key == "" {
		return "error: no API key (paste one and Save, or set " + profile.KeyEnv + ")"
	}
	sample = strings.TrimSpace(sample)
	if sample == "" {
		sample = "um so like yeah I think we should probably you know start on the panel"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := llm.Clean(ctx, profile.URL, profile.Model, key, sample)
	if err != nil {
		return "error: " + err.Error()
	}
	return out
}
