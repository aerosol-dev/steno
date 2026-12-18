package config

import (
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
