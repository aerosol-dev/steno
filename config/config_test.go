package config

import (
	"os"
	"path/filepath"
	"testing"

	"steno/dictionary"
)

func TestSaveLoadRoundtripCleanup(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	cfg := Defaults()
	cfg.Cleanup.Enabled = true
	cfg.Cleanup.Profile = "cleanup"
	cfg.LLM = append(cfg.LLM, LLMProfile{Name: "cleanup", URL: "https://api.example.com/v1", Model: "m1"})
	if err := Save(p, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Cleanup.Enabled || got.Cleanup.Profile != "cleanup" || got.Cleanup.Style != CleanupStyleProfessional {
		t.Fatalf("cleanup = %+v", got.Cleanup)
	}
	if pr, ok := got.LLMByKey("cleanup"); !ok || pr.URL != "https://api.example.com/v1" || pr.Model != "m1" {
		t.Fatalf("profile = %+v ok=%v", pr, ok)
	}
}

func TestValidateRejectsBadCleanupProfile(t *testing.T) {
	cfg := Defaults()
	cfg.LLM = append(cfg.LLM, LLMProfile{Name: "cleanup", URL: "https://api.example.com/v1"})
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	cfg.LLM[0].URL = "https://api.example.com"
	if err := cfg.Validate(); err == nil {
		t.Fatal("want error for URL without /v1")
	}
}

func TestDefaultsCleanupHasNoImplicitProfile(t *testing.T) {
	cfg := Defaults()
	if cfg.Cleanup.Profile != "" {
		t.Fatalf("default cleanup profile = %q, want empty", cfg.Cleanup.Profile)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.Cleanup.Profile != "" {
		t.Fatalf("Validate invented cleanup profile %q", cfg.Cleanup.Profile)
	}
}

func TestDefaultsDeliveryAndVad(t *testing.T) {
	d := Defaults()
	if d.Delivery.GraceMS != 200 {
		t.Fatalf("grace default = %d", d.Delivery.GraceMS)
	}
	if d.Asr.VadSensitivity != 2.2 {
		t.Fatalf("vad default = %v", d.Asr.VadSensitivity)
	}
	if d.Asr.Dictation != "parakeet" || d.Asr.Meetings != "parakeet" {
		t.Fatalf("engine defaults = dictation %q meetings %q, want parakeet both", d.Asr.Dictation, d.Asr.Meetings)
	}
}

func TestLoadKeepsNewDefaultsWhenAbsent(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	if err := os.WriteFile(p, []byte(`{"hotkey":"SUPER + SHIFT + D","asr":{"mode":"local"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if got.Delivery.GraceMS != 200 || got.Asr.VadSensitivity != 2.2 {
		t.Fatalf("new defaults lost: %+v %+v", got.Delivery, got.Asr)
	}
	if got.Asr.ParakeetModelPath == "" {
		t.Fatal("parakeet model path empty")
	}
	if got.Cleanup.Profile != "" {
		t.Fatalf("cleanup profile = %q, want empty without a provider", got.Cleanup.Profile)
	}
}

func TestValidateRejectsDangerBounds(t *testing.T) {
	cfg := Defaults()
	cfg.Delivery.GraceMS = 5000
	if err := cfg.Validate(); err == nil {
		t.Fatal("want error for grace > 2000")
	}
	cfg = Defaults()
	cfg.Asr.VadSensitivity = 0.5
	if err := cfg.Validate(); err == nil {
		t.Fatal("want error for vad < 1")
	}
}

func TestMeetingsSystemAudioDeviceRoundtrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	cfg := Defaults()
	if cfg.Meetings.SystemAudioDevice != "" {
		t.Fatalf("default system audio device = %q, want empty (default sink monitor)", cfg.Meetings.SystemAudioDevice)
	}
	cfg.Meetings.SystemAudioDevice = "  alsa_output.headset.monitor  "
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.Meetings.SystemAudioDevice != "alsa_output.headset.monitor" {
		t.Fatalf("not trimmed: %q", cfg.Meetings.SystemAudioDevice)
	}
	if err := Save(p, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if got.Meetings.SystemAudioDevice != "alsa_output.headset.monitor" {
		t.Fatalf("roundtrip = %q", got.Meetings.SystemAudioDevice)
	}
}

func TestMeetingsMicrophoneDeviceRoundtrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	cfg := Defaults()
	if cfg.Meetings.MicrophoneDevice != "" {
		t.Fatalf("default microphone device = %q, want empty", cfg.Meetings.MicrophoneDevice)
	}
	cfg.Meetings.MicrophoneDevice = "  alsa_input.mic  "
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.Meetings.MicrophoneDevice != "alsa_input.mic" {
		t.Fatalf("not trimmed: %q", cfg.Meetings.MicrophoneDevice)
	}
	if err := Save(p, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if got.Meetings.MicrophoneDevice != "alsa_input.mic" {
		t.Fatalf("roundtrip = %q", got.Meetings.MicrophoneDevice)
	}
}

func TestMeetingsAutoDetectRoundtripAndTypeValidation(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	cfg := Defaults()
	if cfg.Meetings.AutoDetect {
		t.Fatal("meetings.auto_detect must default off")
	}
	if err := Save(p, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if got.Meetings.AutoDetect {
		t.Fatal("saved default auto_detect should stay off")
	}
	cfg.Meetings.AutoDetect = true
	if err := Save(p, cfg); err != nil {
		t.Fatal(err)
	}
	got, err = Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Meetings.AutoDetect {
		t.Fatal("auto_detect true did not roundtrip")
	}
	// Old configs without the key keep the off default.
	old := filepath.Join(dir, "old.json")
	if err := os.WriteFile(old, []byte(`{"meetings":{"microphone_device":""}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	gotOld, err := Load(old)
	if err != nil {
		t.Fatal(err)
	}
	if gotOld.Meetings.AutoDetect {
		t.Fatal("missing auto_detect should default off")
	}
	// JSON is typed: a non-bool value must be a load error, not a silent
	// truthy/empty fallback.
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{"meetings":{"auto_detect":"yes"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(bad); err == nil {
		t.Fatal("want error for non-boolean auto_detect")
	}
}

func TestMeetingsLivePreviewAndMuteRoundtrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	cfg := Defaults()
	if cfg.Meetings.LivePreviewMS != 0 {
		t.Fatalf("default live preview = %d, want 0 (auto)", cfg.Meetings.LivePreviewMS)
	}
	if cfg.Meetings.MicMutedByDefault {
		t.Fatal("mic muted by default should default false")
	}
	cfg.Meetings.MicMutedByDefault = true
	cfg.Meetings.LivePreviewMS = 3000
	if err := Save(p, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Meetings.MicMutedByDefault || got.Meetings.LivePreviewMS != 3000 {
		t.Fatalf("meetings = %+v", got.Meetings)
	}
	// Old configs without the field keep the default.
	old := filepath.Join(dir, "old.json")
	if err := os.WriteFile(old, []byte(`{"meetings":{"microphone_device":""}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	gotOld, err := Load(old)
	if err != nil {
		t.Fatal(err)
	}
	if gotOld.Meetings.LivePreviewMS != 0 {
		t.Fatalf("missing live preview = %d, want auto (0)", gotOld.Meetings.LivePreviewMS)
	}
	cfg.Meetings.LivePreviewMS = 100
	if err := cfg.Validate(); err == nil {
		t.Fatal("want error for live preview < 500")
	}
	cfg.Meetings.LivePreviewMS = 20000
	if err := cfg.Validate(); err == nil {
		t.Fatal("want error for live preview > 10000")
	}
}

func TestAsrDeviceDefaultAndValidation(t *testing.T) {
	cfg := Defaults()
	if cfg.Asr.Device != "auto" {
		t.Fatalf("default asr.device = %q, want auto", cfg.Asr.Device)
	}
	for _, dev := range []string{"auto", "gpu", "cpu"} {
		cfg.Asr.Device = dev
		if err := cfg.Validate(); err != nil {
			t.Fatalf("device %q rejected: %v", dev, err)
		}
	}
	cfg.Asr.Device = "tpu"
	if err := cfg.Validate(); err == nil {
		t.Fatal("want error for invalid asr.device")
	}
}

func TestAsrPerModuleDeviceOverrides(t *testing.T) {
	cfg := Defaults()
	if cfg.Asr.DictationBackend() != "auto" || cfg.Asr.MeetingsBackend() != "auto" {
		t.Fatalf("defaults = %q/%q", cfg.Asr.DictationBackend(), cfg.Asr.MeetingsBackend())
	}
	cfg.Asr.Device = "cpu"
	if cfg.Asr.DictationBackend() != "cpu" || cfg.Asr.MeetingsBackend() != "cpu" {
		t.Fatalf("global fallback = %q/%q", cfg.Asr.DictationBackend(), cfg.Asr.MeetingsBackend())
	}
	cfg.Asr.DictationDevice = "gpu"
	cfg.Asr.MeetingsDevice = "auto"
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.Asr.DictationBackend() != "gpu" || cfg.Asr.MeetingsBackend() != "auto" {
		t.Fatalf("overrides = %q/%q", cfg.Asr.DictationBackend(), cfg.Asr.MeetingsBackend())
	}
	cfg.Asr.DictationDevice = "bad"
	if err := cfg.Validate(); err == nil {
		t.Fatal("want error for bad dictation_device")
	}
	cfg.Asr.DictationDevice = ""
	cfg.Asr.MeetingsDevice = "bad"
	if err := cfg.Validate(); err == nil {
		t.Fatal("want error for bad meetings_device")
	}
}

func TestHistoryModeDefaultAndRoundtrip(t *testing.T) {
	if got := Defaults().History.Mode; got != "local" {
		t.Fatalf("default history mode = %q, want local", got)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	cfg := Defaults()
	cfg.History.Mode = " Cloud "
	if err := Save(p, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if got.History.Mode != "cloud" {
		t.Fatalf("history mode = %q, want cloud", got.History.Mode)
	}
	// Old configs without history default to local.
	old := filepath.Join(dir, "old.json")
	if err := os.WriteFile(old, []byte(`{"hotkey":"SUPER + SHIFT + D"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = Load(old)
	if err != nil {
		t.Fatal(err)
	}
	if got.History.Mode != "local" {
		t.Fatalf("missing history mode = %q, want local", got.History.Mode)
	}
	cfg = Defaults()
	cfg.History.Mode = "elsewhere"
	if err := cfg.Validate(); err == nil {
		t.Fatal("want invalid history mode error")
	}
}

func TestCleanupStyleDefaultAndValidation(t *testing.T) {
	cfg := Defaults()
	if cfg.Cleanup.Style != CleanupStyleProfessional {
		t.Fatalf("default style = %q", cfg.Cleanup.Style)
	}
	cfg.Cleanup.Style = "Natural"
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.Cleanup.Style != CleanupStyleNatural {
		t.Fatalf("normalized style = %q", cfg.Cleanup.Style)
	}
	cfg.Cleanup.Style = "Super_Casual"
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.Cleanup.Style != CleanupStyleSuperCasual {
		t.Fatalf("normalized super casual style = %q", cfg.Cleanup.Style)
	}
	cfg.Cleanup.Style = "bogus"
	if err := cfg.Validate(); err == nil {
		t.Fatal("want invalid cleanup style error")
	}
}

func TestCleanupSummarizeBulletsDefaultAndRoundtrip(t *testing.T) {
	cfg := Defaults()
	if cfg.Cleanup.SummarizeBullets {
		t.Fatal("summarize bullets should default off")
	}
	cfg.Cleanup.SummarizeBullets = true
	cfg.Cleanup.Style = CleanupStyleSuperCasual
	path := filepath.Join(t.TempDir(), "config.json")
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Cleanup.SummarizeBullets || got.Cleanup.Style != CleanupStyleSuperCasual {
		t.Fatalf("cleanup roundtrip = %+v", got.Cleanup)
	}
}

func TestLLMProfileHeadersRoundtrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	cfg := Defaults()
	cfg.LLM = append(cfg.LLM, LLMProfile{
		Name: "cf", URL: "https://example.com/v1", Model: "m",
		Headers: map[string]string{"cf-aig-gateway-id": "steno"},
	})
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := Save(p, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	pr, ok := got.LLMByKey("cf")
	if !ok || pr.Headers["cf-aig-gateway-id"] != "steno" {
		t.Fatalf("headers = %+v ok=%v", pr.Headers, ok)
	}
	bad := Defaults()
	bad.LLM = append(bad.LLM, LLMProfile{Name: "bad", URL: "https://example.com/v1", Headers: map[string]string{"X\nBad": "v"}})
	if err := bad.Validate(); err == nil {
		t.Fatal("invalid header name accepted")
	}
}

func TestDictionaryNormalizationAndDuplicates(t *testing.T) {
	cfg := Defaults()
	cfg.Dictionary = []dictionary.Entry{
		{Term: "  Steno ", Variants: []string{" staying   out ", "staying out"}},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Dictionary) != 1 || cfg.Dictionary[0].Term != "Steno" || len(cfg.Dictionary[0].Variants) != 1 {
		t.Fatalf("dictionary = %+v", cfg.Dictionary)
	}
	cfg.Dictionary = append(cfg.Dictionary, dictionary.Entry{Term: "steno"})
	if err := cfg.Validate(); err == nil {
		t.Fatal("duplicate dictionary term accepted")
	}
}

func TestAsrModelDefaultsAutoAndRoundtrips(t *testing.T) {
	cfg := Defaults()
	if cfg.Asr.Model != "auto" {
		t.Fatalf("default asr.model = %q, want auto", cfg.Asr.Model)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	cfg.Asr.Model = "  parakeet-tdt-0.6b-v3  "
	if err := Save(p, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if got.Asr.Model != "parakeet-tdt-0.6b-v3" {
		t.Fatalf("asr.model roundtrip = %q", got.Asr.Model)
	}
	// Missing field in an old file keeps the default auto.
	old := filepath.Join(dir, "old.json")
	if err := os.WriteFile(old, []byte(`{"language":"en"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = Load(old)
	if err != nil {
		t.Fatal(err)
	}
	if got.Asr.Model != "auto" {
		t.Fatalf("missing asr.model = %q, want auto", got.Asr.Model)
	}
}

func TestDictationKeepBarVisibleWhenIdleRoundtrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	cfg := Defaults()
	if cfg.Dictation.KeepBarVisibleWhenIdle {
		t.Fatal("keep_bar_visible_when_idle must default false")
	}
	cfg.Dictation.KeepBarVisibleWhenIdle = true
	if err := Save(p, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Dictation.KeepBarVisibleWhenIdle {
		t.Fatal("keep_bar_visible_when_idle did not roundtrip")
	}
}

func TestUIThemeDefaultAndValidation(t *testing.T) {
	cfg := Defaults()
	if cfg.UI.Theme != ThemeSystem {
		t.Fatalf("default ui.theme = %q, want %q", cfg.UI.Theme, ThemeSystem)
	}
	cfg.UI.Theme = " Light "
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid theme rejected: %v", err)
	}
	if cfg.UI.Theme != ThemeLight {
		t.Fatalf("normalized ui.theme = %q, want %q", cfg.UI.Theme, ThemeLight)
	}
	cfg.UI.Theme = "sepia"
	if err := cfg.Validate(); err == nil {
		t.Fatal("want error for unknown ui.theme")
	}
}

func TestLLMProfileKeyRequired(t *testing.T) {
	cases := []struct {
		name    string
		profile LLMProfile
		want    bool
	}{
		{"remote needs key", LLMProfile{Name: "p", URL: "https://api.example.com/v1", Model: "m"}, true},
		{"flag waives key", LLMProfile{Name: "p", URL: "https://api.example.com/v1", Model: "m", KeyOptional: true}, false},
		{"localhost implied", LLMProfile{Name: "p", URL: "http://localhost:11434/v1", Model: "m"}, false},
		{"loopback IP implied", LLMProfile{Name: "p", URL: "http://127.0.0.1:1234/v1", Model: "m"}, false},
		{"ipv6 loopback implied", LLMProfile{Name: "p", URL: "http://[::1]:11434/v1", Model: "m"}, false},
		{"loopback not a domain", LLMProfile{Name: "p", URL: "https://localhost.example.com/v1", Model: "m"}, true},
		{"garbage URL needs key", LLMProfile{Name: "p", URL: "://bad", Model: "m"}, true},
		{"empty URL needs key", LLMProfile{Name: "p", Model: "m"}, true},
	}
	for _, tc := range cases {
		if got := tc.profile.KeyRequired(); got != tc.want {
			t.Errorf("%s: KeyRequired() = %v, want %v", tc.name, got, tc.want)
		}
	}
}
