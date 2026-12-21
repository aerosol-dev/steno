package meetings

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"steno/store"
)

// CompleteFunc is a chat-completions call with separate system and user
// prompts. The dashboard wires this to llm.Complete using the configured
// shared LLM profile.
type CompleteFunc func(ctx context.Context, systemPrompt, userPrompt string) (string, error)

const meetingCleanupCommonRules = `The input has one line per transcript segment in the form "index| text".
Rules:
- Remove filler words and verbal tics (um, uh, hmm, er, like/you know when filler), repeated or stuttered words, and false starts.
- Fix punctuation, capitalization and obvious homophone or mis-transcription mistakes using context.
- Keep the speaker's meaning, language, names, numbers and technical terms. Never invent details, summarize, or answer questions.
- Keep exactly the same number of lines in the same order with the same "index| " prefixes. If a line has no meaningful content after cleanup, leave the text after "index| " empty.
- Never use em dashes (the U+2014 character). Use commas, colons, parentheses or a plain hyphen instead.
- Output only those clean lines, no commentary and no markdown fences.`

func meetingCleanupPrompt(style string) string {
	switch style {
	case "natural":
		return `You lightly clean up a raw meeting transcript.

` + meetingCleanupCommonRules + `
- Keep the speaker's wording, contractions and informal phrasing. Do not paraphrase or formalize.`
	case "super_casual":
		return `You clean up a raw meeting transcript into very casual, relaxed conversational text.

` + meetingCleanupCommonRules + `
- Use lowercase for sentence starts and most wording. Keep proper nouns, acronyms and the pronoun "I" capitalized when needed for clarity.
- Keep casual contractions and informal phrasing the speaker used. Do not add slang or emojis that were not spoken.`
	default:
		return `You clean up a raw meeting transcript into clear, professional written text.

` + meetingCleanupCommonRules + `
- Polish informal spoken contractions and slang into standard written equivalents when natural (for example "gonna" to "going to"), and smooth minor grammatical slips while preserving the speaker's meaning.`
	}
}

const meetingNotesPrompt = `You write concise meeting notes from a transcript with channel labels (Me = local microphone, Other = system audio / other participants) and timestamps.

Use these bold section labels:
**Summary**
**Key points**
**Action items**

Rules:
- Summary: 1 or 2 sentences.
- Key points: concise bullets for substantive points only.
- Action items: only explicit tasks, commitments or next steps. Include an owner or date only when clearly stated.
- Omit any section that has no content. Never write "None", "N/A", "No action items" or placeholder bullets.
- Do not invent names, decisions, dates or tasks. Do not assign speaker names beyond the Me and Other labels unless explicitly stated.
- Never use em dashes (the U+2014 character). Use commas, colons, parentheses or a plain hyphen instead.
- Keep it short and readable. Do not include the raw transcript, any preamble or markdown fences.`

// noteHeadingRE matches generated section headings in the forms emitted by
// models (bold labels, markdown headings, plain labels with an optional
// inline body). It lets us remove empty placeholder sections after Notes or
// LiveSummary even when a model ignores the prompt.
var noteHeadingRE = regexp.MustCompile(`(?i)^\s{0,3}(?:#{1,6}\s+)?(?:\*\*|__)?(Summary|Key points|Action items)(?:\*\*|__)?\s*(?::|-)?\s*(.*)$`)

// trimEmptyNoteSections removes sections whose body is empty or only a
// placeholder such as "None." or "No action items". It leaves unlabelled
// model output unchanged.
func trimEmptyNoteSections(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	foundHeading := false
	for _, line := range lines {
		if noteHeadingRE.MatchString(line) {
			foundHeading = true
			break
		}
	}
	if !foundHeading {
		return strings.TrimSpace(text)
	}
	var out []string
	for i := 0; i < len(lines); {
		m := noteHeadingRE.FindStringSubmatch(lines[i])
		if m == nil {
			out = append(out, lines[i])
			i++
			continue
		}
		j := i + 1
		for j < len(lines) && !noteHeadingRE.MatchString(lines[j]) {
			j++
		}
		body := strings.TrimSpace(m[2] + "\n" + strings.Join(lines[i+1:j], "\n"))
		if !noteBodyIsPlaceholder(body) {
			out = append(out, lines[i])
			out = append(out, lines[i+1:j]...)
		}
		i = j
	}
	// Collapse blank lines left by removed sections.
	var compact []string
	for _, line := range out {
		if strings.TrimSpace(line) == "" && len(compact) > 0 && strings.TrimSpace(compact[len(compact)-1]) == "" {
			continue
		}
		compact = append(compact, line)
	}
	return strings.TrimSpace(strings.Join(compact, "\n"))
}

func noteBodyIsPlaceholder(body string) bool {
	var parts []string
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimLeft(line, "-*• ")
		line = strings.Trim(line, " *_.,:;()[]")
		if line == "" {
			continue
		}
		parts = append(parts, strings.ToLower(line))
	}
	if len(parts) == 0 {
		return true
	}
	for _, part := range parts {
		switch part {
		case "none", "n/a", "na", "nil", "not applicable", "nothing",
			"no action items", "no action items identified", "no action items found",
			"no key points", "no key points identified", "no key points found",
			"no summary", "not mentioned", "not discussed":
			continue
		default:
			return false
		}
	}
	return true
}

// CleanSegments runs the optional meeting transcript cleanup prompt over
// all segments in order. Raw text is preserved in RawText; on any parse or
// prompt failure the caller keeps the raw transcript untouched.
func CleanSegments(ctx context.Context, complete CompleteFunc, segs []store.Segment, style string) ([]store.Segment, error) {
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
	out, err := complete(ctx, meetingCleanupPrompt(style), b.String())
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
	out = trimEmptyNoteSections(out)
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
