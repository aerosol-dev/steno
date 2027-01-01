package bar

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"steno/config"
	"steno/dictionary"
	"steno/livecontrol"
)

func TestCleanupTextSelectsBulletSummaryAndStyle(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("STENO_TEST_LLM_KEY", "test-key")
	var systems []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		system := ""
		if len(req.Messages) > 0 {
			system = req.Messages[0].Content
		}
		systems = append(systems, system)
		content := "casual cleaned text"
		if strings.Contains(system, "short bullet points") {
			content = "- First point\n- Second point"
		}
		resp, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"content": content}}},
		})
		_, _ = w.Write(resp)
	}))
	defer srv.Close()
	cfg := config.Defaults()
	cfg.Cleanup.Enabled = true
	cfg.Cleanup.Profile = "cleanup"
	cfg.Cleanup.Style = config.CleanupStyleSuperCasual
	cfg.Cleanup.SummarizeBullets = true
	cfg.LLM = append(cfg.LLM, config.LLMProfile{Name: "cleanup", URL: srv.URL + "/v1", Model: "m", KeyEnv: "STENO_TEST_LLM_KEY"})
	if err := config.Save("", cfg); err != nil {
		t.Fatal(err)
	}
	out, err := cleanupText(context.Background(), "um hello there")
	if err != nil || out != "- First point\n- Second point" {
		t.Fatalf("bullet cleanup = %q, err=%v", out, err)
	}
	if len(systems) != 1 || !strings.Contains(systems[0], "short bullet points") {
		t.Fatalf("bullet system prompt = %q", systems)
	}
	cfg.Cleanup.SummarizeBullets = false
	if err := config.Save("", cfg); err != nil {
		t.Fatal(err)
	}
	out, err = cleanupText(context.Background(), "um hello there")
	if err != nil || out != "casual cleaned text" {
		t.Fatalf("super casual cleanup = %q, err=%v", out, err)
	}
	if len(systems) != 2 || !strings.Contains(systems[1], "very casual") || !strings.Contains(systems[1], "lowercase for sentence starts") {
		t.Fatalf("super casual system prompt = %q", systems)
	}
}

func TestControllerDictationDeliversRawOnBulletSummaryFailure(t *testing.T) {
	ui := &fakeUI{clipboard: "previous clipboard", focusClass: "firefox", focusAddr: "0xabc"}
	stream := newFakeStream(loudPCM())
	c := newTestController(t, ui, stream)
	var pasted string
	c.sendPasteChord = func(terminal bool) error {
		pasted, _ = ui.ClipboardGet()
		return nil
	}
	t.Setenv("STENO_FAIL_LLM_KEY", "test-key")
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		http.Error(w, "upstream down", http.StatusBadGateway)
	}))
	defer srv.Close()
	cfg := config.Defaults()
	cfg.Cleanup.Enabled = true
	cfg.Cleanup.Profile = "cleanup"
	cfg.Cleanup.SummarizeBullets = true
	cfg.LLM = append(cfg.LLM, config.LLMProfile{Name: "cleanup", URL: srv.URL + "/v1", Model: "m", KeyEnv: "STENO_FAIL_LLM_KEY"})
	if err := config.Save("", cfg); err != nil {
		t.Fatal(err)
	}
	c.HandleCommand(livecontrol.Cmd{Cmd: "start"})
	waitFor(t, "recording phase", func() bool {
		busy, ph := c.testState()
		return busy && ph == phaseRecording
	})
	<-stream.served
	c.HandleCommand(livecontrol.Cmd{Cmd: "finish"})
	waitFor(t, "idle after finish", func() bool {
		busy, ph := c.testState()
		return !busy && ph == phaseIdle
	})
	if !called {
		t.Fatal("bullet summary LLM was not called")
	}
	if pasted != "hello from fake audio" {
		t.Fatalf("pasted = %q, want raw transcript fallback", pasted)
	}
}

