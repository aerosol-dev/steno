// Package config loads steno's configuration with layered defaults.
//
// Precedence (lowest → highest):
//  1. built-in defaults
//  2. ~/.config/steno/config.json (or --config path)
//  3. environment overrides (STENO__SECTION__KEY, e.g. STENO__CLEANUP__ENABLED=1)
//
// Removed legacy keys (daemon, asr.deliver, asr.overlay) are ignored on load
// and omitted on the next save.
//
// Secrets are deliberately NOT a config-file concern: the config stores
// references (e.g. keyring entry names), and resolution happens at use time
// (see package steno/secrets).
package config

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"steno/calendar"
	"steno/dictionary"
)

// LLMProfile is one OpenAI-compatible text endpoint (BYOK).
// Named profiles let dictation cleanup and meeting notes use different
// models/providers without code changes.
type LLMProfile struct {
	Name  string `json:"name"`  // profile key, e.g. "cleanup", "notes"
	URL   string `json:"url"`   // base URL, e.g. https://api.example.com/v1
	Model string `json:"model"` // model id at that endpoint
	// KeyEnv names an environment variable holding the API key. Optional
	// dev escape hatch - normal keys live in the OS keyring (steno/secrets).
	KeyEnv string `json:"key_env,omitempty"`
	// Headers adds optional request headers, e.g. cf-aig-gateway-id.
	Headers map[string]string `json:"headers,omitempty"`
	// KeyOptional marks providers that work without an API key, such as
	// local servers (Ollama, LM Studio). Requests then carry no
	// Authorization header. Loopback URLs imply this too.
	KeyOptional bool `json:"key_optional,omitempty"`
}

// KeyRequired reports whether the profile must resolve an API key before
// use. Profiles marked key_optional and loopback endpoints (localhost,
// 127.0.0.1, ::1) work without one.
func (p LLMProfile) KeyRequired() bool {
	if p.KeyOptional {
		return false
	}
	return !isLoopbackURL(p.URL)
}

func isLoopbackURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	switch u.Hostname() {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

// EngineConfig selects how speech becomes text. Phase 1 uses the "cli"
// bridge engine (an external transcriber command); in-process engines land
// in a later phase behind the same steno.Transcriber interface.
type EngineConfig struct {
	// Command is the transcription command line. It must contain the
	// placeholder {{.file}}, which steno replaces with the temp .wav path.
	// Example: "hyprwhspr transcribe {{.file}}"
	// NOTE: the command is split on spaces and executed directly - there is
	// NO shell, so quoting doesn't work (and injection can't happen).
	Command string `json:"command"`
}

// DictationConfig controls resident dictation bar behavior.
type DictationConfig struct {
	// KeepBarVisibleWhenIdle leaves the resident dictation bar on screen at
	// rest. Default false hides it until dictation starts.
	KeepBarVisibleWhenIdle bool `json:"keep_bar_visible_when_idle"`
	// HoldToTalk switches the dictation hotkey from toggle to hold: press
	// and hold to record, release to stop, quick tap for hands-free.
	// Needs a backend that reports key release (Hyprland runtime binds).
	HoldToTalk bool `json:"hold_to_talk"`
}

// HistoryConfig controls where completed dictations are saved. Off keeps
// no history, local saves to SQLite on this device, cloud tries the cloud
// sink first and falls back to local when unavailable.
type HistoryConfig struct {
	Mode string `json:"mode"` // "off" | "local" | "cloud"
}

// CalendarConfig controls subscribed calendars. Source metadata lives here,
// while ICS URLs and other secrets stay in the OS keyring.
type CalendarConfig struct {
	Sources     []calendar.Source `json:"sources,omitempty"`
	PollMinutes int               `json:"poll_minutes,omitempty"`
}

// UIConfig holds shared appearance preferences. Every steno window reads
// it, including the separate dictation and meeting bar processes.
type UIConfig struct {
	// Theme is "system", "dark" or "light". System follows the desktop.
	Theme string `json:"theme"`
}

// Theme values accepted by UIConfig.Theme.
const (
	ThemeSystem = "system"
	ThemeDark   = "dark"
	ThemeLight  = "light"
)

// DeliveryConfig tunes transcript delivery.
type DeliveryConfig struct {
	// GraceMS is the pause between the finish signal and the paste chord.
	// The finish hotkey may still be physically held when the chord fires,
	// and a synthetic chord under held SUPER+SHIFT once fired compositor
	// binds per keystroke. Default 200ms. STENO_GRACE_MS env still wins.
	GraceMS int `json:"grace_ms"`
}

// Config is steno's whole configuration. Every field needs a default so a
// missing config file still yields a working Load().
type Config struct {
	// Schema is an optional editor hint ($schema) for config.json; it is
	// preserved across saves and does not affect runtime behavior.
	Schema string `json:"$schema,omitempty"`

	Debug bool `json:"debug"`

	// ModelPath is the whisper.cpp model path (whispercpp engine). The
	// dictation bar runs parakeet, whose model path lives in
	// asr.parakeet_model_path.
	ModelPath string `json:"model_path"`

	// Hotkey is the compositor-facing description of the record shortcut.
	// On Hyprland we don't grab keys ourselves: the user (or our installer)
	// adds a bind that execs `steno record` - same pattern hyprwhspr-rs and
	// OpenWhisper use, because Wayland denies global grabs to clients.
	Hotkey string `json:"hotkey"`

	// SampleRate is fixed at 16 kHz for v1 (engines expect it); present in
	// config only so the value is visible/inspectable.
	SampleRate int    `json:"sample_rate"`
	Language   string `json:"language"`

	LLM        []LLMProfile       `json:"llm"`
	Dictionary []dictionary.Entry `json:"dictionary,omitempty"`
	Cleanup    CleanupConfig      `json:"cleanup"`
	Dictation  DictationConfig    `json:"dictation"`
	Engine     EngineConfig       `json:"engine"`
	Asr        AsrConfig          `json:"asr"`
	Meetings   MeetingsConfig     `json:"meetings"`
	History    HistoryConfig      `json:"history"`
	Delivery   DeliveryConfig     `json:"delivery"`
	UI         UIConfig           `json:"ui"`
	Calendar   CalendarConfig     `json:"calendar"`
}

// Live preview interval defaults. The config value 0 means auto: use the
// GPU default when the worker runs on GPU and the CPU default otherwise.
const (
	DefaultLivePreviewMS = 0
	CPULivePreviewMS     = 2000
	GPULivePreviewMS     = 1000
)

// MeetingsConfig controls meeting capture behavior.
type MeetingsConfig struct {
	// MicrophoneDevice is the input source name used for the "me" channel
	// (e.g. "alsa_input.usb-..."). Empty uses the default microphone.
	MicrophoneDevice string `json:"microphone_device"`
	// SystemAudioDevice is the Pulse/PipeWire monitor source used for the
	// "other" channel (e.g. "alsa_output.usb-...monitor"). Empty follows
	// the default output sink's monitor (default).
	SystemAudioDevice string `json:"system_audio_device"`
	// MicMutedByDefault starts each meeting with the mic channel ignored
	// (silence written to keep timestamps aligned) until unmuted.
	MicMutedByDefault bool `json:"mic_muted_by_default"`
	// AutoDetect watches active microphone owners (call apps and browser
	// meeting tabs) and offers a prompt to start recording. Off by default.
	AutoDetect bool `json:"auto_detect"`
	// LivePreviewMS is how often the live transcript updates during
	// recording. 0 = auto (GPU 1000ms, CPU 2000ms). Lower = smoother text
	// and more CPU, higher = less CPU.
	LivePreviewMS int `json:"live_preview_ms"`
	// CleanupEnabled runs optional LLM cleanup over the final meeting
	// transcript. Raw text is kept in segments.raw_text; failures leave
	// raw text untouched.
	CleanupEnabled bool `json:"cleanup_enabled"`
	// NotesEnabled generates meeting notes from the final transcript after
	// transcription. Uses the shared LLM profile configured in Cleanup.
	NotesEnabled bool `json:"notes_enabled"`
	// CalendarPrompt offers a start-meeting prompt when a calendar event
	// begins. Needs an enabled calendar source; dismissal is per event.
	CalendarPrompt bool `json:"calendar_prompt"`
}

// CleanupConfig controls the optional LLM cleanup pass over the final
// dictation transcript (design: BYOK profile assigned per feature).
// Enabled=false keeps the raw Parakeet text. Profile names an entry in
// LLM and is empty until the user adds one. The API key never lives here -
// it resolves from the OS keyring (secrets.Get) or the profile's KeyEnv.
type CleanupConfig struct {
	Enabled bool   `json:"enabled"`
	Profile string `json:"profile,omitempty"` // selected llm profile, empty until configured
	// Style controls how much cleanup edits wording. "professional" (default)
	// polishes informal speech into clear professional prose; "natural" only
	// removes fillers/stutters and fixes punctuation; "super_casual" uses
	// relaxed conversational wording with lowercase sentence starts.
	Style string `json:"style,omitempty"`
	// SummarizeBullets replaces dictation cleanup with a short bullet-point
	// summary. This is lossy and applies to dictation only, not meetings.
	SummarizeBullets bool `json:"summarize_bullets,omitempty"`
}

// Cleanup style values.
const (
	CleanupStyleProfessional = "professional"
	CleanupStyleNatural      = "natural"
	CleanupStyleSuperCasual  = "super_casual"
)

// NormalizeCleanupStyle validates and normalizes cleanup.style. Empty means
// the default professional style.
func NormalizeCleanupStyle(style string) (string, error) {
	style = strings.ToLower(strings.TrimSpace(style))
	if style == "" {
		return CleanupStyleProfessional, nil
	}
	switch style {
	case CleanupStyleProfessional, CleanupStyleNatural, CleanupStyleSuperCasual:
		return style, nil
	default:
		return "", fmt.Errorf("cleanup.style must be professional, natural or super_casual, got %q", style)
	}
}

// AsrConfig selects where transcription runs. "local" = whisper.cpp
// in-process (GPU via Vulkan). "cloud" arrives with phase 2 (audio ships to
// auto-school via Ingest v2; core transcribes) - not implemented in v1.
type AsrConfig struct {
	Mode string `json:"mode"` // "local" (default) | "cloud" (phase 2)

	// Per-feature engine selection. Valid: "parakeet" | "whispercpp"
	// ("cloud" for meetings arrives with phase 2).
	Dictation string `json:"dictation"`
	Meetings  string `json:"meetings"`
	// Device is the global inference backend fallback: auto (GPU when
	// available, otherwise CPU), gpu, or cpu. Default auto.
	Device string `json:"device"`
	// DictationDevice and MeetingsDevice override the per-module backend.
	// Empty falls back to Device.
	DictationDevice string `json:"dictation_device,omitempty"`
	MeetingsDevice  string `json:"meetings_device,omitempty"`

	// Model selects the Parakeet catalog model: "auto" picks Unified
	// English for English and Parakeet v3 for other languages. Explicit
	// catalog ids are accepted from Settings > Dictation.
	Model string `json:"model,omitempty"`

	// ParakeetModelPath is the legacy .bin model path and the migration
	// fallback when the selected catalog GGUF is not downloaded yet.
	ParakeetModelPath string `json:"parakeet_model_path"`

	// VadSensitivity is the adaptive VAD threshold multiplier: voiced
	// threshold = max(0.006, noise floor p10 x VadSensitivity). Default 2.2.
	// Lower = more sensitive (more pauses count as speech), higher = stricter.
	VadSensitivity float64 `json:"vad_sensitivity"`

	// Finalize picks the stop-time decode for streaming dictation: batch
	// re-decodes the whole recording with full context (default, most
	// accurate), stream reuses the live preview text and decodes only the
	// tail (fastest).
	Finalize string `json:"finalize"`
}

// DefaultConfigDir returns $XDG_CONFIG_HOME/steno (falling back to
// ~/.config/steno). Always use the os helpers - never hardcode ~/.config,
// because they honor XDG and OS differences.
func DefaultConfigDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve config dir: %w", err)
	}
	return filepath.Join(base, "steno"), nil
}

