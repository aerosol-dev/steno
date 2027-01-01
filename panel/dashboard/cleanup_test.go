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
	cfg.Cleanup.Profile = "cleanup"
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
	if errStr := a.SaveCleanup(CleanupInput{
		ProviderName: "main",
		URL:          "https://api.example.com/v1",
		Model:        "m1",
	}); errStr != "" {
		t.Fatalf("add provider: %s", errStr)
	}
	if errStr := a.SaveCleanup(CleanupInput{
		Provider: "main", ProviderName: "main",
		URL: "https://api.example.com/v1", Model: "m1",
		Style: "natural",
	}); errStr != "" {
		t.Fatalf("save natural: %s", errStr)
	}
	got, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if got.Cleanup.Style != config.CleanupStyleNatural {
		t.Fatalf("style = %q, want natural", got.Cleanup.Style)
	}
	if errStr := a.SaveCleanup(CleanupInput{
		Provider: "main", ProviderName: "main",
		URL: "https://api.example.com/v1", Model: "m1",
		Style: "super_casual", SummarizeBullets: true,
	}); errStr != "" {
		t.Fatalf("save super casual: %s", errStr)
	}
	got, err = config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if got.Cleanup.Style != config.CleanupStyleSuperCasual || !got.Cleanup.SummarizeBullets {
		t.Fatalf("got style=%q summarize=%v, want super_casual true", got.Cleanup.Style, got.Cleanup.SummarizeBullets)
	}
	if errStr := a.SaveCleanup(CleanupInput{
		Provider: "main", ProviderName: "main",
		URL: "https://api.example.com/v1", Model: "m1",
		Style: "bogus",
	}); errStr == "" {
		t.Fatal("want invalid cleanup style error")
	}
}

func TestSaveCleanupDoesNotInventProvider(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	a := &App{}
	if errStr := a.SaveCleanup(CleanupInput{Style: "natural"}); errStr == "" {
		t.Fatal("want provider name error when no provider is selected")
	}
	if errStr := a.SaveCleanup(CleanupInput{Provider: "cleanup"}); errStr == "" {
		t.Fatal("want new provider validation when only the old implicit name is sent")
	}
	got, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.LLM) != 0 || got.Cleanup.Profile != "" || got.Cleanup.Enabled {
		t.Fatalf("provider invented from empty form: llm=%+v cleanup=%+v", got.LLM, got.Cleanup)
	}
}

func TestSaveCleanupCannotEnableWithoutModel(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	a := &App{}
	if errStr := a.SaveCleanup(CleanupInput{
		ProviderName: "main",
		URL:          "https://api.example.com/v1",
		Model:        "",
		Enabled:      true,
	}); errStr == "" {
		t.Fatal("want model error when enabling cleanup")
	}
	got, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.LLM) != 0 || got.Cleanup.Enabled || got.Cleanup.Profile != "" {
		t.Fatalf("failed enable saved state: llm=%+v cleanup=%+v", got.LLM, got.Cleanup)
	}
}

func TestSetCleanupEnabledRequiresProvider(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	a := &App{}
	if errStr := a.SetCleanupEnabled(true); errStr == "" {
		t.Fatal("want error enabling cleanup without a provider")
	}
	got, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if got.Cleanup.Enabled {
		t.Fatal("cleanup enabled without a provider")
	}
}

