// Package meetbar holds the private control protocol and state tracker for
// the compact meeting bar. The dashboard owns meeting capture and serves
// this state over a Unix socket. The steno-meetbar Wails window is only a
// thin viewer and sends commands back through the same socket.
package meetbar

import (
	"math"
	"sync"
	"time"
)

// Control phases reported by the bar state. They match the dashboard's
// meeting-progress event stages.
const (
	PhaseIdle         = "idle"
	PhaseRecording    = "recording"
	PhaseStopping     = "stopping"
	PhaseTranscribing = "transcribing"
	PhaseCleanup      = "cleanup"
	PhaseAICleanup    = "ai_cleanup"
	PhaseAINotes      = "ai_notes"
)

// State is the compact bar snapshot served by the status command.
type State struct {
	Active          bool    `json:"active"`
	Recording       bool    `json:"recording"`
	Phase           string  `json:"phase"`
	SessionID       string  `json:"sessionId,omitempty"`
	Title           string  `json:"title,omitempty"`
	StartedAtMillis int64   `json:"startedAtMillis,omitempty"`
	ElapsedMs       int64   `json:"elapsedMs,omitempty"`
	MicMuted        bool    `json:"micMuted"`
	MicLevel        float64 `json:"micLevel"`
	SystemLevel     float64 `json:"systemLevel"`
	Error           string  `json:"error,omitempty"`
}

// Tracker owns the in-memory bar state for the dashboard. It has no audio
// or store dependencies, so state transitions are cheap to test.
type Tracker struct {
	mu    sync.Mutex
	state State
	now   func() time.Time
}

// NewTracker returns an inactive tracker.
func NewTracker() *Tracker {
	return &Tracker{state: State{Phase: PhaseIdle}, now: time.Now}
}

// Start marks a meeting as actively recording and resets levels and elapsed.
func (t *Tracker) Start(sessionID, title string, started time.Time, muted bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.state = State{
		Active:          true,
		Recording:       true,
		Phase:           PhaseRecording,
		SessionID:       sessionID,
		Title:           title,
		StartedAtMillis: started.UnixMilli(),
		MicMuted:        muted,
	}
}

// SetMuted updates mute state only while a meeting bar is active. It
// returns false when there is no active meeting.
func (t *Tracker) SetMuted(muted bool) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.state.Active {
		return false
	}
	t.state.MicMuted = muted
	if muted {
		t.state.MicLevel = 0
	}
	return true
}

// SetLevel records the latest channel meter level. channel is "me" or
// "other". A muted mic channel always reports zero.
func (t *Tracker) SetLevel(channel string, level float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.state.Active || !t.state.Recording {
		return
	}
	level = clampLevel(level)
	switch channel {
	case "me":
		if t.state.MicMuted {
			level = 0
		}
		t.state.MicLevel = level
	case "other":
		t.state.SystemLevel = level
	}
}

// Stage advances the active meeting from recording through saving phases.
// Progress events for retry transcription arrive while inactive and are
// ignored. The elapsed time freezes at the stopping transition.
func (t *Tracker) Stage(stage string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.state.Active {
		return
	}
	switch stage {
	case PhaseStopping, PhaseTranscribing, PhaseCleanup, PhaseAICleanup, PhaseAINotes:
		if t.state.Recording {
			started := time.UnixMilli(t.state.StartedAtMillis)
			if t.state.StartedAtMillis > 0 {
				t.state.ElapsedMs = t.now().Sub(started).Milliseconds()
				if t.state.ElapsedMs < 0 {
					t.state.ElapsedMs = 0
				}
			}
		}
		t.state.Recording = false
		t.state.Phase = stage
		t.state.MicLevel = 0
		t.state.SystemLevel = 0
	}
}

// Complete clears the active meeting. The bar exits after seeing this.
func (t *Tracker) Complete() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.state = State{Phase: PhaseIdle}
}

// Snapshot returns a copy of the current bar state.
func (t *Tracker) Snapshot() State {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.state
}

func clampLevel(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
