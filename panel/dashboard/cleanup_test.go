package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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
	if errStr := a.SaveCleanup(CleanupInput{Style: "super_casual", SummarizeBullets: true}); errStr != "" {
		t.Fatalf("save super casual: %s", errStr)
	}
	got, err = config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if got.Cleanup.Style != config.CleanupStyleSuperCasual || !got.Cleanup.SummarizeBullets {
		t.Fatalf("got style=%q summarize=%v, want super_casual true", got.Cleanup.Style, got.Cleanup.SummarizeBullets)
	}
	if errStr := a.SaveCleanup(CleanupInput{Style: "bogus"}); errStr == "" {
		t.Fatal("want invalid cleanup style error")
	}
}

func TestTestCleanupBulletOptionUsesBulletPrompt(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	var system string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(body, &req); err == nil && len(req.Messages) > 0 {
			system = req.Messages[0].Content
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"- First point\n- Second point"}}]}`))
	}))
	defer srv.Close()
	a := &App{}
	out := a.TestCleanup("um hello there", srv.URL+"/v1", "m", "test-key", "professional", true)
	if out != "- First point\n- Second point" {
		t.Fatalf("TestCleanup = %q", out)
	}
	if !strings.Contains(system, "short bullet points") || !strings.Contains(system, `beginning with "- "`) {
		t.Fatalf("bullet system prompt = %q", system)
	}
}

func TestSaveCleanupAddsAndSwitchesProvider(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	a := &App{}
	if errStr := a.SaveCleanup(CleanupInput{
		Provider: "openrouter",
		URL:      "https://openrouter.ai/api/v1",
		Model:    "deepseek/deepseek-chat",
		Style:    "super_casual",
	}); errStr != "" {
		t.Fatalf("add provider: %s", errStr)
	}
	got, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if got.Cleanup.Profile != "openrouter" {
		t.Fatalf("cleanup profile = %q, want openrouter", got.Cleanup.Profile)
	}
	p, ok := got.LLMByKey("openrouter")
	if !ok || p.URL != "https://openrouter.ai/api/v1" || p.Model != "deepseek/deepseek-chat" {
		t.Fatalf("provider = %+v ok=%v", p, ok)
	}
	if errStr := a.SaveCleanup(CleanupInput{
		Provider: "cleanup",
		URL:      "https://api.example.com/v1",
		Model:    "m2",
	}); errStr != "" {
		t.Fatalf("add second provider: %s", errStr)
	}
	got, err = config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if got.Cleanup.Profile != "cleanup" {
		t.Fatalf("cleanup profile = %q, want cleanup", got.Cleanup.Profile)
	}
	if _, ok := got.LLMByKey("openrouter"); !ok {
		t.Fatal("first provider lost after adding second")
	}
	if p, ok := got.LLMByKey("cleanup"); !ok || p.URL != "https://api.example.com/v1" || p.Model != "m2" {
		t.Fatalf("second provider = %+v ok=%v", p, ok)
	}
	if errStr := a.SaveCleanup(CleanupInput{Provider: "new-one", Style: "professional"}); errStr == "" {
		t.Fatal("want missing URL error for new provider")
	}
}

func TestSaveCleanupAddsAndRenamesProvider(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	a := &App{}
	if errStr := a.SaveCleanup(CleanupInput{
		ProviderName: "Work Mail",
		URL:          "https://api.example.com/v1",
		Model:        "m1",
	}); errStr != "" {
		t.Fatalf("add named provider: %s", errStr)
	}
	got, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if got.Cleanup.Profile != "Work Mail" {
		t.Fatalf("cleanup profile = %q", got.Cleanup.Profile)
	}
	if _, ok := got.LLMByKey("Work Mail"); !ok {
		t.Fatal("new provider missing")
	}
	if errStr := a.SaveCleanup(CleanupInput{
		Provider:     "Work Mail",
		ProviderName: "Personal Mail",
		URL:          "https://api.example.com/v1",
		Model:        "m2",
	}); errStr != "" {
		t.Fatalf("rename provider: %s", errStr)
	}
	got, err = config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if got.Cleanup.Profile != "Personal Mail" {
		t.Fatalf("cleanup profile after rename = %q", got.Cleanup.Profile)
	}
	if _, ok := got.LLMByKey("Work Mail"); ok {
		t.Fatal("old provider name remained after rename")
	}
	p, ok := got.LLMByKey("Personal Mail")
	if !ok || p.Model != "m2" {
		t.Fatalf("renamed provider = %+v ok=%v", p, ok)
	}
	if errStr := a.SaveCleanup(CleanupInput{
		Provider:     "Personal Mail",
		ProviderName: "cleanup",
		URL:          "https://api.example.com/v1",
		Model:        "m2",
	}); errStr != "" {
		t.Fatalf("rename to existing cleanup name: %s", errStr)
	}
	if errStr := a.SaveCleanup(CleanupInput{
		ProviderName: "cleanup",
		URL:          "https://other.example.com/v1",
		Model:        "m3",
	}); errStr == "" {
		t.Fatal("want duplicate provider name error on add")
	}
}
