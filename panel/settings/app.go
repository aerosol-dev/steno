package main

import (
	"context"
	"os"
	"strings"
	"time"

	"steno/config"
	"steno/llm"
	"steno/secrets"
)

// App is the Wails-bound settings controller. It reads/writes the shared
// ~/.config/steno/config.json (package steno/config) and stores API keys
// in the OS keyring (steno/secrets) — never in the config file.
type App struct{ ctx context.Context }

func NewApp() *App                      { return &App{} }
func (a *App) Startup(ctx context.Context) { a.ctx = ctx }
func (a *App) Shutdown(context.Context)     {}

// SettingsView is everything the UI needs to render. It never includes a
// stored secret — only whether one exists.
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

// Load returns the current settings from config.json (+ keyring presence).
func (a *App) Load() SettingsView {
	v := SettingsView{}
	if p, err := config.DefaultConfigPath(); err == nil {
		v.ConfigPath = p
	}
	cfg, err := config.Load("")
	if err != nil {
		v.Error = err.Error()
		return v
	}
	v.Hotkey = cfg.Hotkey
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

// Save writes the config file (config.Save validates) and the keyring
// entry. Returns "" on success or an error message for the UI.
func (a *App) Save(in SettingsInput) string {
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

	// Upsert the "cleanup" LLM profile.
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

	// Keyring first (so an invalid config doesn't leave half state? config
	// validation below first, then keyring).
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
// returns either the cleaned text or "error: …". Useful to validate the
// endpoint/model/key from the settings page.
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
