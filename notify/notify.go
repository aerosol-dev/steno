// Package notify shows an OS desktop notification with action buttons.
// It is used when the dashboard is hidden to the tray and a meeting prompt
// needs to stay visible. Unsupported platforms return ErrUnsupported and
// callers keep their in-app prompt.
package notify

import "errors"

// ErrUnsupported means desktop notifications are not implemented on this OS.
var ErrUnsupported = errors.New("desktop notifications not supported")

// Action is one notification button. The ID is passed to OnAction.
type Action struct {
	ID    string
	Label string
}

// Options configures one notification. The notification stays until an
// action, dismissal, Close, or the call ends.
type Options struct {
	AppName   string
	AppIcon   string
	Title     string
	Body      string
	Actions   []Action
	OnAction  func(actionID string)
	OnDismiss func()
}

// Notification is a live notification handle. Close is safe to call more
// than once and after an action or dismissal.
type Notification interface {
	Close() error
}
