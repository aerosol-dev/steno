package config

import (
	"path/filepath"
	"testing"
)

func TestLoadEnvOverridesFileAndDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := Defaults()
	cfg.Delivery.GraceMS = 111
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STENO__CLEANUP__ENABLED", "true")
	t.Setenv("STENO__CLEANUP__STYLE", "natural")
	t.Setenv("STENO__CLEANUP__SUMMARIZE_BULLETS", "true")
	t.Setenv("STENO__DELIVERY__GRACE_MS", "222")
	t.Setenv("STENO__DEBUG", "1")
	t.Setenv("STENO__LANGUAGE", "nl")
	t.Setenv("STENO__MEETINGS__LIVE_PREVIEW_MS", "1000")
	t.Setenv("STENO__ASR__VAD_SENSITIVITY", "3.5")
	t.Setenv("STENO__MEETINGS__MICROPHONE_DEVICE", "mic-x")

	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.Debug || loaded.Language != "nl" {
		t.Fatalf("top-level env override = debug=%v language=%q", loaded.Debug, loaded.Language)
	}
	if !loaded.Cleanup.Enabled || loaded.Cleanup.Style != CleanupStyleNatural || !loaded.Cleanup.SummarizeBullets {
		t.Fatalf("cleanup env override = %+v", loaded.Cleanup)
	}
	if loaded.Delivery.GraceMS != 222 {
		t.Fatalf("grace env override = %d, want 222", loaded.Delivery.GraceMS)
	}
	if loaded.Meetings.LivePreviewMS != 1000 || loaded.Meetings.MicrophoneDevice != "mic-x" {
		t.Fatalf("meetings env override = %+v", loaded.Meetings)
	}
	if loaded.Asr.VadSensitivity != 3.5 {
		t.Fatalf("vad env override = %v", loaded.Asr.VadSensitivity)
	}
}

func TestLoadEnvOverridesApplyWithoutConfigFile(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("STENO__DEBUG", "true")
	loaded, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.Debug {
		t.Fatal("debug env override was dropped when config file was missing")
	}
	if loaded.Hotkey != "SUPER + SHIFT + D" || loaded.Cleanup.Style != CleanupStyleProfessional {
		t.Fatalf("defaults lost with env override: %+v", loaded)
	}
}

func TestLoadEnvOverrideErrors(t *testing.T) {
	cases := []struct {
		name string
		key  string
		val  string
	}{
		{"bad bool", "STENO__CLEANUP__ENABLED", "maybe"},
		{"bad int", "STENO__DELIVERY__GRACE_MS", "nope"},
		{"bad float", "STENO__ASR__VAD_SENSITIVITY", "high"},
		{"unknown field", "STENO__NOPE", "1"},
		{"array override", "STENO__LLM__NAME", "x"},
		{"validation failure", "STENO__CLEANUP__STYLE", "bogus"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.key, tc.val)
			if _, err := Load(filepath.Join(t.TempDir(), "missing.json")); err == nil {
				t.Fatalf("%s=%q was silently ignored", tc.key, tc.val)
			}
		})
	}
}

func TestLoadMissingConfigStillValidatesDefaults(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if _, err := Load(""); err != nil {
		t.Fatalf("missing config with defaults failed: %v", err)
	}
}
