package meetbar

import (
	"testing"
	"time"
)

func TestTrackerStartAndLevels(t *testing.T) {
	tr := NewTracker()
	if st := tr.Snapshot(); st.Active || st.Phase != PhaseIdle {
		t.Fatalf("unexpected initial state: %+v", st)
	}
	base := time.Unix(1_700_000_000, 0)
	tr.now = func() time.Time { return base.Add(42 * time.Second) }
	tr.Start("sess-1", "Standup", base, true)
	st := tr.Snapshot()
	if !st.Active || !st.Recording || st.Phase != PhaseRecording {
		t.Fatalf("start state: %+v", st)
	}
	if !st.MicMuted || st.SessionID != "sess-1" || st.Title != "Standup" {
		t.Fatalf("start metadata: %+v", st)
	}
	tr.SetLevel("me", 0.8)
	tr.SetLevel("other", 1.7)
	st = tr.Snapshot()
	if st.MicLevel != 0 {
		t.Fatalf("muted mic level = %v, want 0", st.MicLevel)
	}
	if st.SystemLevel != 1 {
		t.Fatalf("clamped system level = %v, want 1", st.SystemLevel)
	}
	if !tr.SetMuted(false) {
		t.Fatal("SetMuted returned false while active")
	}
	tr.SetLevel("me", 0.4)
	st = tr.Snapshot()
	if st.MicMuted || st.MicLevel != 0.4 {
		t.Fatalf("unmuted mic state: %+v", st)
	}
}

func TestTrackerStageTransitions(t *testing.T) {
	tr := NewTracker()
	base := time.Unix(1_700_000_100, 0)
	tr.now = func() time.Time { return base.Add(42 * time.Second) }
	tr.Start("sess-2", "Review", base, false)
	tr.SetLevel("me", 0.4)
	tr.SetLevel("other", 0.3)
	tr.Stage(PhaseStopping)
	st := tr.Snapshot()
	if !st.Active || st.Recording || st.Phase != PhaseStopping {
		t.Fatalf("stopping state: %+v", st)
	}
	if st.ElapsedMs != 42_000 {
		t.Fatalf("elapsed = %d, want 42000", st.ElapsedMs)
	}
	if st.MicLevel != 0 || st.SystemLevel != 0 {
		t.Fatalf("levels not cleared while saving: %+v", st)
	}
	tr.now = func() time.Time { return base.Add(99 * time.Second) }
	for _, stage := range []string{PhaseTranscribing, PhaseCleanup, PhaseAICleanup, PhaseAINotes} {
		tr.Stage(stage)
		st = tr.Snapshot()
		if st.Phase != stage || st.Recording || st.ElapsedMs != 42_000 {
			t.Fatalf("stage %s state: %+v", stage, st)
		}
	}
	tr.SetLevel("me", 0.9)
	if st = tr.Snapshot(); st.MicLevel != 0 {
		t.Fatalf("levels updated while not recording: %+v", st)
	}
	tr.Complete()
	if st = tr.Snapshot(); st.Active || st.Phase != PhaseIdle {
		t.Fatalf("complete state: %+v", st)
	}
	if tr.SetMuted(true) {
		t.Fatal("SetMuted succeeded while inactive")
	}
	tr.Stage(PhaseTranscribing)
	if st = tr.Snapshot(); st.Active || st.Phase != PhaseIdle {
		t.Fatalf("inactive retry stage changed state: %+v", st)
	}
}
