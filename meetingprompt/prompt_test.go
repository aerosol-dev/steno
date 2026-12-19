package meetingprompt

import (
	"testing"
	"time"

	"steno/meetingdetect"
)

var base = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

func at(sec float64) time.Time {
	return base.Add(time.Duration(sec * float64(time.Second)))
}

func discord() meetingdetect.Result {
	return meetingdetect.Result{
		Detected: true, App: "discord", Label: "Discord",
		Title: "#project | Server - Discord", Confidence: 0.95,
		Reason: "Discord microphone stream and discord window title",
	}
}

func zoom() meetingdetect.Result {
	return meetingdetect.Result{
		Detected: true, App: "zoom", Label: "Zoom",
		Title: "Zoom Meeting", Confidence: 0.95,
	}
}

func inactive() meetingdetect.Result { return meetingdetect.Result{Confidence: 0} }

func TestPromptAppearsOnlyAfterStableDetection(t *testing.T) {
	m := New()
	if u := m.Observe(at(0), discord(), false); u.Kind != UpdateNone {
		t.Fatalf("t=0 update = %+v", u)
	}
	if u := m.Observe(at(1), discord(), false); u.Kind != UpdateNone {
		t.Fatalf("t=1 update = %+v", u)
	}
	u := m.Observe(at(2), discord(), false)
	if u.Kind != ShowPrompt || u.Prompt == nil {
		t.Fatalf("t=2 update = %+v, want ShowPrompt", u)
	}
	if u.Prompt.App != "discord" || u.Prompt.Title != "Discord 2026-12-19 12:00" {
		t.Fatalf("prompt = %+v", u.Prompt)
	}
	// No duplicate prompt while one is open.
	if u := m.Observe(at(3), discord(), false); u.Kind != UpdateNone {
		t.Fatalf("duplicate update = %+v", u)
	}
	if m.Current() == nil {
		t.Fatal("prompt not current")
	}
}

func TestDefaultTitleFormat(t *testing.T) {
	if got := DefaultTitle("Discord", at(2)); got != "Discord 2026-12-19 12:00" {
		t.Fatalf("Discord title = %q", got)
	}
	if got := DefaultTitle("Google Meet", at(125)); got != "Google Meet 2026-12-19 12:02" {
		t.Fatalf("Google Meet title = %q", got)
	}
	if got := DefaultTitle("", at(2)); got != "Meeting 2026-12-19 12:00" {
		t.Fatalf("empty label title = %q", got)
	}
}

func TestNoPromptWhileBusy(t *testing.T) {
	m := New()
	m.Observe(at(0), discord(), false)
	m.Observe(at(1), discord(), false)
	m.Observe(at(2), discord(), true)
	m.Observe(at(3), discord(), true)
	if m.Current() != nil {
		t.Fatal("prompt opened while busy")
	}
	// After busy ends, active call must re-stabilize before prompting.
	if u := m.Observe(at(4), discord(), false); u.Kind != UpdateNone {
		t.Fatalf("prompted immediately after busy: %+v", u)
	}
	if u := m.Observe(at(6), discord(), false); u.Kind != ShowPrompt {
		t.Fatalf("after re-stabilize update = %+v, want ShowPrompt", u)
	}
	// Busy while a prompt is open hides it without dismissing.
	u := m.Observe(at(7), discord(), true)
	if u.Kind != HidePrompt || m.Current() != nil {
		t.Fatalf("busy hide = %+v current=%+v", u, m.Current())
	}
}

