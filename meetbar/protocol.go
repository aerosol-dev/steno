package meetbar

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Private socket commands between the compact meeting bar and dashboard.
const (
	CmdStatus        = "status"
	CmdSetMicMuted   = "set-mic-muted"
	CmdStop          = "stop"
	CmdShowDashboard = "show-dashboard"
)

// Cmd is one bar request. Muted is a pointer so set-mic-muted must carry an
// explicit boolean instead of silently unmuting a missing field.
type Cmd struct {
	Cmd   string `json:"cmd"`
	Muted *bool  `json:"muted,omitempty"`
}

// Reply is one socket response. State is included by status and by state
// changing commands so the bar can update immediately.
type Reply struct {
	Ok    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	State *State `json:"state,omitempty"`
}

// ErrUnknownCommand is returned when a socket line names an unsupported
// command.
var ErrUnknownCommand = errors.New("unknown command")

// SocketPath is the private meeting bar control socket location.
func SocketPath() string {
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		runtimeDir = os.TempDir()
	}
	return filepath.Join(runtimeDir, "steno", "meetbar.sock")
}

// ParseCmd decodes and validates one newline-delimited command.
func ParseCmd(line []byte) (Cmd, error) {
	var c Cmd
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimSpace(line)))
	if err := dec.Decode(&c); err != nil {
		return Cmd{}, errors.New("bad command")
	}
	c.Cmd = strings.TrimSpace(c.Cmd)
	switch c.Cmd {
	case CmdStatus, CmdSetMicMuted, CmdStop, CmdShowDashboard:
	default:
		return Cmd{}, ErrUnknownCommand
	}
	if c.Cmd == CmdSetMicMuted && c.Muted == nil {
		return Cmd{}, errors.New("muted required")
	}
	return c, nil
}

// Listen serves the private meeting bar socket. Like livecontrol, a live
// owner on the same path makes Listen return ok=false, while a stale
// socket from a crashed dashboard is reclaimed.
func Listen(handler func(Cmd) Reply) (stop func(), ok bool) {
	path := SocketPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return func() {}, false
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		if conn, derr := net.DialTimeout("unix", path, 300*time.Millisecond); derr == nil {
			_ = conn.Close()
			return func() {}, false
		}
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
			go handleConn(conn, handler)
		}
	}()
	return func() {
		close(done)
		_ = os.Remove(path)
	}, true
}

func handleConn(conn net.Conn, handler func(Cmd) Reply) {
	defer func() { _ = conn.Close() }()
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 4096), 4096)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		c, err := ParseCmd([]byte(line))
		if err != nil {
			writeReply(conn, Reply{Ok: false, Error: err.Error()})
			continue
		}
		if handler == nil {
			writeReply(conn, Reply{Ok: false, Error: "no handler"})
			continue
		}
		writeReply(conn, handler(c))
	}
}

func writeReply(conn net.Conn, rep Reply) {
	b, _ := json.Marshal(rep)
	_, _ = conn.Write(append(b, '\n'))
}

// Call sends one command and waits for its reply. A returned error includes
// server-side ok=false errors, so callers can treat any error as failure.
func Call(c Cmd) (Reply, error) {
	conn, err := net.DialTimeout("unix", SocketPath(), time.Second)
	if err != nil {
		return Reply{}, err
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	b, err := json.Marshal(c)
	if err != nil {
		return Reply{}, err
	}
	if _, err := conn.Write(append(b, '\n')); err != nil {
		return Reply{}, err
	}
	sc := bufio.NewScanner(conn)
	if !sc.Scan() {
		return Reply{}, errors.New("no reply from dashboard")
	}
	var rep Reply
	if err := json.Unmarshal(sc.Bytes(), &rep); err != nil {
		return Reply{}, err
	}
	if !rep.Ok {
		msg := rep.Error
		if msg == "" {
			msg = "command failed"
		}
		return rep, errors.New(msg)
	}
	return rep, nil
}

// Status returns the latest dashboard meeting bar state.
func Status() (State, error) {
	rep, err := Call(Cmd{Cmd: CmdStatus})
	if err != nil {
		return State{}, err
	}
	if rep.State == nil {
		return State{}, errors.New("no meeting state in reply")
	}
	return *rep.State, nil
}

// SetMicMuted asks the dashboard to mute or unmute only steno's mic channel.
func SetMicMuted(muted bool) (State, error) {
	rep, err := Call(Cmd{Cmd: CmdSetMicMuted, Muted: &muted})
	if err != nil {
		return State{}, err
	}
	if rep.State == nil {
		return State{}, errors.New("no meeting state in reply")
	}
	return *rep.State, nil
}

// Stop asks the dashboard to stop and save the active meeting asynchronously.
func Stop() (State, error) {
	rep, err := Call(Cmd{Cmd: CmdStop})
	if err != nil {
		return State{}, err
	}
	if rep.State == nil {
		return State{}, errors.New("no meeting state in reply")
	}
	return *rep.State, nil
}

// ShowDashboard asks the dashboard to reveal and focus its main window.
func ShowDashboard() error {
	_, err := Call(Cmd{Cmd: CmdShowDashboard})
	return err
}
