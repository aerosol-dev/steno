package bar

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"steno"
	"steno/audio"
	"steno/config"
	"steno/internal/hotkey"
	"steno/livecontrol"
)

type fakeEngine struct {
	tx     steno.Transcriber
	loaded bool
}

func (e *fakeEngine) Name() string { return "fake" }
func (e *fakeEngine) Load(context.Context) (steno.Transcriber, error) {
	e.loaded = true
	return e.tx, nil
}
func (e *fakeEngine) Unload() error { e.loaded = false; return nil }
func (e *fakeEngine) Loaded() bool  { return e.loaded }

type fakeTranscriber struct {
	text  string
	calls int
	mu    sync.Mutex
}

func (t *fakeTranscriber) Transcribe(context.Context, []byte, steno.AudioFormat) (steno.Transcript, error) {
	t.mu.Lock()
	t.calls++
	t.mu.Unlock()
	return steno.Transcript{Text: t.text, Segments: []steno.Segment{{Text: t.text}}}, nil
}

type fakeStream struct {
	pcm      []byte
	mu       sync.Mutex
	off      int
	stopCh   chan struct{}
	stopOnce sync.Once
	served   chan struct{}
	servOnce sync.Once
}

func newFakeStream(pcm []byte) *fakeStream {
	return &fakeStream{pcm: pcm, stopCh: make(chan struct{}), served: make(chan struct{})}
}

func (s *fakeStream) ReadChunk(p []byte) (int, error) {
	s.mu.Lock()
	if s.off < len(s.pcm) {
		n := copy(p, s.pcm[s.off:])
		s.off += n
		if s.off >= len(s.pcm) {
			s.servOnce.Do(func() { close(s.served) })
		}
		s.mu.Unlock()
		return n, nil
	}
	s.mu.Unlock()
	<-s.stopCh
	return 0, io.EOF
}

func (s *fakeStream) Stop() ([]byte, error) {
	s.stopOnce.Do(func() { close(s.stopCh) })
	return s.pcm, nil
}

type uiEvent struct {
	name    string
	payload any
}

type fakeUI struct {
	mu         sync.Mutex
	events     []uiEvent
	clipboard  string
	clipSets   []string
	shows      int
	hides      int
	resizes    []int
	resets     int
	exits      int
	notifies   []string
	focusClass string
	focusAddr  string
	focusSet   []string
}

func (u *fakeUI) Emit(event string, payload any) {
	u.mu.Lock()
	u.events = append(u.events, uiEvent{name: event, payload: payload})
	u.mu.Unlock()
}
func (u *fakeUI) Show() { u.mu.Lock(); u.shows++; u.mu.Unlock() }
func (u *fakeUI) Hide() { u.mu.Lock(); u.hides++; u.mu.Unlock() }
func (u *fakeUI) ResizeBar(h int) {
	u.mu.Lock()
	u.resizes = append(u.resizes, h)
	u.mu.Unlock()
}
func (u *fakeUI) ClipboardGet() (string, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.clipboard, nil
}
func (u *fakeUI) ClipboardSet(text string) error {
	u.mu.Lock()
	u.clipboard = text
	u.clipSets = append(u.clipSets, text)
	u.mu.Unlock()
	return nil
}
func (u *fakeUI) FocusedWindow() (string, string, error) {
	return u.focusClass, u.focusAddr, nil
}
func (u *fakeUI) FocusWindow(addr string) error {
	u.mu.Lock()
	u.focusSet = append(u.focusSet, addr)
	u.mu.Unlock()
	return nil
}
func (u *fakeUI) NotifyError(msg string) {
	u.mu.Lock()
	u.notifies = append(u.notifies, msg)
	u.mu.Unlock()
}
func (u *fakeUI) ResetBarPosition() { u.mu.Lock(); u.resets++; u.mu.Unlock() }
func (u *fakeUI) Exit()             { u.mu.Lock(); u.exits++; u.mu.Unlock() }

func (u *fakeUI) snapshot() (events []uiEvent, shows, hides int, clipSets []string, notifies []string, exits int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]uiEvent(nil), u.events...), u.shows, u.hides, append([]string(nil), u.clipSets...), append([]string(nil), u.notifies...), u.exits
}

