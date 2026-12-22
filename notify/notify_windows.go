//go:build windows

package notify

import (
	"strings"
	"sync"

	"steno/tray"
)

var (
	winNotifyMu      sync.Mutex
	winNotifyGen     uint64
	winNotifyCurrent func()
)

type windowsNotification struct {
	gen uint64
}

// Send shows a Windows notification-area balloon through the active steno
// tray icon, or a temporary tray icon when the calling process has none
// (the resident dictation bar). Shell balloons do not have action buttons,
// so clicking the balloon restores the dashboard, where the meeting prompt
// actions stay available. Close clears the balloon.
func windowsNotificationTitle(opts Options) string {
	title := strings.TrimSpace(opts.Title)
	if title == "" {
		title = strings.TrimSpace(opts.AppName)
	}
	if title == "" {
		title = "steno"
	}
	return title
}

func Send(opts Options) (Notification, error) {
	title := windowsNotificationTitle(opts)
	body := strings.TrimSpace(opts.Body)

	winNotifyMu.Lock()
	defer winNotifyMu.Unlock()
	if winNotifyCurrent != nil {
		winNotifyCurrent()
		winNotifyCurrent = nil
	}
	closeFn, err := tray.Notify(title, body)
	if err != nil {
		return nil, err
	}
	winNotifyGen++
	winNotifyCurrent = closeFn
	return &windowsNotification{gen: winNotifyGen}, nil
}

func (n *windowsNotification) Close() error {
	if n == nil {
		return nil
	}
	winNotifyMu.Lock()
	defer winNotifyMu.Unlock()
	if n.gen != winNotifyGen || winNotifyCurrent == nil {
		return nil
	}
	closeFn := winNotifyCurrent
	winNotifyCurrent = nil
	closeFn()
	return nil
}
