package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"steno/store"
)

func TestMeetingExportPayloadUsesStoredCleanedData(t *testing.T) {
	a, st, _ := setupMeetingFailureEnv(t)
	ctx := context.Background()
	sess, err := st.CreateSession(ctx, store.Session{Title: "Export test", Kind: store.KindMeeting})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.EndSession(ctx, sess.ID, 75000, store.StatusCompleted); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendSegment(ctx, store.Segment{
		SessionID: sess.ID, Channel: store.ChannelMe, T0MS: 1000, T1MS: 3000,
		Text: "Cleaned transcript line", RawText: "raw filler line", Model: "parakeet",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendSegment(ctx, store.Segment{
		SessionID: sess.ID, Channel: store.ChannelOther, T0MS: 4000, T1MS: 6000,
		Text: "Other speaker line", RawText: "uh other speaker line", Model: "parakeet",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSessionNotes(ctx, sess.ID, "Final stored notes"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendSummary(ctx, store.Summary{
		SessionID: sess.ID, CreatedAt: time.Now(), RangeStartMS: 0, RangeEndMS: 6000, Text: "Saved summary",
	}); err != nil {
		t.Fatal(err)
	}

	md, name, ext, err := a.meetingExportPayload(sess.ID, "markdown")
	if err != nil {
		t.Fatal(err)
	}
	if name != "Export test.md" || ext != ".md" {
		t.Fatalf("filename = %q ext = %q", name, ext)
	}
	for _, want := range []string{"Final stored notes", "Saved summary", "**[00:01] Me:** Cleaned transcript line", "**[00:04] Other:** Other speaker line"} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown missing %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, "raw filler") || strings.Contains(md, "uh other") {
		t.Fatalf("markdown used raw text:\n%s", md)
	}

	txt, name, ext, err := a.meetingExportPayload(sess.ID, "text")
	if err != nil {
		t.Fatal(err)
	}
	if name != "Export test.txt" || ext != ".txt" {
		t.Fatalf("text filename = %q ext = %q", name, ext)
	}
	if !strings.Contains(txt, "[00:01] Me: Cleaned transcript line") || !strings.Contains(txt, "[00:04] Other: Other speaker line") {
		t.Fatalf("text transcript missing:\n%s", txt)
	}
	if strings.Contains(txt, "Final stored notes") || strings.Contains(txt, "Saved summary") {
		t.Fatalf("plain text export should be transcript only:\n%s", txt)
	}
}

func TestMeetingExportPayloadRejectsBadInput(t *testing.T) {
	a, st, _ := setupMeetingFailureEnv(t)
	ctx := context.Background()
	dict, err := st.CreateSession(ctx, store.Session{Title: "Dictation", Kind: store.KindDictation})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := a.meetingExportPayload("", "markdown"); err == nil {
		t.Fatal("empty id accepted")
	}
	if _, _, _, err := a.meetingExportPayload("missing", "markdown"); err == nil {
		t.Fatal("missing meeting accepted")
	}
	if _, _, _, err := a.meetingExportPayload(dict.ID, "markdown"); err == nil {
		t.Fatal("dictation exported as meeting")
	}
	if _, _, _, err := a.meetingExportPayload(dict.ID, "pdf"); err == nil {
		t.Fatal("bad format accepted")
	}
}
