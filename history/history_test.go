package history

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"steno/config"
	"steno/store"
)

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "steno.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func testDictation(start time.Time) store.DictationInput {
	return store.DictationInput{
		StartedAt:  start,
		DurationMS: 4200,
		Title:      DefaultTitle(start),
		Text:       "Cleaned dictation.",
		RawText:    "um cleaned dictation",
		Model:      "parakeet",
	}
}

type fakeCloud struct {
	err   error
	calls int
}

func (f *fakeCloud) SaveDictation(context.Context, store.DictationInput) error {
	f.calls++
	return f.err
}

func TestSaveDictationModes(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	start := time.Date(2026, 12, 19, 16, 20, 0, 0, time.Local)

	cfg := config.Defaults()
	cfg.History.Mode = "off"
	if out, err := SaveDictation(ctx, st, cfg, testDictation(start), &fakeCloud{}); err != nil || out != OutcomeOff {
		t.Fatalf("off = %q, %v", out, err)
	}
	if rows, err := st.ListDictations(ctx, "", 10); err != nil || len(rows) != 0 {
		t.Fatalf("off saved rows: %v, %v", rows, err)
	}

	cfg.History.Mode = "local"
	if out, err := SaveDictation(ctx, st, cfg, testDictation(start), &fakeCloud{}); err != nil || out != OutcomeLocal {
		t.Fatalf("local = %q, %v", out, err)
	}
	rows, err := st.ListDictations(ctx, "", 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows = %v, %v", rows, err)
	}
	if rows[0].Text != "Cleaned dictation." || rows[0].RawText != "um cleaned dictation" || rows[0].SyncState != store.SyncNone {
		t.Fatalf("row = %+v", rows[0])
	}

	cloud := &fakeCloud{}
	cfg.History.Mode = "cloud"
	if out, err := SaveDictation(ctx, st, cfg, testDictation(start.Add(time.Minute)), cloud); err != nil || out != OutcomeCloud {
		t.Fatalf("cloud success = %q, %v", out, err)
	}
	if cloud.calls != 1 {
		t.Fatalf("cloud calls = %d", cloud.calls)
	}
	rows, _ = st.ListDictations(ctx, "", 10)
	if len(rows) != 1 {
		t.Fatalf("cloud success wrote local row: %+v", rows)
	}

	cloud = &fakeCloud{err: ErrCloudNotConfigured}
	if out, err := SaveDictation(ctx, st, cfg, testDictation(start.Add(2*time.Minute)), cloud); err != nil || out != OutcomeLocalFallback {
		t.Fatalf("cloud fallback = %q, %v", out, err)
	}
	rows, _ = st.ListDictations(ctx, "", 10)
	if len(rows) != 2 || rows[0].SyncState != store.SyncPending {
		t.Fatalf("fallback rows = %+v", rows)
	}
}

func TestDefaultTitle(t *testing.T) {
	at := time.Date(2026, 12, 19, 16, 20, 0, 0, time.Local)
	if got := DefaultTitle(at); got != "Dictation 2026-12-19 16:20" {
		t.Fatalf("title = %q", got)
	}
}

func TestDictationBindingsListDetailSearchDelete(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	base := time.Date(2026, 12, 19, 12, 0, 0, 0, time.Local)
	in1 := testDictation(base)
	in1.Text = "Send the alpha report"
	in1.RawText = "um send the alpha report"
	in2 := testDictation(base.Add(time.Hour))
	in2.Text = "Call beta tomorrow"
	in2.RawText = "call beta tomorrow"
	in2.SyncState = store.SyncPending
	for _, in := range []store.DictationInput{in1, in2} {
		if _, err := st.SaveDictation(ctx, in); err != nil {
			t.Fatal(err)
		}
	}

	meeting, err := st.CreateSession(ctx, store.Session{Kind: store.KindMeeting, Title: "Standup"})
	if err != nil {
		t.Fatal(err)
	}

	list, err := ListDictations(ctx, st, "", 10)
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if list[0].Text != "Call beta tomorrow" || list[0].SyncState != store.SyncPending {
		t.Fatalf("newest first = %+v", list[0])
	}
	search, err := ListDictations(ctx, st, "ALPHA", 10)
	if err != nil || len(search) != 1 || search[0].Text != "Send the alpha report" {
		t.Fatalf("search cleaned = %+v, %v", search, err)
	}
	search, err = ListDictations(ctx, st, "um send", 10)
	if err != nil || len(search) != 1 {
		t.Fatalf("search raw = %+v, %v", search, err)
	}
	search, err = ListDictations(ctx, st, "Call", 1)
	if err != nil || len(search) != 1 || search[0].Text != "Call beta tomorrow" {
		t.Fatalf("limit = %+v, %v", search, err)
	}

	detail, err := GetDictation(ctx, st, list[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Kind != store.KindDictation || len(detail.Segments) != 1 ||
		detail.Segments[0].Channel != store.ChannelMe || detail.Segments[0].RawText != "call beta tomorrow" {
		t.Fatalf("detail = %+v", detail)
	}
	if _, err := GetDictation(ctx, st, meeting.ID); !errors.Is(err, ErrNotDictation) {
		t.Fatalf("get meeting = %v, want ErrNotDictation", err)
	}
	if _, err := GetDictation(ctx, st, ""); err == nil {
		t.Fatal("want empty id error")
	}
	if err := DeleteDictation(ctx, st, meeting.ID); !errors.Is(err, ErrNotDictation) {
		t.Fatalf("delete meeting = %v, want ErrNotDictation", err)
	}
	if _, err := st.GetSession(ctx, meeting.ID); err != nil {
		t.Fatalf("meeting should remain: %v", err)
	}
	if err := DeleteDictation(ctx, st, detail.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := GetDictation(ctx, st, detail.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("deleted get = %v, want ErrNotFound", err)
	}
	if list, _ := ListDictations(ctx, st, "", 10); len(list) != 1 {
		t.Fatalf("after delete = %+v", list)
	}
}