func saveCleanupLLMConfig(t *testing.T, url string) {
	t.Helper()
	t.Setenv("STENO_TEST_LLM_KEY", "test-key")
	cfg := config.Defaults()
	cfg.Cleanup.Enabled = true
	cfg.Cleanup.Profile = "cleanup"
	cfg.LLM = append(cfg.LLM, config.LLMProfile{Name: "cleanup", URL: url, Model: "m", KeyEnv: "STENO_TEST_LLM_KEY"})
	if err := config.Save("", cfg); err != nil {
		t.Fatal(err)
	}
}

func TestControllerDictationCleanupAuthErrorNotifiesRaw(t *testing.T) {
	ui := &fakeUI{clipboard: "previous", focusClass: "firefox", focusAddr: "0xabc"}
	stream := newFakeStream(loudPCM())
	c := newTestController(t, ui, stream)
	var pasted string
	c.sendPasteChord = func(terminal bool) error {
		pasted, _ = ui.ClipboardGet()
		return nil
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
	}))
	defer srv.Close()
	saveCleanupLLMConfig(t, srv.URL+"/v1")

	c.HandleCommand(livecontrol.Cmd{Cmd: "start"})
	waitFor(t, "recording phase", func() bool {
		busy, ph := c.testState()
		return busy && ph == phaseRecording
	})
	<-stream.served
	c.HandleCommand(livecontrol.Cmd{Cmd: "finish"})
	waitFor(t, "idle after cleanup failure", func() bool {
		busy, ph := c.testState()
		return !busy && ph == phaseIdle
	})
	if pasted != "hello from fake audio" {
		t.Fatalf("pasted = %q, want raw transcript fallback", pasted)
	}
	_, _, _, _, notifies, _ := ui.snapshot()
	if len(notifies) != 1 || !strings.Contains(notifies[0], "AI cleanup failed: API key rejected (401)") || !strings.Contains(notifies[0], "Raw transcript pasted") {
		t.Fatalf("notifications = %#v", notifies)
	}
}

func TestControllerDictationCleanupTimeoutNotifiesRaw(t *testing.T) {
	ui := &fakeUI{clipboard: "previous", focusClass: "firefox", focusAddr: "0xabc"}
	stream := newFakeStream(loudPCM())
	c := newTestController(t, ui, stream)
	c.cleanupTimeout = 40 * time.Millisecond
	var pasted string
	c.sendPasteChord = func(terminal bool) error {
		pasted, _ = ui.ClipboardGet()
		return nil
	}
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-stop:
		}
	}))
	defer func() {
		close(stop)
		srv.Close()
	}()
	saveCleanupLLMConfig(t, srv.URL+"/v1")

	c.HandleCommand(livecontrol.Cmd{Cmd: "start"})
	waitFor(t, "recording phase", func() bool {
		busy, ph := c.testState()
		return busy && ph == phaseRecording
	})
	<-stream.served
	c.HandleCommand(livecontrol.Cmd{Cmd: "finish"})
	waitFor(t, "idle after cleanup timeout", func() bool {
		busy, ph := c.testState()
		return !busy && ph == phaseIdle
	})
	if pasted != "hello from fake audio" {
		t.Fatalf("pasted = %q, want raw transcript fallback", pasted)
	}
	_, _, _, _, notifies, _ := ui.snapshot()
	if len(notifies) != 1 || !strings.Contains(notifies[0], "AI cleanup failed: timed out") {
		t.Fatalf("notifications = %#v", notifies)
	}
}

