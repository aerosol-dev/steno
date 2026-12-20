package meetings

import (
	"strings"
	"testing"
	"time"

	"steno/store"
)

func sampleExportDetail() store.SessionDetail {
	started := time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local)
	return store.SessionDetail{
		Session: store.Session{
			ID:         "m1",
			Kind:       store.KindMeeting,
			Title:      "Weekly sync / planning",
			StartedAt:  started,
			DurationMS: 125000,
			Status:     store.StatusCompleted,
			Notes:      "**Summary**\nShip the export.",
		},
		Segments: []store.Segment{
			{ID: 2, Channel: store.ChannelOther, T0MS: 65000, T1MS: 70000, Text: "Other line"},
			{ID: 1, Channel: store.ChannelMe, T0MS: 5000, T1MS: 9000, Text: "Me line"},
			{ID: 3, Channel: store.ChannelMe, T0MS: 65000, T1MS: 66000, Text: "Me same time"},
		},
		Summaries: []store.Summary{
			{ID: 2, CreatedAt: started.Add(2 * time.Minute), RangeStartMS: 60000, RangeEndMS: 120000, Text: "Later summary"},
			{ID: 1, CreatedAt: started.Add(time.Minute), RangeStartMS: 0, RangeEndMS: 60000, Text: "First summary"},
		},
	}
}

func TestExportMarkdownIncludesAllSectionsAndOrder(t *testing.T) {
	out := ExportMarkdown(sampleExportDetail())
	for _, want := range []string{
		"# Weekly sync / planning",
		"- Duration: 2m 5s",
		"## Notes",
		"Ship the export.",
		"## Summaries",
		"Summary 1 (00:00 to 01:00)",
		"First summary",
		"Summary 2 (01:00 to 02:00)",
		"Later summary",
		"## Transcript",
		"- **[00:05] Me:** Me line",
		"- **[01:05] Me:** Me same time",
		"- **[01:05] Other:** Other line",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("markdown missing %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "Me line") > strings.Index(out, "Other line") {
		t.Fatalf("transcript out of chronological order:\n%s", out)
	}
	if strings.Contains(out, "\u2014") {
		t.Fatalf("export contains an em dash:\n%s", out)
	}
}

func TestExportTextIncludesTranscriptOnly(t *testing.T) {
	out := ExportText(sampleExportDetail())
	for _, want := range []string{
		"Weekly sync / planning",
		"Transcript",
		"[00:05] Me: Me line",
		"[01:05] Me: Me same time",
		"[01:05] Other: Other line",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("text export missing %q:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"## ", "First summary", "Ship the export."} {
		if strings.Contains(out, unwanted) {
			t.Fatalf("text export unexpectedly contains %q:\n%s", unwanted, out)
		}
	}
}

func TestExportEmptyFailedAndRetryableMeetings(t *testing.T) {
	empty := store.SessionDetail{Session: store.Session{Title: "Empty", Status: store.StatusCompleted}}
	if got := ExportMarkdown(empty); !strings.Contains(got, "No speech detected.") || strings.Contains(got, "## Notes") || strings.Contains(got, "## Summaries") {
		t.Fatalf("empty markdown = %q", got)
	}
	if got := ExportText(empty); !strings.Contains(got, "No speech detected.") {
		t.Fatalf("empty text = %q", got)
	}
	failed := store.SessionDetail{Session: store.Session{Title: "Failed", Status: store.StatusFailed, AudioMic: "/tmp/mic.wav"}}
	if got := ExportMarkdown(failed); !strings.Contains(got, "Audio is saved for retry.") {
		t.Fatalf("failed markdown = %q", got)
	}
	recording := store.SessionDetail{Session: store.Session{Title: "Recording", Status: store.StatusRecording}}
	if got := ExportText(recording); !strings.Contains(got, "still recording") {
		t.Fatalf("recording text = %q", got)
	}
}

func TestExportFilenameAndFormat(t *testing.T) {
	d := store.SessionDetail{Session: store.Session{Title: `  Weekly: sync / planning?  `}}
	if got := ExportFilename(d, ExportFormatMarkdown); got != "Weekly- sync - planning.md" || strings.ContainsAny(got, `/\:?*"<>|`) {
		t.Fatalf("unsafe markdown filename = %q", got)
	}
	if got := ExportFilename(store.SessionDetail{}, ExportFormatText); got != "meeting.txt" {
		t.Fatalf("empty filename = %q", got)
	}
	if f, err := NormalizeExportFormat("MD"); err != nil || f != ExportFormatMarkdown {
		t.Fatalf("MD format = %q err=%v", f, err)
	}
	if f, err := NormalizeExportFormat("plaintext"); err != nil || f != ExportFormatText {
		t.Fatalf("plaintext format = %q err=%v", f, err)
	}
	if _, err := NormalizeExportFormat("pdf"); err == nil {
		t.Fatal("want unsupported format error")
	}
}