// DefaultDataDir returns the per-OS data directory for steno (models live
// here). Linux/BSD: $XDG_DATA_HOME/steno (fallback ~/.local/share/steno).
// macOS: ~/Library/Application Support/steno. Windows: %LocalAppData%\steno
// so models and history do not roam with AppData.
func DefaultDataDir() (string, error) {
	switch runtime.GOOS {
	case "windows":
		base, err := os.UserCacheDir() // %LocalAppData%
		if err != nil {
			return "", err
		}
		return filepath.Join(base, "steno"), nil
	case "darwin":
		base, err := os.UserConfigDir() // Application Support
		if err != nil {
			return "", err
		}
		return filepath.Join(base, "steno"), nil
	}
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "steno"), nil
}

// DefaultModelPath is where the whisper model is expected.
func DefaultModelPath() string {
	data, err := DefaultDataDir()
	if err != nil {
		return ""
	}
	return filepath.Join(data, "models", "ggml-large-v3-turbo-q5_0.bin")
}

// DefaultParakeetModelPath is where the parakeet dictation model is expected.
func DefaultParakeetModelPath() string {
	data, err := DefaultDataDir()
	if err != nil {
		return ""
	}
	return filepath.Join(data, "models", "ggml-parakeet-tdt-0.6b-v3-q8_0.bin")
}

