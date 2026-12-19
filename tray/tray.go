// Package tray exposes the steno StatusNotifierItem on Linux desktops with
// a system tray. The dashboard stays resident while its window is hidden and
// the tray item gives left-click restore plus an Open/Quit context menu.
package tray

// Options configure the tray item callbacks and labels.
type Options struct {
	Id          string
	Title       string
	Description string
	OnActivate  func()
	OnQuit      func()
}
