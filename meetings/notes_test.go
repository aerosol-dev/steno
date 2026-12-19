package meetings

import (
	"context"
	"strings"
	"testing"

	"steno/store"
)

func TestCleanSegmentsPreservesRawAndMapsLines(t *testing.T) {
	var gotSystem, gotUser string
	complete := func(_ context.Context, system, user string) (string, error) {
		gotSystem, gotUser = system, user
		return "0| Hello, world.\n1| Second line.\n", nil
	}
	segs := []store.Segment{
		{Channel: store.ChannelMe, T0MS: 0, T1MS: 1000, Text: "um hello world"},
		{Channel: store.ChannelOther, T0MS: 1000, T1MS: 2000, Text: "uh second line"},
	}
	out, err := CleanSegments(context.Background(), complete, segs)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotSystem, "meeting transcript") || !strings.Contains(gotUser, "0| um hello world") {
		t.Fatalf("prompts = %q / %q", gotSystem, gotUser)
	}
	if out[0].Text != "Hello, world." || out[1].Text != "Second line." {
		t.Fatalf("cleaned = %+v", out)
	}
	if out[0].RawText != "um hello world" || out[1].RawText != "uh second line" {
		t.Fatalf("raw lost = %+v", out)
	}
}

func TestCleanSegmentsRejectsBadShape(t *testing.T) {
	complete := func(_ context.Context, _, _ string) (string, error) {
		return "0| only one line\n", nil
	}
	segs := []store.Segment{{Text: "one"}, {Text: "two"}}
	if _, err := CleanSegments(context.Background(), complete, segs); err == nil {
		t.Fatal("want missing line error")
	}
}

func TestNotesUsesTranscriptLabelsAndTurns(t *testing.T) {
	var gotUser string
	complete := func(_ context.Context, system, user string) (string, error) {
		if !strings.Contains(system, "concise meeting notes") {
			t.Errorf("system prompt = %q", system)
		}
		gotUser = user
		return "Summary: test meeting\nAction items:\n- none", nil
	}
	detail := store.SessionDetail{Segments: []store.Segment{
		{Channel: store.ChannelMe, T0MS: 60000, Text: "Let's ship it."},
		{Channel: store.ChannelOther, T0MS: 61000, Text: "Sounds good."},
	}}
	notes, err := Notes(context.Background(), complete, detail)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotUser, "[01:00] Me: Let's ship it.") || !strings.Contains(gotUser, "[01:01] Other: Sounds good.") {
		t.Fatalf("user prompt = %q", gotUser)
	}
	if !strings.Contains(notes, "Summary:") {
		t.Fatalf("notes = %q", notes)
	}
	if _, err := Notes(context.Background(), complete, store.SessionDetail{}); err == nil {
		t.Fatal("want no transcript error")
	}
}
