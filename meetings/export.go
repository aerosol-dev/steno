package meetings

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"steno/store"
)

const (
	ExportFormatMarkdown = "markdown"
	ExportFormatText     = "text"
)

// NormalizeExportFormat accepts a few common aliases and returns the
// canonical export format.
func NormalizeExportFormat(format string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "markdown", "md":
		return ExportFormatMarkdown, nil
	case "text", "txt", "plain", "plaintext":
		return ExportFormatText, nil
	default:
		return "", fmt.Errorf("export: unsupported format %q (want markdown or text)", format)
	}
}

// ExportMarkdown renders a saved meeting as Markdown: title, metadata,
// optional final notes, optional saved summaries, and the timestamped
// channel-labelled transcript. It uses the stored cleaned segment text.
func ExportMarkdown(detail store.SessionDetail) string {
	var b strings.Builder
	title := strings.TrimSpace(detail.Title)
	if title == "" {
		title = "Meeting"
	}
	fmt.Fprintf(&b, "# %s\n\n", singleLine(title))
	fmt.Fprintf(&b, "- Started: %s\n", exportStarted(detail))
	fmt.Fprintf(&b, "- Duration: %s\n", exportDuration(detail.DurationMS))
	fmt.Fprintf(&b, "- Status: %s\n", exportStatus(detail.Status))

	notes := strings.TrimSpace(detail.Notes)
	if notes != "" {
		fmt.Fprintf(&b, "\n## Notes\n\n%s\n", notes)
	}
	summaries := exportSummaries(detail.Summaries)
	if len(summaries) > 0 {
		b.WriteString("\n## Summaries\n")
		for i, sum := range summaries {
			fmt.Fprintf(&b, "\n### Summary %d (%s to %s)\n\n%s\n",
				i+1, formatStamp(sum.RangeStartMS), formatStamp(sum.RangeEndMS), strings.TrimSpace(sum.Text))
		}
	}

	b.WriteString("\n## Transcript\n\n")
	segments := exportSegments(detail.Segments)
	if len(segments) == 0 {
		b.WriteString(transcriptPlaceholder(detail))
		b.WriteString("\n")
		return b.String()
	}
	for _, seg := range segments {
		fmt.Fprintf(&b, "- **[%s] %s:** %s\n", formatStamp(seg.T0MS), channelLabel(seg.Channel), singleLine(seg.Text))
	}
	return b.String()
}

// ExportText renders the plain-text export: title, metadata and the
// timestamped channel-labelled transcript. Notes and summaries stay in the
// Markdown export; the transcript uses the stored cleaned segment text.
func ExportText(detail store.SessionDetail) string {
	var b strings.Builder
	title := strings.TrimSpace(detail.Title)
	if title == "" {
		title = "Meeting"
	}
	fmt.Fprintf(&b, "%s\n\n", singleLine(title))
	fmt.Fprintf(&b, "Started: %s\n", exportStarted(detail))
	fmt.Fprintf(&b, "Duration: %s\n", exportDuration(detail.DurationMS))
	fmt.Fprintf(&b, "Status: %s\n", exportStatus(detail.Status))
	b.WriteString("\nTranscript\n\n")
	segments := exportSegments(detail.Segments)
	if len(segments) == 0 {
		b.WriteString(transcriptPlaceholder(detail))
		b.WriteString("\n")
		return b.String()
	}
	for _, seg := range segments {
		fmt.Fprintf(&b, "[%s] %s: %s\n", formatStamp(seg.T0MS), channelLabel(seg.Channel), singleLine(seg.Text))
	}
	return b.String()
}

// ExportFilename returns a safe default filename for the native save
// dialog: sanitized meeting title plus .md or .txt.
func ExportFilename(detail store.SessionDetail, format string) string {
	ext := ".txt"
	if format == ExportFormatMarkdown {
		ext = ".md"
	}
	title := strings.TrimSpace(detail.Title)
	if title == "" {
		title = "meeting"
	}
	var b strings.Builder
	lastSpace := false
	for _, r := range title {
		switch {
		case r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' || unicode.IsControl(r):
			b.WriteRune('-')
			lastSpace = false
		case unicode.IsSpace(r):
			if !lastSpace {
				b.WriteRune(' ')
				lastSpace = true
			}
		default:
			b.WriteRune(r)
			lastSpace = false
		}
	}
	name := strings.Trim(b.String(), " .-")
	runes := []rune(name)
	if len(runes) > 80 {
		name = strings.Trim(string(runes[:80]), " .-")
	}
	if name == "" {
		name = "meeting"
	}
	return name + ext
}

func exportSegments(segs []store.Segment) []store.Segment {
	out := make([]store.Segment, 0, len(segs))
	for _, seg := range segs {
		if strings.TrimSpace(seg.Text) == "" {
			continue
		}
		out = append(out, seg)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].T0MS != out[j].T0MS {
			return out[i].T0MS < out[j].T0MS
		}
		if out[i].T1MS != out[j].T1MS {
			return out[i].T1MS < out[j].T1MS
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func exportSummaries(sums []store.Summary) []store.Summary {
	out := make([]store.Summary, 0, len(sums))
	for _, sum := range sums {
		if strings.TrimSpace(sum.Text) == "" {
			continue
		}
		out = append(out, sum)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		if out[i].RangeStartMS != out[j].RangeStartMS {
			return out[i].RangeStartMS < out[j].RangeStartMS
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func exportStarted(detail store.SessionDetail) string {
	if detail.StartedAt.IsZero() {
		return "unknown"
	}
	return detail.StartedAt.Format("2006-01-02 15:04")
}

func exportDuration(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	sec := ms / 1000
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	if h > 0 {
		return fmt.Sprintf("%dh %dm", h, m)
	}
	if m > 0 {
		return fmt.Sprintf("%dm %ds", m, s)
	}
	return fmt.Sprintf("%ds", s)
}

func exportStatus(status store.Status) string {
	switch status {
	case store.StatusCompleted:
		return "completed"
	case store.StatusFailed:
		return "failed"
	case store.StatusRecording:
		return "recording"
	default:
		return string(status)
	}
}

func transcriptPlaceholder(detail store.SessionDetail) string {
	switch detail.Status {
	case store.StatusFailed:
		if strings.TrimSpace(detail.AudioMic) != "" || strings.TrimSpace(detail.AudioSystem) != "" {
			return "Transcription failed. Audio is saved for retry."
		}
		return "Transcription failed."
	case store.StatusRecording:
		return "Meeting is still recording."
	case store.StatusCompleted:
		return "No speech detected."
	default:
		return "No transcript available."
	}
}

func channelLabel(ch store.Channel) string {
	if ch == store.ChannelOther {
		return "Other"
	}
	return "Me"
}

func singleLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
