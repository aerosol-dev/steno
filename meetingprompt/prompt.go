// Package meetingprompt decides when an active detected call becomes a
// visible "start meeting?" prompt. It has no OS or UI dependencies so the
// prompt, dismiss and call-end rules are unit-testable with a fake clock.
package meetingprompt

import (
	"strings"
	"time"

	"steno/meetingdetect"
)

const titleTimeLayout = "2006-01-02 15:04"

const (
	// CandidateStable is how long detection must stay active before a
	// prompt appears. Known call apps are already title/mic matched by
	// meetingdetect; a short stability window filters join/leave blips.
	CandidateStable = 2 * time.Second
	// AbsentForReset is how much detector absence resets an unshown
	// candidate or closes an open prompt.
	AbsentForReset = 3 * time.Second
	// CallEndedAfter is how long detection must stay absent before a
	// dismissed call is considered ended and may prompt again.
	CallEndedAfter = 30 * time.Second
)

// Prompt is the user-facing offer to start recording a detected call.
// Title is the editable default meeting title ("Discord 2026-12-19 16:20").
type Prompt struct {
	App        string  `json:"app"`
	Label      string  `json:"label"`
	Title      string  `json:"title"`
	Confidence float64 `json:"confidence"`
	Reason     string  `json:"reason,omitempty"`
	// Source marks non-detection prompts. Empty means a detected call;
	// "calendar" is the meeting-time ping.
	Source string `json:"source,omitempty"`
}

// UpdateKind describes a visible prompt transition.
type UpdateKind int

const (
	UpdateNone UpdateKind = iota
	ShowPrompt
	HidePrompt
)

// Update is returned by Observe/Dismiss/Accept/Reset when the visible
// prompt changes. Prompt is set for ShowPrompt.
type Update struct {
	Kind   UpdateKind
	Prompt *Prompt
}

// Machine tracks candidate stability, an open prompt and dismissals.
type Machine struct {
	candidateSet bool
	candidate    Prompt
	candidateAt  time.Time
	absentSince  time.Time
	prompt       *Prompt
	dismissedSet bool
	dismissedApp string
}

// New returns an idle prompt state machine.
func New() *Machine { return &Machine{} }

// DefaultTitle is the prompt's editable default meeting title, matching
// meetings.DefaultTitle's date-time format with the detected app label.
func DefaultTitle(label string, at time.Time) string {
	label = strings.TrimSpace(label)
	if label == "" {
		label = "Meeting"
	}
	return label + " " + at.Format(titleTimeLayout)
}

func promptFromResult(r meetingdetect.Result, at time.Time) Prompt {
	return Prompt{
		App:        r.App,
		Label:      r.Label,
		Title:      DefaultTitle(r.Label, at),
		Confidence: r.Confidence,
		Reason:     r.Reason,
	}
}

func copyPrompt(p *Prompt) *Prompt {
	if p == nil {
		return nil
	}
	c := *p
	return &c
}

// Current returns the open prompt, or nil.
func (m *Machine) Current() *Prompt {
	return copyPrompt(m.prompt)
}

// Observe consumes one detector result at time at. busy means recording or
// saving is active, so no prompt may show. A busy state clears a candidate
// and closes an open prompt, but does not dismiss the call.
func (m *Machine) Observe(at time.Time, res meetingdetect.Result, busy bool) Update {
	if busy {
		m.candidateSet = false
		m.absentSince = time.Time{}
		if m.prompt != nil {
			m.prompt = nil
			return Update{Kind: HidePrompt}
		}
		return Update{}
	}
	if res.Detected {
		m.absentSince = time.Time{}
		if m.dismissedSet {
			if m.dismissedApp == res.App {
				return Update{}
			}
			m.dismissedSet = false
			m.dismissedApp = ""
		}
		if m.prompt != nil {
			if m.prompt.App == res.App {
				return Update{}
			}
			// A different call replaced the visible one. Hide the old
			// prompt without suppressing the new call, and start the
			// new call's stability clock now.
			m.prompt = nil
			m.candidate = promptFromResult(res, at)
			m.candidateSet = true
			m.candidateAt = at
			return Update{Kind: HidePrompt}
		}
		if !m.candidateSet || m.candidate.App != res.App {
			m.candidate = promptFromResult(res, at)
			m.candidateSet = true
			m.candidateAt = at
			return Update{}
		}
		m.candidate = promptFromResult(res, at)
		if at.Sub(m.candidateAt) >= CandidateStable {
			p := m.candidate
			m.prompt = &p
			m.candidateSet = false
			return Update{Kind: ShowPrompt, Prompt: copyPrompt(&p)}
		}
		return Update{}
	}

	if m.absentSince.IsZero() {
		m.absentSince = at
	}
	if m.candidateSet && at.Sub(m.absentSince) >= AbsentForReset {
		m.candidateSet = false
	}
	if m.dismissedSet && at.Sub(m.absentSince) >= CallEndedAfter {
		m.dismissedSet = false
		m.dismissedApp = ""
	}
	if m.prompt != nil && at.Sub(m.absentSince) >= AbsentForReset {
		m.prompt = nil
		return Update{Kind: HidePrompt}
	}
	return Update{}
}

// Dismiss closes the open prompt for its call and suppresses another
// prompt for the same call until detection reports it ended.
func (m *Machine) Dismiss(at time.Time) Update {
	if m.prompt == nil {
		return Update{}
	}
	m.dismissedSet = true
	m.dismissedApp = m.prompt.App
	m.prompt = nil
	m.candidateSet = false
	m.absentSince = time.Time{}
	return Update{Kind: HidePrompt}
}

// Accept closes the open prompt because the user started recording that
// call. Like Dismiss, the same call will not prompt again until it ends.
func (m *Machine) Accept(at time.Time) Update {
	return m.Dismiss(at)
}

// Reset clears all state and hides a visible prompt, used when the feature
// is turned off or the app shuts down.
func (m *Machine) Reset() Update {
	m.candidateSet = false
	m.candidate = Prompt{}
	m.absentSince = time.Time{}
	m.dismissedSet = false
	m.dismissedApp = ""
	if m.prompt != nil {
		m.prompt = nil
		return Update{Kind: HidePrompt}
	}
	return Update{}
}
