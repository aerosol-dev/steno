//go:build linux

package notify

import (
	"sync"

	"github.com/godbus/dbus/v5"
)

const (
	notifyIface = "org.freedesktop.Notifications"
	notifyPath  = dbus.ObjectPath("/org/freedesktop/Notifications")
	notifyDest  = "org.freedesktop.Notifications"
)

type notification struct {
	mu     sync.Mutex
	conn   *dbus.Conn
	id     uint32
	closed bool
	once   sync.Once
}

func (n *notification) closeConn() {
	n.once.Do(func() {
		if n.conn != nil {
			_ = n.conn.Close()
		}
	})
}

// Send calls org.freedesktop.Notifications.Notify with action buttons and
// listens for ActionInvoked / NotificationClosed for this notification ID.
func Send(opts Options) (Notification, error) {
	conn, err := dbus.SessionBusPrivate()
	if err != nil {
		return nil, err
	}
	if err := conn.Auth(nil); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.Hello(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	for _, member := range []string{"ActionInvoked", "NotificationClosed"} {
		if err := conn.AddMatchSignal(
			dbus.WithMatchInterface(notifyIface),
			dbus.WithMatchMember(member),
		); err != nil {
			_ = conn.Close()
			return nil, err
		}
	}
	signals := make(chan *dbus.Signal, 16)
	conn.Signal(signals)

	actions := make([]string, 0, len(opts.Actions)*2)
	for _, a := range opts.Actions {
		actions = append(actions, a.ID, a.Label)
	}
	appName := opts.AppName
	if appName == "" {
		appName = "steno"
	}
	obj := conn.Object(notifyDest, notifyPath)
	call := obj.Call(notifyIface+".Notify", 0,
		appName,
		uint32(0),
		opts.AppIcon,
		opts.Title,
		opts.Body,
		actions,
		map[string]dbus.Variant{},
		int32(0), // never expire; closed by action, dismiss or call end
	)
	if call.Err != nil {
		_ = conn.Close()
		return nil, call.Err
	}
	var id uint32
	if err := call.Store(&id); err != nil {
		_ = conn.Close()
		return nil, err
	}
	n := &notification{conn: conn, id: id}
	go n.listen(signals, opts)
	return n, nil
}

func (n *notification) listen(signals chan *dbus.Signal, opts Options) {
	defer n.closeConn()
	for sig := range signals {
		if sig == nil || len(sig.Body) < 2 {
			continue
		}
		id, ok := sig.Body[0].(uint32)
		if !ok || id != n.id {
			continue
		}
		switch sig.Name {
		case notifyIface + ".ActionInvoked":
			action, _ := sig.Body[1].(string)
			n.mu.Lock()
			if n.closed {
				n.mu.Unlock()
				return
			}
			n.closed = true
			n.mu.Unlock()
			if opts.OnAction != nil {
				go opts.OnAction(action)
			}
			return
		case notifyIface + ".NotificationClosed":
			reason, _ := sig.Body[1].(uint32)
			n.mu.Lock()
			if n.closed {
				n.mu.Unlock()
				return
			}
			n.closed = true
			n.mu.Unlock()
			if reason == 2 && opts.OnDismiss != nil {
				go opts.OnDismiss()
			}
			return
		}
	}
}

// Close removes the notification from the desktop. A notification already
// acted on or dismissed is a no-op.
func (n *notification) Close() error {
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return nil
	}
	n.closed = true
	conn := n.conn
	id := n.id
	n.mu.Unlock()
	err := conn.Object(notifyDest, notifyPath).Call(notifyIface+".CloseNotification", 0, id).Err
	n.closeConn()
	return err
}
