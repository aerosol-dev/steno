// Package hyprland talks to the Hyprland compositor over its IPC sockets
// (.socket.sock for requests, .socket2.sock for events) instead of spawning
// hyprctl processes.
//
// Why: hyprctl is a host binary that must exist in PATH and costs a process
// spawn per call. That blocks Flatpak packaging (host binaries are not
// visible in the sandbox) and adds latency to focus, geometry and paste
// chord operations. The sockets are the actual protocol hyprctl speaks.
//
// The Linux client lives in client_linux.go. Other OSes get stubs returning
// ErrUnsupported so the package still cross-compiles.
package hyprland

import "errors"

var (
	// ErrNotRunning means no live Hyprland instance socket was found.
	ErrNotRunning = errors.New("hyprland: no running instance (no IPC socket)")
	// ErrUnsupported means Hyprland IPC is not available on this OS.
	ErrUnsupported = errors.New("hyprland: IPC is only available on Linux")
)

// Window is the subset of `j/activewindow` fields steno uses.
type Window struct {
	Address string `json:"address"`
	Class   string `json:"class"`
	Title   string `json:"title"`
	At      [2]int `json:"at"`
	Size    [2]int `json:"size"`
}

// Monitor is the subset of `j/monitors` fields steno uses.
type Monitor struct {
	ID      int     `json:"id"`
	Name    string  `json:"name"`
	X       int     `json:"x"`
	Y       int     `json:"y"`
	Width   int     `json:"width"`
	Height  int     `json:"height"`
	Scale   float64 `json:"scale"`
	Focused bool    `json:"focused"`
}

// ClientWindow is the subset of `j/clients` fields steno uses (window
// geometry for choosing the monitor the bar should sit on).
type ClientWindow struct {
	Address      string `json:"address"`
	Class        string `json:"class"`
	InitialClass string `json:"initialClass"`
	Title        string `json:"title"`
	PID          int    `json:"pid"`
	Mapped       bool   `json:"mapped"`
	Hidden       bool   `json:"hidden"`
	Visible      bool   `json:"visible"`
	At           [2]int `json:"at"`
	Size         [2]int `json:"size"`
}

// Version is the subset of `j/version` fields.
type Version struct {
	Branch  string `json:"branch"`
	Commit  string `json:"commit"`
	Version string `json:"version"`
}

// Binding is the subset of `j/binds` fields used to find and clean up
// runtime binds (key combination + description).
type Binding struct {
	Key         string `json:"key"`
	ModMask     int    `json:"modmask"`
	Submap      string `json:"submap"`
	Description string `json:"description"`
}
