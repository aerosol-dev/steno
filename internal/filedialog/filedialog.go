// Package filedialog opens a native save dialog for exported files.
//
// On Linux the XDG desktop portal's FileChooser interface lets the running
// desktop choose its own dialog (GTK on GNOME, Qt/Dolphin-style on KDE, etc.)
// and keeps Flatpak file access least-privileged. When the portal is not
// available callers can fall back to their toolkit dialog.
package filedialog

import "errors"

// ErrCancelled means the user dismissed the dialog.
var ErrCancelled = errors.New("filedialog: cancelled")

// ErrUnavailable means the platform portal/dialog service is unavailable;
// callers may fall back to another dialog implementation.
var ErrUnavailable = errors.New("filedialog: portal unavailable")

// Filter restricts/selects the suggested file type.
type Filter struct {
	Name    string
	Pattern string
}

// Options configures a save dialog.
type Options struct {
	Title       string
	DefaultName string
	Filters     []Filter
}
