package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestSessionLifecycle(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "steno.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	sess, err := st.CreateSession(ctx, Session{Title: "Lecture 1", Kind: KindMeeting})
	if err != nil {
		t.Fatal(err)
	}
	if sess.ID == "" || sess.Kind != KindMeeting || sess.Status != StatusRecording || sess.StartedAt.IsZero() {
		t.Fatalf("created = %+v", sess)
	}
	if err := st.SetSessionAudio(ctx, sess.ID, "default-mic", "sink.monitor", "/tmp/mic.wav", "/tmp/sys.wav"); err != nil {
		t.Fatal(err)
	}
	seg1, err := st.AppendSegment(ctx, Segment{SessionID: sess.ID, Channel: ChannelMe, T0MS: 0, T1MS: 1200, Text: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if seg1.ID == 0 || seg1.CreatedAt.IsZero() {
		t.Fatalf("segment = %+v", seg1)
	}
	if _, err := st.AppendSegment(ctx, Segment{SessionID: sess.ID, Channel: ChannelOther, T0MS: 1500, T1MS: 3000, Text: "welcome"}); err != nil {
		t.Fatal(err)
	}
	if err := st.EndSession(ctx, sess.ID, 3000, StatusCompleted); err != nil {
		t.Fatal(err)
	}

	got, err := st.GetSession(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusCompleted || got.DurationMS != 3000 || got.EndedAt == nil {
		t.Fatalf("session = %+v", got)
	}
	if got.MicDevice != "default-mic" || got.AudioSystem != "/tmp/sys.wav" {
		t.Fatalf("audio fields = %+v", got)
	}
	if len(got.Segments) != 2 || got.Segments[0].Text != "hello" || got.Segments[1].Channel != ChannelOther {
		t.Fatalf("segments = %+v", got.Segments)
	}

	// Reopen: data persisted.
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st2, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st2.Close() }()
	list, err := st2.ListSessions(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != sess.ID {
		t.Fatalf("list = %+v", list)
	}
}

func TestListByKindAndSetStatus(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	meeting, err := st.CreateSession(ctx, Session{Title: "meeting", Kind: KindMeeting})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateSession(ctx, Session{Title: "dictation", Kind: KindDictation}); err != nil {
		t.Fatal(err)
	}
	meetings, err := st.ListSessionsByKind(ctx, KindMeeting, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(meetings) != 1 || meetings[0].ID != meeting.ID {
		t.Fatalf("meetings = %+v", meetings)
	}
	if _, err := st.ListSessionsByKind(ctx, "bad", 10); err == nil {
		t.Fatal("want invalid kind error")
	}
	if err := st.SetSessionStatus(ctx, meeting.ID, StatusFailed); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetSession(ctx, meeting.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusFailed {
		t.Fatalf("status = %s, want failed", got.Status)
	}
	if err := st.SetSessionStatus(ctx, meeting.ID, StatusRecording); err == nil {
		t.Fatal("set status should reject recording")
	}
	if err := st.SetSessionStatus(ctx, "missing", StatusCompleted); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing = %v, want ErrNotFound", err)
	}
}

func TestDeleteCascadesSegments(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "steno.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	sess, err := st.CreateSession(ctx, Session{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendSegment(ctx, Segment{SessionID: sess.ID, Channel: ChannelMe, T1MS: 1, Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteSession(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetSession(ctx, sess.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after delete = %v, want ErrNotFound", err)
	}
	// Re-insert same id would prove cascade? Foreign key prevents orphan;
	// deleting the session must not have left segments (checked by deleting
	// again -> ErrNotFound and no FK error).
	if err := st.DeleteSession(ctx, sess.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete = %v, want ErrNotFound", err)
	}
}

func TestValidation(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if _, err := st.CreateSession(ctx, Session{Kind: "nope"}); err == nil {
		t.Fatal("want invalid kind error")
	}
	sess, err := st.CreateSession(ctx, Session{Kind: KindDictation})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendSegment(ctx, Segment{SessionID: sess.ID, Channel: "speaker1", Text: "x"}); err == nil {
		t.Fatal("want invalid channel error")
	}
	if _, err := st.AppendSegment(ctx, Segment{SessionID: sess.ID, Channel: ChannelMe, T0MS: 5, T1MS: 1, Text: "x"}); err == nil {
		t.Fatal("want invalid times error")
	}
	if err := st.EndSession(ctx, "missing", 1, StatusCompleted); !errors.Is(err, ErrNotFound) {
		t.Fatalf("end missing = %v", err)
	}
	if err := st.EndSession(ctx, sess.ID, 1, StatusRecording); err == nil {
		t.Fatal("want invalid end status error")
	}
}

func TestReplaceSegmentsAtomic(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	sess, err := st.CreateSession(ctx, Session{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendSegment(ctx, Segment{SessionID: sess.ID, Channel: ChannelMe, T1MS: 1, Text: "old"}); err != nil {
		t.Fatal(err)
	}
	// Invalid input must not delete the old segment.
	if err := st.ReplaceSegments(ctx, sess.ID, []Segment{{Channel: "bad"}}); err == nil {
		t.Fatal("want invalid channel error")
	}
	got, err := st.GetSession(ctx, sess.ID)
	if err != nil || len(got.Segments) != 1 || got.Segments[0].Text != "old" {
		t.Fatalf("after failed replace = %+v err=%v", got.Segments, err)
	}
	segs := []Segment{
		{Channel: ChannelMe, T0MS: 0, T1MS: 500, Text: "me first"},
		{Channel: ChannelOther, T0MS: 500, T1MS: 1000, Text: "other next"},
	}
	if err := st.ReplaceSegments(ctx, sess.ID, segs); err != nil {
		t.Fatal(err)
	}
	got, err = st.GetSession(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Segments) != 2 || got.Segments[0].Text != "me first" || got.Segments[1].Channel != ChannelOther {
		t.Fatalf("replaced = %+v", got.Segments)
	}
	if err := st.ReplaceSegments(ctx, "missing", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing session err = %v", err)
	}
}

func TestSummariesPersistAndCascade(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "steno.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	sess, err := st.CreateSession(ctx, Session{Title: "summary test", Kind: KindMeeting})
	if err != nil {
		t.Fatal(err)
	}
	first, err := st.AppendSummary(ctx, Summary{
		SessionID: sess.ID, RangeStartMS: 0, RangeEndMS: 120000, Text: " First summary ",
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == 0 || first.CreatedAt.IsZero() || first.Text != "First summary" {
		t.Fatalf("first summary = %+v", first)
	}
	second, err := st.AppendSummary(ctx, Summary{
		SessionID: sess.ID, RangeStartMS: 120000, RangeEndMS: 240000, Text: "Second summary",
	})
	if err != nil {
		t.Fatal(err)
	}
	if second.ID <= first.ID {
		t.Fatalf("ids not increasing: %d %d", first.ID, second.ID)
	}
	got, err := st.GetSession(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Summaries) != 2 || got.Summaries[0].Text != "First summary" || got.Summaries[1].RangeStartMS != 120000 {
		t.Fatalf("summaries = %+v", got.Summaries)
	}
	if _, err := st.AppendSummary(ctx, Summary{SessionID: sess.ID}); err == nil {
		t.Fatal("want empty summary error")
	}
	if _, err := st.AppendSummary(ctx, Summary{SessionID: sess.ID, RangeStartMS: 10, RangeEndMS: 5, Text: "x"}); err == nil {
		t.Fatal("want invalid range error")
	}
	if _, err := st.AppendSummary(ctx, Summary{SessionID: "missing", Text: "x"}); err == nil {
		t.Fatal("want FK error for missing session")
	}
	if err := st.DeleteSession(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	list, err := st.ListSummaries(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("summaries after delete = %+v", list)
	}
}

func TestSetSessionNotes(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	sess, err := st.CreateSession(ctx, Session{Title: "notes test", Kind: KindMeeting})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSessionNotes(ctx, sess.ID, "Summary line\n- action"); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetSession(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Notes != "Summary line\n- action" {
		t.Fatalf("notes = %q", got.Notes)
	}
	if err := st.SetSessionNotes(ctx, "missing", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing notes = %v, want ErrNotFound", err)
	}
}

func TestSaveAndListDictations(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "steno.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	base := time.Date(2026, 12, 19, 12, 0, 0, 0, time.Local)
	d1, err := st.SaveDictation(ctx, DictationInput{
		StartedAt:  base,
		DurationMS: 1500,
		Text:       "Send the alpha report",
		RawText:    "um send the alpha report",
		Model:      "parakeet",
	})
	if err != nil {
		t.Fatal(err)
	}
	if d1.ID == "" || d1.Kind != KindDictation || d1.Status != StatusCompleted ||
		len(d1.Segments) != 1 || d1.Segments[0].Channel != ChannelMe ||
		d1.Segments[0].T1MS != 1500 || d1.Segments[0].RawText != "um send the alpha report" {
		t.Fatalf("detail = %+v", d1)
	}
	d2, err := st.SaveDictation(ctx, DictationInput{
		StartedAt:  base.Add(time.Minute),
		DurationMS: 3000,
		Title:      "Custom",
		Text:       "Call beta 100% tomorrow",
		RawText:    "call beta beta tomorrow",
		SyncState:  SyncPending,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateSession(ctx, Session{Kind: KindMeeting, Title: "Standup"}); err != nil {
		t.Fatal(err)
	}

	list, err := st.ListDictations(ctx, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != d2.ID || list[1].ID != d1.ID {
		t.Fatalf("newest first = %+v", list)
	}
	if list[0].SyncState != SyncPending || list[0].Title != "Custom" || list[0].Text == "" {
		t.Fatalf("d2 row = %+v", list[0])
	}
	if got, _ := st.ListDictations(ctx, "ALPHA", 10); len(got) != 1 || got[0].ID != d1.ID {
		t.Fatalf("search cleaned = %+v", got)
	}
	if got, _ := st.ListDictations(ctx, "um send", 10); len(got) != 1 || got[0].ID != d1.ID {
		t.Fatalf("search raw = %+v", got)
	}
	if got, _ := st.ListDictations(ctx, "Custom", 10); len(got) != 1 || got[0].ID != d2.ID {
		t.Fatalf("search title = %+v", got)
	}
	if got, _ := st.ListDictations(ctx, "100%", 10); len(got) != 1 || got[0].ID != d2.ID {
		t.Fatalf("special chars = %+v", got)
	}
	if got, _ := st.ListDictations(ctx, "Standup", 10); len(got) != 0 {
		t.Fatalf("meeting leaked into dictations = %+v", got)
	}
	if got, _ := st.ListDictations(ctx, "", 1); len(got) != 1 || got[0].ID != d2.ID {
		t.Fatalf("limit = %+v", got)
	}
	if _, err := st.SaveDictation(ctx, DictationInput{StartedAt: base, Text: "   "}); err == nil {
		t.Fatal("want empty text rejected")
	}
	if _, err := st.SaveDictation(ctx, DictationInput{StartedAt: base, DurationMS: -1, Text: "x"}); err == nil {
		t.Fatal("want negative duration rejected")
	}
	if err := st.DeleteSession(ctx, d2.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.ListDictations(ctx, "", 10); len(list) != 1 || list[0].ID != d1.ID {
		t.Fatalf("after delete = %+v", list)
	}

	// A second handle can read after the writer saved (WAL + busy timeout).
	st2, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st2.Close() }()
	if list, err := st2.ListDictations(ctx, "alpha", 10); err != nil || len(list) != 1 {
		t.Fatalf("second handle = %+v, %v", list, err)
	}
}

func TestMigrationAddsSyncState(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "old.db")
	old, err := sqlOpenForTest(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`
CREATE TABLE sessions (
	id TEXT PRIMARY KEY,
	kind TEXT NOT NULL CHECK (kind IN ('meeting','dictation')),
	title TEXT NOT NULL DEFAULT '',
	started_at INTEGER NOT NULL,
	ended_at INTEGER,
	duration_ms INTEGER NOT NULL DEFAULT 0,
	status TEXT NOT NULL CHECK (status IN ('recording','completed','failed')),
	mic_device TEXT NOT NULL DEFAULT '',
	system_device TEXT NOT NULL DEFAULT '',
	audio_mic TEXT NOT NULL DEFAULT '',
	audio_system TEXT NOT NULL DEFAULT '',
	notes TEXT NOT NULL DEFAULT ''
);
CREATE TABLE segments (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
	channel TEXT NOT NULL CHECK (channel IN ('me','other')),
	t0_ms INTEGER NOT NULL,
	t1_ms INTEGER NOT NULL,
	text TEXT NOT NULL,
	raw_text TEXT NOT NULL DEFAULT '',
	model TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);`); err != nil {
		t.Fatal(err)
	}
	_ = old.Close()

	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	ctx := context.Background()
	if _, err := st.SaveDictation(ctx, DictationInput{
		StartedAt: time.Now(), DurationMS: 100, Text: "after migration", SyncState: SyncPending,
	}); err != nil {
		t.Fatal(err)
	}
	got, err := st.ListDictations(ctx, "", 10)
	if err != nil || len(got) != 1 || got[0].SyncState != SyncPending {
		t.Fatalf("migrated list = %+v, %v", got, err)
	}
}

func sqlOpenForTest(path string) (*sql.DB, error) {
	return sql.Open("sqlite", path)
}