func TestBuildCleanupViewOmitsSyntheticProvider(t *testing.T) {
	fresh := config.Defaults()
	v := buildCleanupView(fresh, nil)
	if v.Provider != "" || len(v.Providers) != 0 || v.Enabled {
		t.Fatalf("fresh cleanup view = %+v", v)
	}
	stale := config.Defaults()
	stale.Cleanup.Profile = "cleanup"
	stale.Cleanup.Enabled = true
	v = buildCleanupView(stale, nil)
	if v.Provider != "" || len(v.Providers) != 0 || v.Enabled {
		t.Fatalf("stale cleanup view synthesized provider: %+v", v)
	}
	legacy := config.Defaults()
	legacy.Cleanup.Profile = "cleanup"
	legacy.Cleanup.Enabled = true
	legacy.LLM = append(legacy.LLM, config.LLMProfile{
		Name: "cleanup", URL: "https://api.example.com/v1", Model: "m1",
	})
	v = buildCleanupView(legacy, nil)
	if v.Provider != "cleanup" || len(v.Providers) != 1 || !v.Enabled || v.URL != "https://api.example.com/v1" {
		t.Fatalf("legacy explicit cleanup view = %+v", v)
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
	out := a.TestCleanup("um hello there", srv.URL+"/v1", "m", "test-key", "professional", true, "")
	if out != "- First point\n- Second point" {
		t.Fatalf("TestCleanup = %q", out)
	}
	if !strings.Contains(system, "short bullet points") || !strings.Contains(system, `beginning with "- "`) {
		t.Fatalf("bullet system prompt = %q", system)
	}
}

func TestTestCleanupReportsFriendlyAuthError(t *testing.T) {
	a := &App{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid key"}}`))
	}))
	defer srv.Close()
	out := a.TestCleanup("hello", srv.URL+"/v1", "m", "bad-key", "professional", false, "")
	if out != "error: API key rejected (401)" {
		t.Fatalf("TestCleanup = %q, want friendly 401 error", out)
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

func TestSaveCleanupGatewayIDHeader(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	a := &App{}
	if errStr := a.SaveCleanup(CleanupInput{
		ProviderName: "cloudflare",
		URL:          "https://api.cloudflare.com/client/v4/accounts/acct/ai/v1",
		Model:        "@cf/meta/llama-3.1-8b-instruct",
		GatewayID:    "steno",
	}); errStr != "" {
		t.Fatalf("add cloudflare provider: %s", errStr)
	}
	got, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	p, ok := got.LLMByKey("cloudflare")
	if !ok || p.Headers["cf-aig-gateway-id"] != "steno" {
		t.Fatalf("provider headers = %+v ok=%v", p.Headers, ok)
	}
	v := buildCleanupView(got, nil)
	if v.Provider != "cloudflare" || len(v.Providers) != 1 || v.Providers[0].GatewayID != "steno" {
		t.Fatalf("view providers = %+v", v.Providers)
	}
	if errStr := a.SaveCleanup(CleanupInput{
		Provider: "cloudflare", ProviderName: "cloudflare",
		URL:   "https://api.cloudflare.com/client/v4/accounts/acct/ai/v1",
		Model: "@cf/meta/llama-3.1-8b-instruct",
	}); errStr != "" {
		t.Fatalf("clear gateway: %s", errStr)
	}
	got, err = config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	p, _ = got.LLMByKey("cloudflare")
	if len(p.Headers) != 0 {
		t.Fatalf("headers after clear = %+v", p.Headers)
	}
}

func TestFetchModelsCloudflareSearchRoute(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/client/v4/accounts/acct/ai/models/search" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.Header.Get("cf-aig-gateway-id") != "steno" {
			t.Errorf("gateway header = %q", r.Header.Get("cf-aig-gateway-id"))
		}
		_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"@cf/meta/llama-3.1-8b-instruct"},{"name":"openai/gpt-4.1-mini"}]}`))
	}))
	defer srv.Close()
	a := &App{}
	res := a.FetchModels(srv.URL+"/client/v4/accounts/acct/ai/v1", "test-key", "steno")
	if res.Error != "" {
		t.Fatal(res.Error)
	}
	if len(res.Models) != 2 || res.Models[0] != "@cf/meta/llama-3.1-8b-instruct" || res.Models[1] != "openai/gpt-4.1-mini" {
		t.Fatalf("models = %v", res.Models)
	}
}

func TestSaveCleanupPersistsKeyOptional(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	a := &App{}
	if errStr := a.SaveCleanup(CleanupInput{
		Provider:     "__add__",
		ProviderName: "local",
		URL:          "http://localhost:11434/v1",
		Model:        "llama3.2",
		Style:        "professional",
		KeyOptional:  true,
	}); errStr != "" {
		t.Fatalf("add keyless provider: %s", errStr)
	}
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.LLM[0].KeyOptional {
		t.Fatalf("saved profile key_optional = false, want true")
	}
	// Editing the same provider without the flag clears it.
	if errStr := a.SaveCleanup(CleanupInput{
		Provider: "local",
		URL:      "https://api.example.com/v1",
		Model:    "m",
		Style:    "professional",
	}); errStr != "" {
		t.Fatalf("edit provider: %s", errStr)
	}
	cfg, err = config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LLM[0].KeyOptional {
		t.Fatalf("edited profile key_optional = true, want false")
	}
}

func TestMeetingCompleterKeylessProfiles(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	newCfg := func(p config.LLMProfile) *config.Config {
		cfg := config.Defaults()
		cfg.Cleanup.Enabled = true
		cfg.Cleanup.Profile = p.Name
		cfg.LLM = append(cfg.LLM, p)
		return cfg
	}
	// Remote profile without a key still refuses.
	remote := newCfg(config.LLMProfile{Name: "cleanup", URL: "https://api.example.com/v1", Model: "m"})
	if _, err := meetingLLMCompleter(remote); err == nil {
		t.Fatal("remote keyless profile: want error, got nil")
	}
	// key_optional profile is accepted without a key.
	flagged := newCfg(config.LLMProfile{Name: "cleanup", URL: "https://api.example.com/v1", Model: "m", KeyOptional: true})
	if _, err := meetingLLMCompleter(flagged); err != nil {
		t.Fatalf("key_optional profile: %v", err)
	}
	// Loopback URL is accepted without a key.
	local := newCfg(config.LLMProfile{Name: "cleanup", URL: "http://127.0.0.1:11434/v1", Model: "m"})
	if _, err := meetingLLMCompleter(local); err != nil {
		t.Fatalf("loopback profile: %v", err)
	}
}
