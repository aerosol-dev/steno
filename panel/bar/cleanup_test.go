package bar

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"steno/config"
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
	out, err := cleanupText("um hello there")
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
	out, err = cleanupText("um hello there")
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
