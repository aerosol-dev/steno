package meetbar

import (
	"errors"
	"os"
	"testing"
)

func TestParseCmd(t *testing.T) {
	valid := []struct {
		line string
		cmd  string
	}{
		{`{"cmd":"status"}`, CmdStatus},
		{`{"cmd":"set-mic-muted","muted":true}`, CmdSetMicMuted},
		{`{"cmd":"set-mic-muted","muted":false}`, CmdSetMicMuted},
		{`{"cmd":"stop"}`, CmdStop},
		{`{"cmd":"show-dashboard"}`, CmdShowDashboard},
	}
	for _, tc := range valid {
		c, err := ParseCmd([]byte(tc.line))
		if err != nil {
			t.Fatalf("ParseCmd(%s) error: %v", tc.line, err)
		}
		if c.Cmd != tc.cmd {
			t.Fatalf("ParseCmd(%s) cmd = %q, want %q", tc.line, c.Cmd, tc.cmd)
		}
	}
	if c, _ := ParseCmd([]byte(`{"cmd":"set-mic-muted","muted":false}`)); c.Muted == nil || *c.Muted {
		t.Fatalf("explicit false muted parse: %+v", c)
	}
	invalid := []string{
		``,
		`not json`,
		`{}`,
		`{"cmd":"bogus"}`,
		`{"cmd":"set-mic-muted"}`,
	}
	for _, line := range invalid {
		if _, err := ParseCmd([]byte(line)); err == nil {
			t.Fatalf("ParseCmd(%q) unexpectedly succeeded", line)
		}
	}
	if _, err := ParseCmd([]byte(`{"cmd":"bogus"}`)); !errors.Is(err, ErrUnknownCommand) {
		t.Fatalf("unknown command error = %v", err)
	}
}

func TestSocketRoundTrip(t *testing.T) {
	dir, err := os.MkdirTemp("", "st")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("LOCALAPPDATA", dir)
	tr := NewTracker()
	tr.Start("sess-1", "Standup", tr.now(), false)
	var stopped, shown bool
	stop, ok := Listen(func(c Cmd) Reply {
		switch c.Cmd {
		case CmdStatus:
			st := tr.Snapshot()
			return Reply{Ok: true, State: &st}
		case CmdSetMicMuted:
			if c.Muted == nil {
				return Reply{Ok: false, Error: "muted required"}
			}
			tr.SetMuted(*c.Muted)
			st := tr.Snapshot()
			return Reply{Ok: true, State: &st}
		case CmdStop:
			stopped = true
			st := tr.Snapshot()
			return Reply{Ok: true, State: &st}
		case CmdShowDashboard:
			shown = true
			return Reply{Ok: true}
		default:
			return Reply{Ok: false, Error: "unknown command"}
		}
	})
	if !ok {
		t.Fatal("Listen did not claim socket")
	}
	defer stop()

	st, err := Status()
	if err != nil {
		t.Fatalf("Status error: %v", err)
	}
	if !st.Active || st.SessionID != "sess-1" {
		t.Fatalf("Status state: %+v", st)
	}
	st, err = SetMicMuted(true)
	if err != nil {
		t.Fatalf("SetMicMuted error: %v", err)
	}
	if !st.MicMuted {
		t.Fatalf("SetMicMuted state: %+v", st)
	}
	if _, err := SetMicMuted(false); err != nil {
		t.Fatalf("SetMicMuted false error: %v", err)
	}
	if _, err := Stop(); err != nil || !stopped {
		t.Fatalf("Stop error=%v stopped=%v", err, stopped)
	}
	if err := ShowDashboard(); err != nil || !shown {
		t.Fatalf("ShowDashboard error=%v shown=%v", err, shown)
	}
	if _, err := Call(Cmd{Cmd: "bogus"}); err == nil {
		t.Fatal("bogus command succeeded")
	}
	if _, err := Call(Cmd{Cmd: CmdSetMicMuted}); err == nil {
		t.Fatal("set-mic-muted without muted succeeded")
	}
}