func TestDismissSuppressesOnlyThatCallUntilEnded(t *testing.T) {
	m := New()
	m.Observe(at(0), discord(), false)
	m.Observe(at(2), discord(), false)
	if m.Current() == nil {
		t.Fatal("prompt did not show")
	}
	u := m.Dismiss(at(2.5))
	if u.Kind != HidePrompt || m.Current() != nil {
		t.Fatalf("dismiss = %+v", u)
	}
	for _, sec := range []float64{3, 4, 10, 20} {
		if u := m.Observe(at(sec), discord(), false); u.Kind != UpdateNone {
			t.Fatalf("dismissed prompt returned at %v: %+v", sec, u)
		}
	}
	// Detection absent for 30s ends the call; a new one may prompt.
	if u := m.Observe(at(21), inactive(), false); u.Kind != UpdateNone {
		t.Fatalf("inactive update = %+v", u)
	}
	if u := m.Observe(at(51), inactive(), false); u.Kind != UpdateNone {
		t.Fatalf("call-end update = %+v", u)
	}
	m.Observe(at(52), discord(), false)
	u = m.Observe(at(54), discord(), false)
	if u.Kind != ShowPrompt {
		t.Fatalf("restarted call update = %+v, want ShowPrompt", u)
	}
}

func TestDismissAnotherCallStillPrompts(t *testing.T) {
	m := New()
	m.Observe(at(0), discord(), false)
	m.Observe(at(2), discord(), false)
	m.Dismiss(at(2.5))
	m.Observe(at(3), zoom(), false)
	if u := m.Observe(at(5), zoom(), false); u.Kind != ShowPrompt || u.Prompt.App != "zoom" {
		t.Fatalf("new call update = %+v", u)
	}
}

func TestOpenPromptClosesWhenCallEnds(t *testing.T) {
	m := New()
	m.Observe(at(0), discord(), false)
	m.Observe(at(2), discord(), false)
	if m.Current() == nil {
		t.Fatal("prompt did not show")
	}
	m.Observe(at(3), inactive(), false)
	if m.Current() == nil {
		t.Fatal("prompt closed before absence threshold")
	}
	u := m.Observe(at(6), inactive(), false)
	if u.Kind != HidePrompt || m.Current() != nil {
		t.Fatalf("close update = %+v current=%+v", u, m.Current())
	}
}

func TestAbsenceResetsCandidate(t *testing.T) {
	m := New()
	m.Observe(at(0), discord(), false)
	m.Observe(at(1), inactive(), false)
	m.Observe(at(4), inactive(), false)
	// Candidate was reset after 3s absent; active must re-stabilize.
	if u := m.Observe(at(5), discord(), false); u.Kind != UpdateNone {
		t.Fatalf("prompted after reset: %+v", u)
	}
	if u := m.Observe(at(7), discord(), false); u.Kind != ShowPrompt {
		t.Fatalf("re-stabilized update = %+v, want ShowPrompt", u)
	}
}

func TestDifferentCallReplacesOpenPrompt(t *testing.T) {
	m := New()
	m.Observe(at(0), discord(), false)
	m.Observe(at(2), discord(), false)
	if u := m.Observe(at(3), zoom(), false); u.Kind != HidePrompt {
		t.Fatalf("switch update = %+v, want HidePrompt", u)
	}
	if u := m.Observe(at(5), zoom(), false); u.Kind != ShowPrompt || u.Prompt.App != "zoom" {
		t.Fatalf("switch stable update = %+v", u)
	}
}

func TestAcceptSuppressesSameCall(t *testing.T) {
	m := New()
	m.Observe(at(0), discord(), false)
	m.Observe(at(2), discord(), false)
	if u := m.Accept(at(2.5)); u.Kind != HidePrompt {
		t.Fatalf("accept = %+v", u)
	}
	if u := m.Observe(at(4), discord(), false); u.Kind != UpdateNone {
		t.Fatalf("accepted call prompted again: %+v", u)
	}
}

func TestResetClearsPromptAndDismissal(t *testing.T) {
	m := New()
	m.Observe(at(0), discord(), false)
	m.Observe(at(2), discord(), false)
	if u := m.Reset(); u.Kind != HidePrompt {
		t.Fatalf("reset = %+v", u)
	}
	m.Observe(at(3), discord(), false)
	if u := m.Observe(at(5), discord(), false); u.Kind != ShowPrompt {
		t.Fatalf("after reset update = %+v, want ShowPrompt", u)
	}
}
