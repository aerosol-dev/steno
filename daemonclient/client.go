// Package daemonclient is the client for the stenod control socket.
// Shared by the steno CLI (toggle) and the Wails overlay (view).
//
// Design notes: commands are short-lived request/response connections; the
// event feed is one long-lived connection parsed into a channel. The
// daemon owns session lifecycle - closing any connection never stops a
// recording.
package daemonclient

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"
)

// Target mirrors daemon.Target for callers.
type Target struct {
	Class string `json:"class"`
	Addr  string `json:"addr"`
}

func SocketPath() string {
	runtime := os.Getenv("XDG_RUNTIME_DIR")
	if runtime == "" {
		runtime = os.TempDir()
	}
	return filepath.Join(runtime, "steno", "daemon.sock")
}

// ErrDaemonDown is returned when the control socket is absent - the daemon
// is not running. Callers typically fall back to the batch flow.
var ErrDaemonDown = errors.New("steno daemon not running")

func dial() (net.Conn, error) {
	path := SocketPath()
	if _, err := os.Stat(path); err != nil {
		return nil, ErrDaemonDown
	}
	conn, err := net.Dial("unix", path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDaemonDown, err)
	}
	return conn, nil
}

func request(v map[string]any) (map[string]any, error) {
	conn, err := dial()
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()

	line, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	conn.SetDeadline(time.Now().Add(5 * time.Second)) //nolint:errcheck
	if _, err := conn.Write(append(line, '\n')); err != nil {
		return nil, err
	}
	reader := bufio.NewReader(conn)
	respLine, err := reader.ReadString('\n')
	if err != nil {
		return nil, err
	}
	var resp map[string]any
	if err := json.Unmarshal([]byte(respLine), &resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// Status reports whether a recording session is live.
func Status() (bool, error) {
	resp, err := request(map[string]any{"cmd": "status"})
	if err != nil {
		return false, err
	}
	rec, _ := resp["recording"].(bool)
	return rec, nil
}

// Start begins a dictation session toward the given target.
func Start(target Target, device string) error {
	_, err := request(map[string]any{
		"cmd":    "start",
		"target": target,
		"device": device,
	})
	return err
}

// Stop requests the daemon to finalize: full decode + paste into target.
// Finalization is asynchronous - subscribe to Events for the "final".
func Stop() error {
	_, err := request(map[string]any{"cmd": "stop"})
	return err
}

// Subscribe opens a long-lived event feed connection.
// The returned cancel func closes the feed; the channel drains on cancel.
func Subscribe() (<-chan map[string]any, func(), error) {
	conn, err := dial()
	if err != nil {
		return nil, nil, err
	}
	line, _ := json.Marshal(map[string]any{"cmd": "events"})
	if _, err := conn.Write(append(line, '\n')); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}

	ch := make(chan map[string]any, 64)
	done := make(chan struct{})
	go func() {
		defer close(ch)
		defer func() { _ = conn.Close() }()
		defer close(done)
		scanner := bufio.NewScanner(conn)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			var m map[string]any
			if json.Unmarshal(scanner.Bytes(), &m) == nil {
				select {
				case ch <- m:
				default: // drop if the UI is slow; the daemon keeps recording
				}
			}
		}
	}()
	return ch, func() { close(done) }, nil
}

// Recording runs a status probe with a short timeout - convenience for
// "is the daemon up" checks that must never hang the caller.
func Recording() (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	type res struct {
		rec bool
		err error
	}
	ch := make(chan res, 1)
	go func() {
		ok, err := Status()
		ch <- res{ok, err}
	}()
	select {
	case r := <-ch:
		return r.rec, r.err
	case <-ctx.Done():
		return false, ctx.Err()
	}
}