// DefaultConfigPath is the canonical config file location.
func DefaultConfigPath() (string, error) {
	dir, err := DefaultConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// Defaults returns the built-in configuration before any file is applied.
func Defaults() *Config {
	return &Config{
		Debug:      false,
		Hotkey:     "SUPER + SHIFT + D",
		ModelPath:  DefaultModelPath(),
		SampleRate: 16000,
		Language:   "en",
		Engine:     EngineConfig{},
		Asr:        AsrConfig{Mode: "local", Dictation: "parakeet", Meetings: "parakeet", Device: "auto", Model: "auto", ParakeetModelPath: DefaultParakeetModelPath(), VadSensitivity: 2.2, Finalize: "batch"},
		Meetings:   MeetingsConfig{CalendarPrompt: true},
		History:    HistoryConfig{Mode: "local"},
		Cleanup:    CleanupConfig{Enabled: false, Style: CleanupStyleProfessional},
		Delivery:   DeliveryConfig{GraceMS: 200},
		UI:         UIConfig{Theme: ThemeSystem},
		Calendar:   CalendarConfig{PollMinutes: 5},
	}
}

// Load reads config from path ("" = default location). A missing file is
// NOT an error - defaults apply. A malformed file IS an error: silently
// ignoring typos in a config file is how settings mysteriously never apply.
func Load(path string) (*Config, error) {
	cfg := Defaults()

	if path == "" {
		p, err := DefaultConfigPath()
		if err != nil {
			return nil, err
		}
		path = p
	}

	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("read config: %w", err)
	}
	if err == nil {
		// Decoder over a file is preferred to Unmarshal for streaming and
		// future strictness options. Unknown historical keys are ignored.
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		if err := dec.Decode(cfg); err != nil {
			return nil, fmt.Errorf("parse config %s: %w", path, err)
		}
	}

	if err := applyEnvOverrides(cfg); err != nil {
		return nil, fmt.Errorf("config env override: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid config %s: %w", path, err)
	}
	return cfg, nil
}

// applyEnvOverrides applies STENO__SECTION__KEY (or STENO__KEY for a
// top-level scalar) environment variables onto cfg. Paths match JSON field
// names case-insensitively. Unknown paths, array fields and malformed scalar
// values fail loudly instead of silently doing nothing.
func applyEnvOverrides(cfg *Config) error {
	var keys []string
	for _, entry := range os.Environ() {
		name, _, ok := strings.Cut(entry, "=")
		if !ok || !strings.HasPrefix(name, "STENO__") {
			continue
		}
		keys = append(keys, name)
	}
	sort.Strings(keys)
	for _, name := range keys {
		raw := os.Getenv(name)
		path := strings.ToLower(strings.TrimPrefix(name, "STENO__"))
		if path == "" {
			return fmt.Errorf("%s: empty config path", name)
		}
		segments := strings.Split(path, "__")
		value := reflect.ValueOf(cfg).Elem()
		fieldPath := make([]string, 0, len(segments))
		for i, segment := range segments {
			if segment == "" {
				return fmt.Errorf("%s: empty config path segment", name)
			}
			if value.Kind() != reflect.Struct {
				return fmt.Errorf("%s: %s is not a nested config object", name, strings.Join(fieldPath, "."))
			}
			field, ok := fieldByJSONName(value.Type(), segment)
			if !ok {
				return fmt.Errorf("%s: unknown config field %q", name, strings.Join(append(fieldPath, segment), "."))
			}
			fieldPath = append(fieldPath, segment)
			value = value.FieldByIndex(field.Index)
			if field.Type.Kind() == reflect.Struct && i < len(segments)-1 {
				continue
			}
			if i < len(segments)-1 {
				return fmt.Errorf("%s: %s is not a nested config object", name, strings.Join(fieldPath, "."))
			}
			if field.Type.Kind() == reflect.Struct || field.Type.Kind() == reflect.Slice || field.Type.Kind() == reflect.Array || field.Type.Kind() == reflect.Map {
				return fmt.Errorf("%s: %s does not support environment overrides", name, strings.Join(fieldPath, "."))
			}
			if err := setEnvScalar(value, raw); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
	}
	return nil
}

func fieldByJSONName(t reflect.Type, name string) (reflect.StructField, bool) {
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		tag := field.Tag.Get("json")
		if tag == "" || tag == "-" {
			continue
		}
		jsonName, _, _ := strings.Cut(tag, ",")
		if strings.EqualFold(jsonName, name) {
			return field, true
		}
	}
	return reflect.StructField{}, false
}

