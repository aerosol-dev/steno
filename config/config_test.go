package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveLoadRoundtripCleanup(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	cfg := Defaults()
	cfg.Cleanup.Enabled = true
	cfg.LLM = append(cfg.LLM, LLMProfile{Name: "cleanup", URL: "https://api.example.com/v1", Model: "m1"})
	if err := Save(p, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Cleanup.Enabled || got.Cleanup.Profile != "cleanup" {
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

func TestMeetingsLivePreviewAndMuteRoundtrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	cfg := Defaults()
	if cfg.Meetings.LivePreviewMS != DefaultLivePreviewMS {
		t.Fatalf("default live preview = %d", cfg.Meetings.LivePreviewMS)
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
	if gotOld.Meetings.LivePreviewMS != DefaultLivePreviewMS {
		t.Fatalf("missing live preview = %d, want default", gotOld.Meetings.LivePreviewMS)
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
