package meetings

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"steno/store"
)

// CompleteFunc is a chat-completions call with separate system and user
// prompts. The dashboard wires this to llm.Complete using the configured
// shared LLM profile.
type CompleteFunc func(ctx context.Context, systemPrompt, userPrompt string) (string, error)

const meetingCleanupPrompt = `You clean up a raw meeting transcript.

The input has one line per transcript segment in the form "index| text".
Rules:
- Remove filler words and verbal tics (um, uh, hmm, er, like/you know when filler), repeated/stuttered words, and false starts.
- Fix punctuation, capitalization and obvious homophone/mis-transcription mistakes using context.
- Never invent details, summarize, or answer questions.
- Keep exactly the same number of lines in the same order with the same "index| " prefixes.
- Output only those clean lines, no commentary and no markdown fences.`

const meetingNotesPrompt = `You write concise meeting notes from a raw transcript with channel labels (Me = local microphone, Other = system audio / other participants) and timestamps.

Include:
- Summary (brief)
- Key points
- Action items (only if clearly present)

Do not invent names, decisions, dates or tasks. Keep it short and readable. Do not include the raw transcript or any preamble.`

// CleanSegments runs the optional meeting transcript cleanup prompt over
// all segments in order. Raw text is preserved in RawText; on any parse or
// prompt failure the caller keeps the raw transcript untouched.
func CleanSegments(ctx context.Context, complete CompleteFunc, segs []store.Segment) ([]store.Segment, error) {
	if complete == nil {
		return nil, errors.New("meetings: nil LLM completer")
	}
	if len(segs) == 0 {
		return append([]store.Segment(nil), segs...), nil
	}
	var b strings.Builder
	for i, seg := range segs {
		text := strings.Join(strings.Fields(seg.Text), " ")
		fmt.Fprintf(&b, "%d| %s\n", i, text)
	}
	out, err := complete(ctx, meetingCleanupPrompt, b.String())
	if err != nil {
		return nil, err
	}
	values, err := parseNumberedLines(out, len(segs))
	if err != nil {
		return nil, err
	}
	result := append([]store.Segment(nil), segs...)
	for i := range result {
		raw := result[i].RawText
		if strings.TrimSpace(raw) == "" {
			raw = result[i].Text
		}
		cleaned := values[i]
		if strings.TrimSpace(cleaned) == "" {
			cleaned = result[i].Text
		}
		result[i].Text = cleaned
		result[i].RawText = raw
	}
	return result, nil
}

func parseNumberedLines(out string, n int) ([]string, error) {
	values := make([]string, n)
	seen := make([]bool, n)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "```") {
			continue
		}
		idxPart, textPart, ok := strings.Cut(line, "|")
		if !ok {
			continue
		}
		idxStr := strings.Trim(strings.TrimSpace(idxPart), "[]")
		idxStr = strings.TrimSpace(strings.TrimLeft(idxStr, "-* "))
		idx, err := strconv.Atoi(idxStr)
		if err != nil || idx < 0 || idx >= n {
			continue
		}
		if seen[idx] {
			return nil, fmt.Errorf("meetings: LLM cleanup repeated line %d", idx)
		}
		values[idx] = strings.TrimSpace(textPart)
		seen[idx] = true
	}
	for i := 0; i < n; i++ {
		if !seen[i] {
			return nil, fmt.Errorf("meetings: LLM cleanup missing line %d", i)
		}
	}
	return values, nil
}

// Notes generates meeting notes from the stored transcript. It returns an
// error for empty transcripts or empty/failed LLM responses; the stored
// transcript is never modified.
func Notes(ctx context.Context, complete CompleteFunc, detail store.SessionDetail) (string, error) {
	if complete == nil {
		return "", errors.New("meetings: nil LLM completer")
	}
	if len(detail.Segments) == 0 {
		return "", errors.New("meetings: no transcript for notes")
	}
	var b strings.Builder
	for _, seg := range detail.Segments {
		label := "Me"
		if seg.Channel == store.ChannelOther {
			label = "Other"
		}
		text := strings.Join(strings.Fields(seg.Text), " ")
		if text == "" {
			continue
		}
		fmt.Fprintf(&b, "[%s] %s: %s\n", formatStamp(seg.T0MS), label, text)
	}
	if strings.TrimSpace(b.String()) == "" {
		return "", errors.New("meetings: no transcript text for notes")
	}
	out, err := complete(ctx, meetingNotesPrompt, b.String())
	if err != nil {
		return "", err
	}
	out = strings.TrimSpace(out)
	if out == "" {
		return "", errors.New("meetings: LLM returned empty notes")
	}
	return out, nil
}

func formatStamp(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	total := int(ms / 1000)
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}
