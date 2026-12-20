package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"steno/config"
	"steno/store"
)

func TestHistoryBindingsListDetailSearchDelete(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dataDir)
	ctx := context.Background()
	st, err := store.Open(filepath.Join(dataDir, "steno", "steno.db"))
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 19, 12, 0, 0, 0, time.Local)
	details := make([]store.SessionDetail, 0, 2)
	for _, in := range []store.DictationInput{
		{StartedAt: base, DurationMS: 1200, Text: "Send the alpha report", RawText: "um send the alpha report"},
		{StartedAt: base.Add(time.Minute), DurationMS: 2400, Text: "Call beta tomorrow", RawText: "call beta tomorrow", SyncState: store.SyncPending},
	} {
		d, err := st.SaveDictation(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		details = append(details, d)
	}
	meeting, err := st.CreateSession(ctx, store.Session{Kind: store.KindMeeting, Title: "Standup"})
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	a := &App{}
	defer a.closeStore()

	list := a.ListHistory("", 10)
	if list.Error != "" || len(list.Dictations) != 2 || list.Dictations[0].Text != "Call beta tomorrow" {
		t.Fatalf("list = %+v", list)
	}
	search := a.ListHistory("ALPHA", 10)
	if search.Error != "" || len(search.Dictations) != 1 || search.Dictations[0].Text != "Send the alpha report" {
		t.Fatalf("search = %+v", search)
	}
	search = a.ListHistory("um send", 10)
	if search.Error != "" || len(search.Dictations) != 1 {
		t.Fatalf("raw search = %+v", search)
	}

	got := a.GetHistory(details[0].ID)
	if got.Error != "" || got.Detail == nil || len(got.Detail.Segments) != 1 ||
		got.Detail.Segments[0].RawText != "um send the alpha report" {
		t.Fatalf("detail = %+v", got)
	}
	if res := a.GetHistory(meeting.ID); res.Error == "" {
		t.Fatalf("meeting should not open in history: %+v", res)
	}
	if errStr := a.DeleteHistory(meeting.ID); errStr == "" {
		t.Fatal("meeting should not delete through history")
	}
	if errStr := a.DeleteHistory(details[1].ID); errStr != "" {
		t.Fatalf("delete: %s", errStr)
	}
	list = a.ListHistory("", 10)
	if list.Error != "" || len(list.Dictations) != 1 || list.Dictations[0].ID != details[0].ID {
		t.Fatalf("after delete = %+v", list)
	}
}

func TestHistorySettingsBinding(t *testing.T) {
	cfgDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgDir)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	a := &App{}
	if errStr := a.SaveHistory(HistoryInput{Mode: " Cloud "}); errStr != "" {
		t.Fatalf("save cloud: %s", errStr)
	}
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.History.Mode != "cloud" {
		t.Fatalf("mode = %q, want cloud", cfg.History.Mode)
	}
	if errStr := a.SaveHistory(HistoryInput{Mode: "bad"}); errStr == "" || !strings.Contains(errStr, "off, local or cloud") {
		t.Fatalf("invalid save = %q", errStr)
	}
	if errStr := a.SaveHistory(HistoryInput{Mode: "off"}); errStr != "" {
		t.Fatalf("save off: %s", errStr)
	}
	cfg, err = config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.History.Mode != "off" {
		t.Fatalf("mode = %q, want off", cfg.History.Mode)
	}
}