func loudPCM() []byte {
	// 0.4s silence, 0.5s loud speech-like square wave, 0.4s silence.
	frames := 16000 * 13 / 10
	out := make([]byte, frames*2)
	start, end := 16000*4/10, 16000*9/10
	for i := start; i < end; i++ {
		v := int16(7000)
		if (i/8)%2 == 1 {
			v = -v
		}
		binary.LittleEndian.PutUint16(out[i*2:], uint16(v))
	}
	return out
}

func newTestController(t *testing.T, ui *fakeUI, stream *fakeStream) *Controller {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("STENO_GRACE_MS", "0")
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")
	t.Setenv("WAYLAND_DISPLAY", "wayland-test")
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "")
	t.Setenv("STENO_TICK_LOG", "0")

	c := New(Options{Device: "test-mic"}, ui)
	c.init()
	c.buildEngine = func() (steno.Engine, error) {
		return &fakeEngine{tx: &fakeTranscriber{text: "hello from fake audio"}}, nil
	}
	c.startStream = func(context.Context, audio.Options) (captureStream, error) {
		if stream == nil {
			return nil, errors.New("no fake stream")
		}
		return stream, nil
	}
	c.sendPasteChord = func(terminal bool) error { return nil }
	c.isTerminal = func(string) bool { return false }
	c.deleteCliphistEntry = func(string) {}
	c.sleepFn = func(time.Duration) {}
	c.graceFn = func() time.Duration { return 0 }
	return c
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func (c *Controller) testState() (busy bool, phase phase) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.busy, c.phase
}

func TestControllerDictationSessionWithFakes(t *testing.T) {
	ui := &fakeUI{clipboard: "previous clipboard", focusClass: "firefox", focusAddr: "0xabc"}
	stream := newFakeStream(loudPCM())
	c := newTestController(t, ui, stream)
	var pastedClipboard string
	c.sendPasteChord = func(terminal bool) error {
		pastedClipboard, _ = ui.ClipboardGet()
		return nil
	}

	if got := c.HandleCommand(livecontrol.Cmd{Cmd: "status"}); got["busy"] != false || got["phase"] != "idle" {
		t.Fatalf("initial status = %#v", got)
	}
	if got := c.HandleCommand(livecontrol.Cmd{Cmd: "start"}); got != nil {
		t.Fatalf("start reply = %#v", got)
	}
	waitFor(t, "recording phase", func() bool {
		busy, ph := c.testState()
		return busy && ph == phaseRecording
	})
	<-stream.served
	c.HandleCommand(livecontrol.Cmd{Cmd: "finish"})
	waitFor(t, "idle after finish", func() bool {
		busy, ph := c.testState()
		return !busy && ph == phaseIdle
	})

	if pastedClipboard != "hello from fake audio" {
		t.Fatalf("paste saw clipboard %q", pastedClipboard)
	}
	events, shows, hides, clipSets, notifies, _ := ui.snapshot()
	if shows < 1 || hides < 2 {
		t.Fatalf("shows=%d hides=%d, want show on start, hide before paste, hide at idle", shows, hides)
	}
	if len(clipSets) < 2 || clipSets[0] != "hello from fake audio" {
		t.Fatalf("clipboard sets = %#v, want transcript then restore", clipSets)
	}
	if len(notifies) != 0 {
		t.Fatalf("unexpected notifications: %#v", notifies)
	}
	var sawLive, sawDone bool
	for _, ev := range events {
		if ev.name == "live" && ev.payload == "hello from fake audio" {
			sawLive = true
		}
		if ev.name == "done" {
			sawDone = true
			if payload, ok := ev.payload.(map[string]string); !ok || payload["text"] != "hello from fake audio" {
				t.Fatalf("done payload = %#v", ev.payload)
			}
		}
	}
	if !sawLive || !sawDone {
		t.Fatalf("events missing live=%v done=%v: %#v", sawLive, sawDone, events)
	}
}

func TestControllerCancelDoesNotPaste(t *testing.T) {
	ui := &fakeUI{clipboard: "prev", focusClass: "firefox", focusAddr: "0xabc"}
	stream := newFakeStream(loudPCM())
	c := newTestController(t, ui, stream)
	pasted := false
	c.sendPasteChord = func(terminal bool) error { pasted = true; return nil }

	c.HandleCommand(livecontrol.Cmd{Cmd: "start"})
	waitFor(t, "recording phase", func() bool {
		busy, ph := c.testState()
		return busy && ph == phaseRecording
	})
	c.HandleCommand(livecontrol.Cmd{Cmd: "cancel"})
	waitFor(t, "idle after cancel", func() bool {
		busy, ph := c.testState()
		return !busy && ph == phaseIdle
	})
	if pasted {
		t.Fatal("cancelled session pasted text")
	}
	_, _, _, clipSets, _, _ := ui.snapshot()
	if len(clipSets) != 0 {
		t.Fatalf("cancelled session touched clipboard: %#v", clipSets)
	}
}