func TestControllerDictationCleanupCancelNotifiesRaw(t *testing.T) {
	ui := &fakeUI{clipboard: "previous", focusClass: "firefox", focusAddr: "0xabc"}
	stream := newFakeStream(loudPCM())
	c := newTestController(t, ui, stream)
	var pasted string
	c.sendPasteChord = func(terminal bool) error {
		pasted, _ = ui.ClipboardGet()
		return nil
	}
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-stop:
		}
	}))
	defer func() {
		close(stop)
		srv.Close()
	}()
	saveCleanupLLMConfig(t, srv.URL+"/v1")

	c.HandleCommand(livecontrol.Cmd{Cmd: "start"})
	waitFor(t, "recording phase", func() bool {
		busy, ph := c.testState()
		return busy && ph == phaseRecording
	})
	<-stream.served
	c.HandleCommand(livecontrol.Cmd{Cmd: "finish"})
	waitFor(t, "cleaning phase", func() bool {
		_, ph := c.testState()
		return ph == phaseCleaning
	})
	c.HandleCommand(livecontrol.Cmd{Cmd: "cancel"})
	waitFor(t, "idle after cleanup cancel", func() bool {
		busy, ph := c.testState()
		return !busy && ph == phaseIdle
	})
	if pasted != "hello from fake audio" {
		t.Fatalf("pasted = %q, want raw transcript fallback", pasted)
	}
	_, _, _, _, notifies, _ := ui.snapshot()
	if len(notifies) != 1 || !strings.Contains(notifies[0], "AI cleanup cancelled") {
		t.Fatalf("notifications = %#v", notifies)
	}
}

func TestCleanupTextSendsDictionaryPrompt(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("STENO_DICT_LLM_KEY", "test-key")
	var system string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		if len(req.Messages) > 0 {
			system = req.Messages[0].Content
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"clean text"}}]}`))
	}))
	defer srv.Close()
	cfg := config.Defaults()
	cfg.Cleanup.Enabled = true
	cfg.Cleanup.Profile = "cleanup"
	cfg.LLM = append(cfg.LLM, config.LLMProfile{Name: "cleanup", URL: srv.URL + "/v1", Model: "m", KeyEnv: "STENO_DICT_LLM_KEY"})
	cfg.Dictionary = []dictionary.Entry{{Term: "Steno", Variants: []string{"staying out"}}}
	if err := config.Save("", cfg); err != nil {
		t.Fatal(err)
	}
	out, err := cleanupText(context.Background(), "hello")
	if err != nil || out != "clean text" {
		t.Fatalf("cleanup = %q err=%v", out, err)
	}
	if !strings.Contains(system, "Personal dictionary") || !strings.Contains(system, "- Steno (misheard as: staying out)") {
		t.Fatalf("dictionary prompt missing: %q", system)
	}
	if got := applyDictionary("staying out works"); got != "Steno works" {
		t.Fatalf("applyDictionary = %q", got)
	}
}

func TestControllerDictationCleanupKeylessLocalProvider(t *testing.T) {
	ui := &fakeUI{clipboard: "previous", focusClass: "firefox", focusAddr: "0xabc"}
	stream := newFakeStream(loudPCM())
	c := newTestController(t, ui, stream)
	var pasted string
	c.sendPasteChord = func(terminal bool) error {
		pasted, _ = ui.ClipboardGet()
		return nil
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("keyless request carried Authorization header %q", r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"hello, from the local model"}}]}`))
	}))
	defer srv.Close()
	t.Setenv("STENO_TEST_LLM_KEY", "")
	cfg := config.Defaults()
	cfg.Cleanup.Enabled = true
	cfg.Cleanup.Profile = "cleanup"
	cfg.LLM = append(cfg.LLM, config.LLMProfile{Name: "cleanup", URL: srv.URL + "/v1", Model: "m"})
	if err := config.Save("", cfg); err != nil {
		t.Fatal(err)
	}

	c.HandleCommand(livecontrol.Cmd{Cmd: "start"})
	waitFor(t, "recording phase", func() bool {
		busy, ph := c.testState()
		return busy && ph == phaseRecording
	})
	<-stream.served
	c.HandleCommand(livecontrol.Cmd{Cmd: "finish"})
	waitFor(t, "idle after cleanup", func() bool {
		busy, ph := c.testState()
		return !busy && ph == phaseIdle
	})
	if pasted != "hello, from the local model" {
		t.Fatalf("pasted = %q, want cleaned transcript", pasted)
	}
	_, _, _, _, notifies, _ := ui.snapshot()
	if len(notifies) != 0 {
		t.Fatalf("notifications = %#v, want none", notifies)
	}
}
