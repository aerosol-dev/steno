package main

import (
	"testing"

	"steno/config"
)

func TestSetCleanupEnabledPreservesConfig(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	cfg := config.Defaults()
	cfg.Cleanup.Enabled = true
	cfg.LLM = append(cfg.LLM, config.LLMProfile{
		Name: "cleanup", URL: "https://api.example.com/v1", Model: "m1",
	})
	if err := config.Save("", cfg); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	if errStr := a.SetCleanupEnabled(false); errStr != "" {
		t.Fatalf("disable: %s", errStr)
	}
	got, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if got.Cleanup.Enabled {
		t.Fatal("cleanup still enabled after toggle off")
	}
	profile, ok := got.LLMByKey("cleanup")
	if !ok || profile.URL != "https://api.example.com/v1" || profile.Model != "m1" {
		t.Fatalf("toggle touched profile: %+v ok=%v", profile, ok)
	}
	if errStr := a.SetCleanupEnabled(true); errStr != "" {
		t.Fatalf("enable: %s", errStr)
	}
	got, err = config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Cleanup.Enabled {
		t.Fatal("cleanup not enabled after toggle on")
	}
}

func TestSaveCleanupStyle(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	a := &App{}
	if errStr := a.SaveCleanup(CleanupInput{Style: "natural"}); errStr != "" {
		t.Fatalf("save natural: %s", errStr)
	}
	got, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if got.Cleanup.Style != config.CleanupStyleNatural {
		t.Fatalf("style = %q, want natural", got.Cleanup.Style)
	}
	if errStr := a.SaveCleanup(CleanupInput{Style: "bogus"}); errStr == "" {
		t.Fatal("want invalid cleanup style error")
	}
}