func TestControllerIdleBarVisibility(t *testing.T) {
	ui := &fakeUI{}
	c := newTestController(t, ui, nil)

	// Default config hides the bar at idle.
	c.syncIdleBarVisibility()
	_, shows, hides, _, _, _ := ui.snapshot()
	if shows != 0 || hides != 1 {
		t.Fatalf("default idle visibility shows=%d hides=%d, want 0/1", shows, hides)
	}

	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Dictation.KeepBarVisibleWhenIdle = true
	if err := config.Save("", cfg); err != nil {
		t.Fatal(err)
	}
	c.syncIdleBarVisibility()
	_, shows, hides, _, _, _ = ui.snapshot()
	if shows != 1 || hides != 1 {
		t.Fatalf("visible idle setting shows=%d hides=%d, want 1/1", shows, hides)
	}

	cfg.Dictation.KeepBarVisibleWhenIdle = false
	if err := config.Save("", cfg); err != nil {
		t.Fatal(err)
	}
	c.syncIdleBarVisibility()
	_, shows, hides, _, _, _ = ui.snapshot()
	if shows != 1 || hides != 2 {
		t.Fatalf("hidden idle setting shows=%d hides=%d, want 1/2", shows, hides)
	}
}

func TestControllerCommandsAndQuit(t *testing.T) {
	ui := &fakeUI{}
	c := newTestController(t, ui, nil)
	if got := c.HandleCommand(livecontrol.Cmd{Cmd: "bogus"}); got["ok"] != false {
		t.Fatalf("bogus reply = %#v", got)
	}
	c.HandleCommand(livecontrol.Cmd{Cmd: "resize", H: 20})
	if got := c.HandleCommand(livecontrol.Cmd{Cmd: "reset-position"}); got != nil {
		t.Fatalf("reset-position reply = %#v, want nil", got)
	}
	ui.mu.Lock()
	if len(ui.resizes) != 1 || ui.resizes[0] != 54 {
		t.Fatalf("resize clamp = %#v, want 54", ui.resizes)
	}
	if ui.resets != 1 {
		t.Fatalf("ResetBarPosition calls = %d, want 1", ui.resets)
	}
	ui.mu.Unlock()

	c.Quit()
	_, _, hides, _, _, exits := ui.snapshot()
	if hides != 1 || exits != 0 {
		t.Fatalf("idle Quit hides=%d exits=%d, want 1/0", hides, exits)
	}

	// Busy Quit sends cancel rather than exiting or hiding early.
	c.mu.Lock()
	c.busy = true
	c.mu.Unlock()
	c.Quit()
	_, _, hides, _, _, exits = ui.snapshot()
	if hides != 1 || exits != 0 {
		t.Fatalf("busy Quit hides=%d exits=%d, want 1/0", hides, exits)
	}
	select {
	case <-c.cancelCh:
	default:
		t.Fatal("busy Quit did not signal cancel")
	}
	c.HandleCommand(livecontrol.Cmd{Cmd: "quit"})
	_, _, _, _, _, exits = ui.snapshot()
	if exits != 1 {
		t.Fatalf("quit command exits = %d, want 1", exits)
	}
}

func TestControllerEmptyTranscriptNotifiesAndDoesNotPaste(t *testing.T) {
	ui := &fakeUI{clipboard: "prev", focusClass: "firefox", focusAddr: "0xabc"}
	stream := newFakeStream(nil) // EOF once stopped, no audio
	c := newTestController(t, ui, stream)
	c.buildEngine = func() (steno.Engine, error) {
		return &fakeEngine{tx: &fakeTranscriber{text: ""}}, nil
	}
	pasted := false
	c.sendPasteChord = func(terminal bool) error { pasted = true; return nil }

	c.HandleCommand(livecontrol.Cmd{Cmd: "start"})
	waitFor(t, "recording phase", func() bool {
		busy, ph := c.testState()
		return busy && ph == phaseRecording
	})
	c.HandleCommand(livecontrol.Cmd{Cmd: "finish"})
	waitFor(t, "idle after empty finish", func() bool {
		busy, ph := c.testState()
		return !busy && ph == phaseIdle
	})
	if pasted {
		t.Fatal("empty transcript pasted")
	}
	_, _, _, _, notifies, _ := ui.snapshot()
	if len(notifies) != 1 || !strings.Contains(notifies[0], "nothing heard") {
		t.Fatalf("notifications = %#v", notifies)
	}
}