func setEnvScalar(v reflect.Value, raw string) error {
	switch v.Kind() {
	case reflect.String:
		v.SetString(raw)
		return nil
	case reflect.Bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return fmt.Errorf("expected boolean, got %q", raw)
		}
		v.SetBool(b)
		return nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return fmt.Errorf("expected integer, got %q", raw)
		}
		if v.OverflowInt(n) {
			return fmt.Errorf("integer %q out of range", raw)
		}
		v.SetInt(n)
		return nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return fmt.Errorf("expected unsigned integer, got %q", raw)
		}
		if v.OverflowUint(n) {
			return fmt.Errorf("integer %q out of range", raw)
		}
		v.SetUint(n)
		return nil
	case reflect.Float32, reflect.Float64:
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return fmt.Errorf("expected number, got %q", raw)
		}
		if v.OverflowFloat(f) {
			return fmt.Errorf("number %q out of range", raw)
		}
		v.SetFloat(f)
		return nil
	default:
		return fmt.Errorf("unsupported field type %s", v.Kind())
	}
}

// Validate enforces invariants beyond types. Called after every load path.
func (c *Config) Validate() error {
	if c.Engine.Command != "" && !strings.Contains(c.Engine.Command, "{{.file}}") {
		return fmt.Errorf("engine.command must contain the {{.file}} placeholder (got %q)", c.Engine.Command)
	}
	if c.Delivery.GraceMS < 0 || c.Delivery.GraceMS > 2000 {
		return fmt.Errorf("delivery.grace_ms must be 0-2000, got %d", c.Delivery.GraceMS)
	}
	if c.Asr.VadSensitivity < 1 || c.Asr.VadSensitivity > 6 {
		return fmt.Errorf("asr.vad_sensitivity must be 1-6, got %v", c.Asr.VadSensitivity)
	}
	switch c.Asr.Finalize {
	case "", "batch", "stream":
	default:
		return fmt.Errorf("asr.finalize must be batch or stream, got %q", c.Asr.Finalize)
	}
	c.Asr.Model = strings.TrimSpace(c.Asr.Model)
	if c.Asr.Model == "" {
		c.Asr.Model = "auto"
	}
	if c.Asr.ParakeetModelPath == "" {
		c.Asr.ParakeetModelPath = DefaultParakeetModelPath()
	}
	switch c.Asr.Mode {
	case "":
		c.Asr.Mode = "local"
	case "local", "cloud":
	default:
		return fmt.Errorf("asr.mode must be local or cloud, got %q", c.Asr.Mode)
	}
	if c.Asr.Device == "" {
		c.Asr.Device = "auto"
	}
	for _, pair := range []struct{ label, value string }{
		{"asr.device", c.Asr.Device},
		{"asr.dictation_device", c.Asr.DictationDevice},
		{"asr.meetings_device", c.Asr.MeetingsDevice},
	} {
		if pair.value == "" && pair.label != "asr.device" {
			continue
		}
		switch pair.value {
		case "auto", "gpu", "cpu":
		default:
			return fmt.Errorf("%s must be auto, gpu or cpu, got %q", pair.label, pair.value)
		}
	}
	validEngines := map[string]bool{"parakeet": true, "whispercpp": true, "cloud": true}
	for _, pair := range []struct{ label, name string }{
		{"asr.dictation", c.Asr.Dictation},
		{"asr.meetings", c.Asr.Meetings},
	} {
		if pair.name == "" {
			continue
		}
		if !validEngines[pair.name] {
			return fmt.Errorf("%s must be parakeet, whispercpp or cloud, got %q", pair.label, pair.name)
		}
	}
	if c.Asr.Mode == "cloud" {
		return fmt.Errorf("asr.mode=cloud arrives with phase 2 (Ingest v2) - use local for now")
	}
	if c.Language == "" {
		c.Language = "en"
	}
	c.Cleanup.Profile = strings.TrimSpace(c.Cleanup.Profile)
	style, err := NormalizeCleanupStyle(c.Cleanup.Style)
	if err != nil {
		return err
	}
	c.Cleanup.Style = style
	if c.SampleRate != 16000 {
		return fmt.Errorf("sample_rate must be 16000 in v1 (engine contract), got %d", c.SampleRate)
	}
	c.Meetings.MicrophoneDevice = strings.TrimSpace(c.Meetings.MicrophoneDevice)
	c.Meetings.SystemAudioDevice = strings.TrimSpace(c.Meetings.SystemAudioDevice)
	c.History.Mode = strings.ToLower(strings.TrimSpace(c.History.Mode))
	if c.History.Mode == "" {
		c.History.Mode = "local"
	}
	c.UI.Theme = strings.ToLower(strings.TrimSpace(c.UI.Theme))
	if c.UI.Theme == "" {
		c.UI.Theme = ThemeSystem
	}
	switch c.UI.Theme {
	case ThemeSystem, ThemeDark, ThemeLight:
	default:
		return fmt.Errorf("ui.theme must be system, dark or light, got %q", c.UI.Theme)
	}
	norm, err := calendar.NormalizeSources(c.Calendar.Sources)
	if err != nil {
		return err
	}
	c.Calendar.Sources = norm
	if c.Calendar.PollMinutes == 0 {
		c.Calendar.PollMinutes = 5
	}
	if c.Calendar.PollMinutes < 1 || c.Calendar.PollMinutes > 60 {
		return fmt.Errorf("calendar.poll_minutes must be 1-60, got %d", c.Calendar.PollMinutes)
	}
	switch c.History.Mode {
	case "off", "local", "cloud":
	default:
		return fmt.Errorf("history.mode must be off, local or cloud, got %q", c.History.Mode)
	}
	if c.Meetings.LivePreviewMS != 0 && (c.Meetings.LivePreviewMS < 500 || c.Meetings.LivePreviewMS > 10000) {
		return fmt.Errorf("meetings.live_preview_ms must be 0 (auto) or 500-10000, got %d", c.Meetings.LivePreviewMS)
	}
	normDict, derr := dictionary.Normalize(c.Dictionary)
	if derr != nil {
		return derr
	}
	c.Dictionary = normDict
	seen := map[string]bool{}
	for i, p := range c.LLM {
		if p.Name == "" {
			return fmt.Errorf("llm[%d]: name is required", i)
		}
		if seen[p.Name] {
			return fmt.Errorf("llm[%d]: duplicate profile name %q", i, p.Name)
		}
		seen[p.Name] = true
		if p.URL == "" {
			return fmt.Errorf("llm[%d] (%s): url is required", i, p.Name)
		}
		if !strings.HasSuffix(p.URL, "/v1") && !strings.HasSuffix(p.URL, "/v1/") {
			return fmt.Errorf("llm[%d] (%s): url should end in /v1 (OpenAI-compatible base)", i, p.Name)
		}
		for key, val := range p.Headers {
			k := strings.TrimSpace(key)
			v := strings.TrimSpace(val)
			if k == "" {
				return fmt.Errorf("llm[%d] (%s): empty header name", i, p.Name)
			}
			if strings.ContainsAny(k, "\r\n:") || strings.ContainsAny(v, "\r\n") {
				return fmt.Errorf("llm[%d] (%s): invalid header %q", i, p.Name, k)
			}
			delete(c.LLM[i].Headers, key)
			if v != "" {
				if c.LLM[i].Headers == nil {
					c.LLM[i].Headers = map[string]string{}
				}
				c.LLM[i].Headers[k] = v
			}
		}
		if len(c.LLM[i].Headers) == 0 {
			c.LLM[i].Headers = nil
		}
	}
	return nil
}

// DictationBackend resolves the effective dictation inference backend:
// the per-module override, else the global asr.device, else auto.
func (a AsrConfig) DictationBackend() string {
	if a.DictationDevice != "" {
		return a.DictationDevice
	}
	if a.Device != "" {
		return a.Device
	}
	return "auto"
}

// MeetingsBackend resolves the effective meetings inference backend.
func (a AsrConfig) MeetingsBackend() string {
	if a.MeetingsDevice != "" {
		return a.MeetingsDevice
	}
	if a.Device != "" {
		return a.Device
	}
	return "auto"
}

// LLMByKey returns the profile with the given name, if configured.
// The bool is Go's "comma ok" idiom - same shape as map lookups.
func (c *Config) LLMByKey(name string) (LLMProfile, bool) {
	for _, p := range c.LLM {
		if p.Name == name {
			return p, true
		}
	}
	return LLMProfile{}, false
}

// Save writes the config back to path ("" = default location), pretty
// printed with 0600 perms. Secrets never go here (see CleanupConfig).
func Save(path string, c *Config) error {
	if path == "" {
		p, err := DefaultConfigPath()
		if err != nil {
			return err
		}
		path = p
	}
	if err := c.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o600)
}
