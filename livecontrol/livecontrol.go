// Live control socket: newline-delimited JSON on a unix socket, owned by
// the steno-live overlay process.
//
// Why a socket and not signals: the finish gesture must cross process
// boundaries in an environment stacked with signal claimants - Wails hooks
// SIGINT/SIGTERM (tears the app down mid-work), WebKit's JavaScriptCore
// owns SIGUSR1 (its GC signal; firing it crashes GTK), glibc reserves
// SIGRTMIN/SIGRTMIN+1 (NPTL cancellation + setxid; os/signal cannot catch
// them), and delivery behavior varied with the spawn environment's signal
// masks. A socket is what every other dictation daemon uses and it is
// Windows-portable.
//
// Commands (client → overlay), one JSON object per line:
//
//	{"cmd":"start","device":""}                   begin a dictation session
//	{"cmd":"finish"}                               stop, transcribe, deliver
//	{"cmd":"toggle"}                               resident decides start/finish
//	{"cmd":"press"}                                hold-to-talk: key down
//	{"cmd":"release"}                              hold-to-talk: key up
//	{"cmd":"cancel"}                               discard the recording
//	{"cmd":"theme","theme":"light"}                switch bar colours
//	{"cmd":"reset-position"}                       return the bar to top center
//	{"cmd":"refresh-bar"}                          apply show/hide at rest
//	{"cmd":"quit"}                                 exit the overlay process
//	{"cmd":"status"}
//
// Replies: {"ok":true} / {"ok":false,"error":"..."} (+ payload fields).
//
// The handler runs on a socket goroutine and must NOT touch GTK; it only
// signals app goroutines via channels.
//
// Own package (not internal/): both the steno CLI (client) and the panel
// module (server) import it, and internal/ packages cannot cross module
// boundaries.
package livecontrol

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"steno/runtimedir"
)

// LiveSocketPath is the overlay control socket location.
func LiveSocketPath() string {
	return filepath.Join(runtimedir.Dir(), "live.sock")
}

// Cmd is one client request.
type Cmd struct {
	Cmd    string `json:"cmd"`
	Device string `json:"device,omitempty"` // start: capture device override
	H      int    `json:"h,omitempty"`      // resize: bar height probe
	Theme  string `json:"theme,omitempty"`  // theme: dark or light
}

// ListenLive serves the overlay control socket, dispatching each parsed
// command to handler; the handler's return value (nil allowed) is merged
// into the {"ok":true} reply. ok=false means another live overlay already
// owns the socket - the caller (a duplicate resident) should exit, NOT
// steal the socket. A stale socket file from a crashed overlay is detected
// (connect test) and reclaimed.
func ListenLive(handler func(c Cmd) map[string]any) (stop func(), ok bool) {
	path := LiveSocketPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return func() {}, false
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		// Socket file exists. Someone alive on the other end?
		if conn, derr := net.DialTimeout("unix", path, 300*time.Millisecond); derr == nil {
			_ = conn.Close()
			return func() {}, false // owned by a live overlay - do not steal
		}
		// Stale file from a crashed overlay: reclaim.
		_ = os.Remove(path)
		ln, err = net.Listen("unix", path)
		if err != nil {
			return func() {}, false
		}
	}
	done := make(chan struct{})
	go func() {
		<-done
		_ = ln.Close()
	}()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go handleLiveConn(conn, handler)
		}
	}()
	return func() {
		close(done)
		_ = os.Remove(path)
	}, true
}

func handleLiveConn(conn net.Conn, handler func(Cmd) map[string]any) {
	defer func() { _ = conn.Close() }()
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 4096), 4096)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var c Cmd
		if err := json.Unmarshal([]byte(line), &c); err != nil || c.Cmd == "" {
			writeLiveLine(conn, map[string]any{"ok": false, "error": "bad command"})
			continue
		}
		rep := map[string]any{"ok": true}
		for k, v := range handler(c) {
			rep[k] = v
		}
		writeLiveLine(conn, rep)
	}
}

func writeLiveLine(conn net.Conn, v any) {
	b, _ := json.Marshal(v)
	_, _ = conn.Write(append(b, '\n'))
}

// sendCommand writes one command and waits (bounded) for the reply.
func sendCommand(c Cmd) error {
	conn, err := net.DialTimeout("unix", LiveSocketPath(), time.Second)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if _, err := conn.Write(append(b, '\n')); err != nil {
		return err
	}
	sc := bufio.NewScanner(conn)
	if !sc.Scan() {
		return errors.New("no reply from overlay")
	}
	var rep struct {
		Ok    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(sc.Bytes(), &rep); err != nil {
		return err
	}
	if !rep.Ok {
		return errors.New(rep.Error)
	}
	return nil
}

// SendFinish tells a running overlay to finalize and deliver, waiting
// briefly for its ack so the toggle knows the handoff succeeded.
func SendFinish() error {
	return sendCommand(Cmd{Cmd: "finish"})
}

// SendCancel discards the running recording and hides the overlay.
func SendCancel() error {
	return sendCommand(Cmd{Cmd: "cancel"})
}

// SendToggle asks the resident to start or finish - the RESIDENT owns the
// state, so the CLI never guesses from press counts.
func SendToggle() error {
	return sendCommand(Cmd{Cmd: "toggle"})
}

// SendPress reports a hold-to-talk key down.
func SendPress() error {
	return sendCommand(Cmd{Cmd: "press"})
}

// SendRelease reports a hold-to-talk key up.
func SendRelease() error {
	return sendCommand(Cmd{Cmd: "release"})
}

// SendResize probes the bar-resize path (diagnostics for growth issues).
func SendResize(h int) error {
	return sendCommand(Cmd{Cmd: "resize", H: h})
}

// SendTheme switches the dictation bar colours. theme is the resolved
// "dark" or "light" value, not the system setting.
func SendTheme(theme string) error {
	return sendCommand(Cmd{Cmd: "theme", Theme: theme})
}

// SendResetPosition returns the dictation bar to the top center of its
// current monitor and persists that default.
func SendResetPosition() error {
	return sendCommand(Cmd{Cmd: "reset-position"})
}

// SendRefreshBar refreshes the idle visibility policy after a settings
// change (the resident rereads config).
func SendRefreshBar() error {
	return sendCommand(Cmd{Cmd: "refresh-bar"})
}

// SendQuit exits the overlay process entirely.
func SendQuit() error {
	return sendCommand(Cmd{Cmd: "quit"})
}