func TestPreviewSnapshotsAreCleanPrefixes(t *testing.T) {
	snaps := previewSnapshots()
	if len(snaps) == 0 {
		t.Fatal("no preview snapshots")
	}
	prev := 0
	for _, snap := range snaps {
		words := strings.Fields(snap)
		if len(words) <= prev {
			t.Fatalf("snapshot did not grow: %q", snap)
		}
		prev = len(words)
		if strings.Contains(snap, "so so") || strings.Contains(snap, "the the") {
			t.Fatalf("preview snapshot repeated words: %q", snap)
		}
	}
	if snaps[len(snaps)-1] != strings.Join(previewWords, " ") {
		t.Fatalf("final preview snapshot = %q", snaps[len(snaps)-1])
	}
}

type fakeLiveStream struct {
	feeds     int
	finalized int
	lastLen   int
}

func (s *fakeLiveStream) Feed(_ context.Context, pcm []byte) (steno.StreamSnapshot, error) {
	s.feeds++
	s.lastLen = len(pcm)
	return steno.StreamSnapshot{Committed: "hello", Tentative: "world"}, nil
}
func (s *fakeLiveStream) Finalize(context.Context) (steno.StreamSnapshot, error) {
	s.finalized++
	return steno.StreamSnapshot{Committed: "hello world", Text: "hello world", Final: true}, nil
}
func (s *fakeLiveStream) Cancel()      {}
func (s *fakeLiveStream) Close() error { return nil }

type fakeStreamingTx struct {
	fakeTranscriber
	stream fakeLiveStream
}

func (t *fakeStreamingTx) NewStream(context.Context) (steno.StreamSession, error) {
	return &t.stream, nil
}

func TestControllerStreamingPreviewAndFinalize(t *testing.T) {
	ui := &fakeUI{clipboard: "prev", focusClass: "firefox", focusAddr: "0xabc"}
	stream := newFakeStream(loudPCM())
	c := newTestController(t, ui, stream)
	pinFinalizeMode(t, "stream")
	stx := &fakeStreamingTx{fakeTranscriber: fakeTranscriber{text: "offline fallback"}}
	c.buildEngine = func() (steno.Engine, error) {
		return &fakeEngine{tx: stx}, nil
	}
	var pasted string
	c.sendPasteChord = func(bool) error {
		pasted, _ = ui.ClipboardGet()
		return nil
	}
	c.HandleCommand(livecontrol.Cmd{Cmd: "start"})
	waitFor(t, "recording phase", func() bool {
		busy, ph := c.testState()
		return busy && ph == phaseRecording
	})
	<-stream.served
	c.HandleCommand(livecontrol.Cmd{Cmd: "finish"})
	waitFor(t, "idle after finish", func() bool {
		busy, ph := c.testState()
		return !busy && ph == phaseIdle
	})
	if pasted != "hello world" {
		t.Fatalf("pasted = %q, want streaming final", pasted)
	}
	if stx.stream.feeds == 0 || stx.stream.finalized != 1 {
		t.Fatalf("stream feeds=%d finalized=%d", stx.stream.feeds, stx.stream.finalized)
	}
	events, _, _, _, _, _ := ui.snapshot()
	var sawParts bool
	for _, ev := range events {
		if ev.name != "live" {
			continue
		}
		if parts, ok := ev.payload.(map[string]string); ok && parts["confirmed"] == "hello" && parts["partial"] == "world" {
			sawParts = true
		}
	}
	if !sawParts {
		t.Fatalf("no streaming live parts event in %#v", events)
	}
}

type fakeEscapeBinding struct {
	closed bool
}

func (b *fakeEscapeBinding) Close() error {
	b.closed = true
	return nil
}

