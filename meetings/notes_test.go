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
	out, err := CleanSegments(context.Background(), complete, segs, "professional")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotSystem, "meeting transcript") || !strings.Contains(gotUser, "0| um hello world") {
		t.Fatalf("prompts = %q / %q", gotSystem, gotUser)
	}
	for _, want := range []string{"professional", "Never use em dashes", "U+2014"} {
		if !strings.Contains(gotSystem, want) {
			t.Fatalf("professional prompt missing %q: %q", want, gotSystem)
		}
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
	if _, err := CleanSegments(context.Background(), complete, segs, "professional"); err == nil {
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
	if strings.Contains(strings.ToLower(notes), "action items") || strings.Contains(strings.ToLower(notes), "none") {
		t.Fatalf("empty action items section kept: %q", notes)
	}
	if _, err := Notes(context.Background(), complete, store.SessionDetail{}); err == nil {
		t.Fatal("want no transcript error")
	}
}

func TestCleanSegmentsStylePrompts(t *testing.T) {
	var got string
	complete := func(_ context.Context, system, _ string) (string, error) {
		got = system
		return "0| Hello.\n", nil
	}
	segs := []store.Segment{{Text: "hello"}}
	if _, err := CleanSegments(context.Background(), complete, segs, "natural"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"lightly clean up", "Keep the speaker's wording", "Never use em dashes"} {
		if !strings.Contains(got, want) {
			t.Fatalf("natural prompt missing %q: %q", want, got)
		}
	}
	if _, err := CleanSegments(context.Background(), complete, segs, "professional"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"professional written text", "Never use em dashes"} {
		if !strings.Contains(got, want) {
			t.Fatalf("professional prompt missing %q: %q", want, got)
		}
	}
	if _, err := CleanSegments(context.Background(), complete, segs, "super_casual"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"very casual", "lowercase for sentence starts", "Never use em dashes"} {
		if !strings.Contains(got, want) {
			t.Fatalf("super casual prompt missing %q: %q", want, got)
		}
	}
}

func TestTrimEmptyNoteSections(t *testing.T) {
	in := `**Summary**
Testing went well.

**Key points**
- One point.

**Action items**
- None.
`
	got := trimEmptyNoteSections(in)
	if !strings.Contains(got, "Testing went well.") || !strings.Contains(got, "One point.") {
		t.Fatalf("kept content removed: %q", got)
	}
	if strings.Contains(strings.ToLower(got), "action items") || strings.Contains(strings.ToLower(got), "none") {
		t.Fatalf("empty action section kept: %q", got)
	}
	keep := "**Summary**\nShip it.\n\n**Action items**\n- Alice sends the report Friday.\n"
	if got := trimEmptyNoteSections(keep); !strings.Contains(got, "Alice sends") {
		t.Fatalf("real action item removed: %q", got)
	}
	plain := "Just a summary without headings."
	if got := trimEmptyNoteSections(plain); got != plain {
		t.Fatalf("plain output changed: %q", got)
	}
}
