package meetings

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
)

const liveSummaryPrompt = `You write a concise interim summary of one portion of an ongoing meeting.

Use these bold section labels:
**Summary**
**Key points**
**Action items**

Rules:
- Summary: 1 or 2 sentences.
- Key points: concise bullets for substantive points only.
- Action items: only explicit tasks, commitments or next steps. Include an owner or date only when clearly stated.
- Omit any section that has no content. Never write "None", "N/A", "No action items" or placeholder bullets.
- Do not invent names, decisions, dates or tasks. This is a live snapshot of one time range, not final meeting notes. Do not refer to missing earlier or later context.
- Never use em dashes (the U+2014 character). Use commas, colons, parentheses or a plain hyphen instead.
- Output only the summary, no preamble and no markdown fences.`

// SelectSummaryWindow picks transcript segments for an on-demand summary.
// fromStart includes every segment from elapsed 0. Otherwise only segments
// ending after lastEndMS (the last saved summary's coverage) are included.
// The returned start/end are elapsed meeting milliseconds. Empty text
// segments are ignored. Returns a nil slice when no segments qualify.
func SelectSummaryWindow(segs []LiveSegment, fromStart bool, lastEndMS int64) (selected []LiveSegment, startMS, endMS int64) {
	if lastEndMS < 0 {
		lastEndMS = 0
	}
	startMS = lastEndMS
	if fromStart {
		startMS = 0
	}
	for _, seg := range segs {
		if strings.TrimSpace(seg.Text) == "" {
			continue
		}
		if !fromStart && seg.T1Ms <= startMS {
			continue
		}
		if seg.T1Ms > endMS {
			endMS = seg.T1Ms
		}
		selected = append(selected, seg)
	}
	return selected, startMS, endMS
}

// LiveSummary summarizes a selected range of live meeting segments.
func LiveSummary(ctx context.Context, complete CompleteFunc, segs []LiveSegment) (string, error) {
	if complete == nil {
		return "", errors.New("meetings: nil LLM completer")
	}
	ordered := append([]LiveSegment(nil), segs...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].T0Ms != ordered[j].T0Ms {
			return ordered[i].T0Ms < ordered[j].T0Ms
		}
		if ordered[i].Channel != ordered[j].Channel {
			return ordered[i].Channel < ordered[j].Channel
		}
		return ordered[i].T1Ms < ordered[j].T1Ms
	})
	var b strings.Builder
	for _, seg := range ordered {
		text := strings.Join(strings.Fields(seg.Text), " ")
		if text == "" {
			continue
		}
		label := "Me"
		if seg.Channel == ChannelOther {
			label = "Other"
		}
		fmt.Fprintf(&b, "[%s] %s: %s\n", formatStamp(seg.T0Ms), label, text)
	}
	if strings.TrimSpace(b.String()) == "" {
		return "", errors.New("meetings: no transcript text for summary")
	}
	out, err := complete(ctx, liveSummaryPrompt, b.String())
	if err != nil {
		return "", err
	}
	out = trimEmptyNoteSections(out)
	if out == "" {
		return "", errors.New("meetings: LLM returned empty summary")
	}
	return out, nil
}