func TestControllerEscapeBindingCancelsAndCloses(t *testing.T) {
	ui := &fakeUI{clipboard: "prev", focusClass: "firefox", focusAddr: "0xabc"}
	stream := newFakeStream(loudPCM())
	c := newTestController(t, ui, stream)
	var gotCommand string
	var trigger func()
	binding := &fakeEscapeBinding{}
	c.bindEscape = func(_ context.Context, command string, onTrigger func()) (hotkey.Binding, error) {
		gotCommand = command
		trigger = onTrigger
		return binding, nil
	}
	pasted := false
	c.sendPasteChord = func(bool) error { pasted = true; return nil }

	c.HandleCommand(livecontrol.Cmd{Cmd: "start"})
	waitFor(t, "recording phase", func() bool {
		busy, ph := c.testState()
		return busy && ph == phaseRecording
	})
	if trigger == nil || !strings.HasSuffix(gotCommand, " cancel") {
		t.Fatalf("escape binding setup: cmd=%q trigger=%v", gotCommand, trigger != nil)
	}
	select {
	case <-stream.served:
	default:
	}
	trigger()
	waitFor(t, "idle after escape cancel", func() bool {
		busy, ph := c.testState()
		return !busy && ph == phaseIdle
	})
	if pasted {
		t.Fatal("escape cancel pasted text")
	}
	if !binding.closed {
		t.Fatal("escape binding was not closed after cancel")
	}
}

type themeUI struct {
	*fakeUI
	themes []string
}

func (u *themeUI) SetTheme(theme string) { u.themes = append(u.themes, theme) }

func TestHandleCommandTheme(t *testing.T) {
	ui := &themeUI{fakeUI: &fakeUI{}}
	c := New(Options{}, ui)
	c.HandleCommand(livecontrol.Cmd{Cmd: "theme", Theme: "light"})
	c.HandleCommand(livecontrol.Cmd{Cmd: "theme", Theme: "dark"})
	if len(ui.themes) != 2 || ui.themes[0] != "light" || ui.themes[1] != "dark" {
		t.Fatalf("themes = %v", ui.themes)
	}
}

// pinFinalizeMode writes asr.finalize into the test config so finalize
// routing is deterministic.
func pinFinalizeMode(t *testing.T, mode string) {
	t.Helper()
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Asr.Finalize = mode
	if err := config.Save("", cfg); err != nil {
		t.Fatal(err)
	}
}

// TestControllerBatchFinalize checks that with the default batch mode the
// final text comes from a full-context offline decode, not from the
// streaming snapshot.
func TestControllerBatchFinalize(t *testing.T) {
	ui := &fakeUI{clipboard: "prev", focusClass: "firefox", focusAddr: "0xabc"}
	stream := newFakeStream(loudPCM())
	c := newTestController(t, ui, stream)
	pinFinalizeMode(t, "batch")
	stx := &fakeStreamingTx{fakeTranscriber: fakeTranscriber{text: "batch full decode"}}
	c.buildEngine = func() (steno.Engine, error) {
		return &fakeEngine{tx: stx}, nil
	}
	var pasted string
	c.sendPasteChord = func(bool) error {
		pasted, _ = ui.ClipboardGet()
		return nil
	}
	c.HandleCommand(livecontrol.Cmd{Cmd: "start"})
	waitFor(t, "recording phase", func() bool {
		busy, ph := c.testState()
		return busy && ph == phaseRecording
	})
	<-stream.served
	c.HandleCommand(livecontrol.Cmd{Cmd: "finish"})
	waitFor(t, "idle after finish", func() bool {
		busy, ph := c.testState()
		return !busy && ph == phaseIdle
	})
	if pasted != "batch full decode" {
		t.Fatalf("pasted = %q, want the batch decode text", pasted)
	}
	if stx.stream.finalized != 1 {
		t.Fatalf("stream finalized=%d, want the stream drained once", stx.stream.finalized)
	}
}

func waitHoldIdle(t *testing.T, c *Controller) {
	t.Helper()
	waitFor(t, "idle after finish", func() bool {
		busy, ph := c.testState()
		return !busy && ph == phaseIdle
	})
}

