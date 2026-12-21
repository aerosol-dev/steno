package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"steno/config"
	"steno/store"
)

func setupMeetingFailureEnv(t *testing.T) (*App, *store.Store, string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	a := NewApp()
	st, err := a.openStore()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		a.closeStore()
		_ = st.Close()
	})
	dataDir, err := config.DefaultDataDir()
	if err != nil {
		t.Fatal(err)
	}
	return a, st, dataDir
}

func writeFakeWAV(t *testing.T, path string, dataBytes int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 44+dataBytes)
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRecoverInterruptedMeetings(t *testing.T) {
	a, st, dataDir := setupMeetingFailureEnv(t)
	ctx := context.Background()

	rec, err := st.CreateSession(ctx, store.Session{Title: "crash", Kind: store.KindMeeting})
	if err != nil {
		t.Fatal(err)
	}
	recMic := filepath.Join(dataDir, "meetings", rec.ID, "mic.wav")
	recSys := filepath.Join(dataDir, "meetings", rec.ID, "system.wav")
	writeFakeWAV(t, recMic, 64000)
	writeFakeWAV(t, recSys, 32000)
	if err := st.SetSessionAudio(ctx, rec.ID, "mic-dev", "sys-dev", recMic, recSys); err != nil {
		t.Fatal(err)
	}

	done, err := st.CreateSession(ctx, store.Session{Title: "stale audio", Kind: store.KindMeeting})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.EndSession(ctx, done.ID, 1000, store.StatusCompleted); err != nil {
		t.Fatal(err)
	}
	staleMic := filepath.Join(dataDir, "meetings", done.ID, "mic.wav")
	writeFakeWAV(t, staleMic, 32000)
	if err := st.SetSessionAudio(ctx, done.ID, "", "", staleMic, ""); err != nil {
		t.Fatal(err)
	}

	a.recoverInterruptedMeetings()

	gotRec, err := st.GetSession(ctx, rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotRec.Status != store.StatusFailed {
		t.Fatalf("recording status = %q, want failed", gotRec.Status)
	}
	if gotRec.DurationMS != 2000 {
		t.Fatalf("recording duration = %d ms, want 2000", gotRec.DurationMS)
	}
	if _, err := os.Stat(recMic); err != nil {
		t.Fatalf("failed meeting must keep retry audio: %v", err)
	}
	if _, err := os.Stat(recSys); err != nil {
		t.Fatalf("failed meeting must keep system audio: %v", err)
	}

	gotDone, err := st.GetSession(ctx, done.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotDone.AudioMic != "" || gotDone.AudioSystem != "" {
		t.Fatalf("completed meeting still references audio: %+v", gotDone.Session)
	}
	if _, err := os.Stat(staleMic); !os.IsNotExist(err) {
		t.Fatalf("completed meeting stale WAV not removed: %v", err)
	}
}

func TestRetryMeetingTranscribeMissingModelKeepsAudio(t *testing.T) {
	a, st, dataDir := setupMeetingFailureEnv(t)
	ctx := context.Background()
	cfg := config.Defaults()
	cfg.Asr.Meetings = "parakeet"
	cfg.Asr.MeetingsDevice = "cpu"
	cfg.Asr.DictationDevice = "cpu"
	cfg.Asr.ParakeetModelPath = filepath.Join(dataDir, "models", "missing.bin")
	if err := config.Save("", cfg); err != nil {
		t.Fatal(err)
	}

	sess, err := st.CreateSession(ctx, store.Session{Title: "missing model", Kind: store.KindMeeting})
	if err != nil {
		t.Fatal(err)
	}
	micPath := filepath.Join(dataDir, "meetings", sess.ID, "mic.wav")
	writeFakeWAV(t, micPath, 32000)
	if err := st.SetSessionAudio(ctx, sess.ID, "mic-dev", "", micPath, ""); err != nil {
		t.Fatal(err)
	}
	if err := st.EndSession(ctx, sess.ID, 1000, store.StatusFailed); err != nil {
		t.Fatal(err)
	}

	res := a.RetryMeetingTranscribe(sess.ID)
	if res.Error == "" {
		t.Fatal("retry with missing model unexpectedly succeeded")
	}
	detail, err := st.GetSession(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Status != store.StatusFailed {
		t.Fatalf("status = %q, want failed", detail.Status)
	}
	if detail.AudioMic == "" {
		t.Fatal("failed retry cleared audio path")
	}
	if _, err := os.Stat(micPath); err != nil {
		t.Fatalf("failed retry deleted audio: %v", err)
	}
}

func TestApplyMeetingLLMFailureKeepsRawTranscript(t *testing.T) {
	a, st, _ := setupMeetingFailureEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "llm down", http.StatusBadGateway)
	}))
	defer srv.Close()
	t.Setenv("STENO_TEST_LLM_KEY", "test-key")
	cfg := config.Defaults()
	cfg.Cleanup.Profile = "cleanup"
	cfg.LLM = append(cfg.LLM, config.LLMProfile{
		Name: "cleanup", URL: srv.URL + "/v1", Model: "test-model", KeyEnv: "STENO_TEST_LLM_KEY",
	})
	cfg.Meetings.CleanupEnabled = true
	cfg.Meetings.NotesEnabled = true
	if err := config.Save("", cfg); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	sess, err := st.CreateSession(ctx, store.Session{Title: "llm fail", Kind: store.KindMeeting})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendSegment(ctx, store.Segment{
		SessionID: sess.ID, Channel: store.ChannelMe, T0MS: 0, T1MS: 1000,
		Text: "raw um transcript", RawText: "raw um transcript", Model: "parakeet",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.EndSession(ctx, sess.ID, 1000, store.StatusCompleted); err != nil {
		t.Fatal(err)
	}

	notice := a.applyMeetingLLM(ctx, st, sess.ID, cfg)
	if !strings.Contains(notice, "cleanup skipped") || !strings.Contains(notice, "notes skipped") {
		t.Fatalf("notice = %q, want cleanup and notes skipped", notice)
	}
	detail, err := st.GetSession(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Segments) != 1 || detail.Segments[0].Text != "raw um transcript" {
		t.Fatalf("raw transcript changed on LLM failure: %+v", detail.Segments)
	}
	if detail.Notes != "" {
		t.Fatalf("notes saved despite LLM failure: %q", detail.Notes)
	}
}
