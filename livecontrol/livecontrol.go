// Live control socket: newline-delimited JSON on a unix socket, owned by
// the steno-live overlay process.
//
// Why a socket and not signals: the finish gesture must cross process
// boundaries in an environment stacked with signal claimants — Wails hooks
// SIGINT/SIGTERM (tears the app down mid-work), WebKit's JavaScriptCore
// owns SIGUSR1 (its GC signal; firing it crashes GTK), glibc reserves
// SIGRTMIN/SIGRTMIN+1 (NPTL cancellation + setxid; os/signal cannot catch
// them), and delivery behavior varied with the spawn environment's signal
// masks. A socket is what every other dictation daemon uses — including
// our own stenod — and it is Windows-portable. The direct-signal path
// (StopOverlayChild, signal 36) remains as a fallback only.
//
// Commands (client → overlay), one JSON object per line:
//
//	{"cmd":"finish"}   stop capture, transcribe, deliver, exit
//	{"cmd":"cancel"}   discard the recording and exit (reserved)
//	{"cmd":"status"}   (reserved)
//
// Replies: {"ok":true} / {"ok":false,"error":"..."}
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
)

// LiveSocketPath is the overlay control socket location.
func LiveSocketPath() string {
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		runtimeDir = os.TempDir()
	}
	return filepath.Join(runtimeDir, "steno", "live.sock")
}

// ListenLive serves the overlay control socket, dispatching each parsed
// command to handler. The returned stop func closes the listener and
// removes the socket file. If the socket cannot be opened (e.g. a stale
// bind conflict), ListenLive returns a no-op stop and clients fall back
// to the signal path.
func ListenLive(handler func(cmd string)) (stop func()) {
	path := LiveSocketPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return func() {}
	}
	_ = os.Remove(path) // stale socket from a crashed overlay
	ln, err := net.Listen("unix", path)
	if err != nil {
		return func() {}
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
	}
}

func handleLiveConn(conn net.Conn, handler func(cmd string)) {
	defer conn.Close()
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 4096), 4096)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req struct {
			Cmd string `json:"cmd"`
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil || req.Cmd == "" {
			writeLiveLine(conn, map[string]any{"ok": false, "error": "bad command"})
			continue
		}
		handler(req.Cmd)
		writeLiveLine(conn, map[string]any{"ok": true})
	}
}

func writeLiveLine(conn net.Conn, v any) {
	b, _ := json.Marshal(v)
	_, _ = conn.Write(append(b, '\n'))
}

// SendFinish tells a running overlay to finalize and deliver, waiting
// briefly for its ack so the toggle knows the handoff succeeded.
func SendFinish() error {
	conn, err := net.DialTimeout("unix", LiveSocketPath(), time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := conn.Write([]byte(`{"cmd":"finish"}` + "\n")); err != nil {
		return err
	}
	sc := bufio.NewScanner(conn)
	if !sc.Scan() {
		return errors.New("no ack from overlay")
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