// TestControllerHoldTalk finishes on release after a hold.
func TestControllerHoldTalk(t *testing.T) {
	ui := &fakeUI{clipboard: "prev", focusClass: "firefox", focusAddr: "0xabc"}
	stream := newFakeStream(loudPCM())
	c := newTestController(t, ui, stream)
	pinFinalizeMode(t, "stream")
	stx := &fakeStreamingTx{fakeTranscriber: fakeTranscriber{text: "hello world"}}
	c.buildEngine = func() (steno.Engine, error) {
		return &fakeEngine{tx: stx}, nil
	}
	var pasted string
	c.sendPasteChord = func(bool) error {
		pasted, _ = ui.ClipboardGet()
		return nil
	}
	c.HandleCommand(livecontrol.Cmd{Cmd: "press"})
	waitFor(t, "recording phase", func() bool {
		busy, ph := c.testState()
		return busy && ph == phaseRecording
	})
	time.Sleep(400 * time.Millisecond)
	c.HandleCommand(livecontrol.Cmd{Cmd: "release"})
	waitHoldIdle(t, c)
	if pasted != "hello world" {
		t.Fatalf("pasted = %q, want the hold dictation", pasted)
	}
}

// TestControllerHoldTapHandsFree keeps a quick tap recording until a second
// press and release.
func TestControllerHoldTapHandsFree(t *testing.T) {
	ui := &fakeUI{clipboard: "prev", focusClass: "firefox", focusAddr: "0xabc"}
	stream := newFakeStream(loudPCM())
	c := newTestController(t, ui, stream)
	pinFinalizeMode(t, "stream")
	stx := &fakeStreamingTx{fakeTranscriber: fakeTranscriber{text: "hello world"}}
	c.buildEngine = func() (steno.Engine, error) {
		return &fakeEngine{tx: stx}, nil
	}
	var pasted string
	c.sendPasteChord = func(bool) error {
		pasted, _ = ui.ClipboardGet()
		return nil
	}
	c.HandleCommand(livecontrol.Cmd{Cmd: "press"})
	waitFor(t, "recording phase", func() bool {
		busy, ph := c.testState()
		return busy && ph == phaseRecording
	})
	c.HandleCommand(livecontrol.Cmd{Cmd: "release"})
	time.Sleep(400 * time.Millisecond)
	busy, _ := c.testState()
	if !busy {
		t.Fatal("quick tap should have started a hands-free session")
	}
	c.HandleCommand(livecontrol.Cmd{Cmd: "press"})
	c.HandleCommand(livecontrol.Cmd{Cmd: "release"})
	waitHoldIdle(t, c)
	if pasted != "hello world" {
		t.Fatalf("pasted = %q, want the hands-free dictation", pasted)
	}
}

// TestControllerHoldReleaseDuringStartup keeps a tap hands-free even when
// capture is still starting, and ends a long hold as soon as possible.
func TestControllerHoldReleaseDuringStartup(t *testing.T) {
	ui := &fakeUI{clipboard: "prev", focusClass: "firefox", focusAddr: "0xabc"}
	stream := newFakeStream(loudPCM())
	c := newTestController(t, ui, stream)
	pinFinalizeMode(t, "stream")
	stx := &fakeStreamingTx{fakeTranscriber: fakeTranscriber{text: "hello world"}}
	c.buildEngine = func() (steno.Engine, error) {
		return &fakeEngine{tx: stx}, nil
	}
	startGate := make(chan struct{})
	c.startStream = func(context.Context, audio.Options) (captureStream, error) {
		<-startGate
		if stream == nil {
			return nil, errors.New("no fake stream")
		}
		return stream, nil
	}
	var pasted string
	c.sendPasteChord = func(bool) error {
		pasted, _ = ui.ClipboardGet()
		return nil
	}
	c.HandleCommand(livecontrol.Cmd{Cmd: "press"})
	c.HandleCommand(livecontrol.Cmd{Cmd: "release"})
	close(startGate)
	waitFor(t, "recording phase", func() bool {
		busy, ph := c.testState()
		return busy && ph == phaseRecording
	})
	// The release landed while capture was starting: the session must stay
	// hands-free instead of finishing instantly.
	time.Sleep(400 * time.Millisecond)
	busy, _ := c.testState()
	if !busy {
		t.Fatal("hands-free tap should have kept recording")
	}
	c.HandleCommand(livecontrol.Cmd{Cmd: "press"})
	c.HandleCommand(livecontrol.Cmd{Cmd: "release"})
	waitHoldIdle(t, c)
	if pasted != "hello world" {
		t.Fatalf("pasted = %q", pasted)
	}
}
