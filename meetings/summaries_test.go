package meetings

import (
	"context"
	"strings"
	"testing"
)

func TestSelectSummaryWindow(t *testing.T) {
	segs := []LiveSegment{
		{Channel: ChannelMe, T0Ms: 0, T1Ms: 10000, Text: "first"},
		{Channel: ChannelOther, T0Ms: 10000, T1Ms: 20000, Text: "second"},
		{Channel: ChannelMe, T0Ms: 20000, T1Ms: 30000, Text: "third"},
	}
	all, start, end := SelectSummaryWindow(segs, true, 20000)
	if len(all) != 3 || start != 0 || end != 30000 {
		t.Fatalf("from start = %+v start=%d end=%d", all, start, end)
	}
	next, start, end := SelectSummaryWindow(segs, false, 20000)
	if len(next) != 1 || next[0].Text != "third" || start != 20000 || end != 30000 {
		t.Fatalf("since last = %+v start=%d end=%d", next, start, end)
	}
	// First since-last summary behaves like from start.
	first, start, end := SelectSummaryWindow(segs, false, 0)
	if len(first) != 3 || start != 0 || end != 30000 {
		t.Fatalf("first delta = %+v start=%d end=%d", first, start, end)
	}
	// No new segments after the checkpoint.
	empty, _, _ := SelectSummaryWindow(segs, false, 30000)
	if len(empty) != 0 {
		t.Fatalf("expected no new segments, got %+v", empty)
	}
	// Empty text segments ignored.
	ignored, _, _ := SelectSummaryWindow([]LiveSegment{{T1Ms: 1000, Text: "  "}}, true, 0)
	if len(ignored) != 0 {
		t.Fatalf("whitespace segment included: %+v", ignored)
	}
}

func TestLiveSummaryPromptAndLabels(t *testing.T) {
	var gotSystem, gotUser string
	complete := func(_ context.Context, system, user string) (string, error) {
		gotSystem, gotUser = system, user
		return "**Summary**\nPart one.\n\n**Action items**\n- None.", nil
	}
	segs := []LiveSegment{
		{Channel: ChannelOther, T0Ms: 61000, T1Ms: 62000, Text: "Sounds good."},
		{Channel: ChannelMe, T0Ms: 0, T1Ms: 1000, Text: "Let's  ship it."},
	}
	out, err := LiveSummary(context.Background(), complete, segs)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotSystem, "interim summary") || !strings.Contains(gotSystem, "not final meeting notes") || !strings.Contains(gotSystem, "omit any section") && !strings.Contains(gotSystem, "Omit any section") {
		t.Fatalf("system prompt = %q", gotSystem)
	}
	if !strings.Contains(gotSystem, "Never use em dashes") {
		t.Fatalf("system prompt missing em dash rule: %q", gotSystem)
		t.Fatalf("system prompt = %q", gotSystem)
	}
	if !strings.Contains(gotUser, "[00:00] Me: Let's ship it.") || !strings.Contains(gotUser, "[01:01] Other: Sounds good.") {
		t.Fatalf("user prompt = %q", gotUser)
	}
	if !strings.Contains(gotUser, "Let's ship") || strings.Index(gotUser, "Let's ship") > strings.Index(gotUser, "Sounds good") {
		t.Fatalf("segments not time ordered: %q", gotUser)
	}
	if out != "**Summary**\nPart one." {
		t.Fatalf("out = %q", out)
	}
	if _, err := LiveSummary(context.Background(), nil, segs); err == nil {
		t.Fatal("want nil completer error")
	}
	if _, err := LiveSummary(context.Background(), complete, []LiveSegment{{T1Ms: 1, Text: " "}}); err == nil {
		t.Fatal("want empty transcript error")
	}
}
