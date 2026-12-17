// Socket control surface: newline-delimited JSON on a unix socket.
//
// Commands (client → daemon):
//   {"cmd":"start","target":{"class":"...","addr":"0x..."},"device":""}
//   {"cmd":"stop"}
//   {"cmd":"status"}
//   {"cmd":"events"}          ← subscribe this connection to the event feed
//
// Replies/events (daemon → client), one JSON object per line:
//   {"ok":true} / {"ok":false,"error":"..."}
//   {"recording":false,"engine":"parakeet"}
//   {"event":"live","text":"..."} / {"event":"elapsed","s":N}
//   {"event":"state","phase":"recording"}
//   {"event":"final","text":"...","pasted":true,"error":""}
//
// Session lifecycle is daemon-owned: closing the connection never kills a
// recording. Multiple connections may subscribe to the event feed.
package daemon

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
)

// SocketPath is the daemon control socket location.
func SocketPath() string {
	runtime := os.Getenv("XDG_RUNTIME_DIR")
	if runtime == "" {
		runtime = os.TempDir()
	}
	return filepath.Join(runtime, "steno", "daemon.sock")
}

// Serve listens on the unix socket and dispatches commands. Blocks.
func (d *Daemon) Serve(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	_ = os.Remove(path) // stale socket from a crashed daemon
	ln, err := net.Listen("unix", path)
	if err != nil {
		return fmt.Errorf("listen %s: %w", path, err)
	}
	for {
		conn, err := ln.Accept()
		if err != nil {
			return err
		}
		go d.handleConn(conn)
	}
}

func (d *Daemon) handleConn(conn net.Conn) {
	defer conn.Close()
	dec := json.NewDecoder(conn)

	for {
		var msg map[string]any
		if err := dec.Decode(&msg); err != nil {
			return // EOF or garbage: connection done
		}
		cmd, _ := msg["cmd"].(string)
		switch cmd {
		case "start":
			target := Target{}
			if t, ok := msg["target"].(map[string]any); ok {
				target.Class, _ = t["class"].(string)
				target.Addr, _ = t["addr"].(string)
			}
			device, _ := msg["device"].(string)
			if err := d.Start(target, device); err != nil {
				writeLine(conn, map[string]any{"ok": false, "error": err.Error()})
				continue
			}
			writeLine(conn, map[string]any{"ok": true})

		case "stop":
			writeLine(conn, map[string]any{"ok": true})
			d.Stop()

		case "status":
			d.mu.Lock()
			rec := d.sess != nil
			d.mu.Unlock()
			writeLine(conn, map[string]any{"recording": rec})

		case "events":
			events, unsub := d.Subscribe()
			d.dispatchConn(conn, events, unsub)
			return // this connection is now a pure event feed

		default:
			writeLine(conn, map[string]any{"ok": false, "error": "unknown cmd: " + cmd})
		}
	}
}

// dispatchConn forwards broadcast lines to one events-subscriber connection.
func (d *Daemon) dispatchConn(conn net.Conn, events chan []byte, unsub func()) {
	defer unsub()
	for line := range events {
		if _, err := conn.Write(line); err != nil {
			return
		}
	}
}

func writeLine(conn net.Conn, v any) {
	line, _ := json.Marshal(v)
	conn.Write(append(line, '\n')) //nolint:errcheck — client gone is fine
}
