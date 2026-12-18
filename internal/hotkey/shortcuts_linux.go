//go:build linux

// App-owned global hotkey via the xdg-desktop-portal GlobalShortcuts API.
//
// Why portal and not compositor binds: the hotkey belongs to the RUNNING
// app - no key exists when steno is closed, nothing spawns/closes from a
// keypress, and the compositor handles one-time authorization. Verified
// on this machine: xdg-desktop-portal-hyprland 1.5.0 implements
// GlobalShortcuts; godbus v5 is the client.
//
// Flow (org.freedesktop.portal spec):
//
//	CreateSession(options)            → Request.Response → session_handle
//	BindShortcuts(session, shortcuts) → Request.Response → bound
//	signal Activated(session_handle)  → shortcut_id → onActivate()
//
// Request handles are deterministic paths (request/<sender>_<token>) and
// the Response signal can race the Call reply, so bus matches are
// registered BEFORE each call.
package hotkey

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	portalName   = "org.freedesktop.portal.Desktop"
	portalPath   = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	portalIface  = "org.freedesktop.portal.GlobalShortcuts"
	requestIface = "org.freedesktop.portal.Request"
)

// shortcutImpl mirrors HYPRLAND's BindShortcuts element: (s id, a{sv} data)
// - non-standard vs the freedesktop spec's (s,s,s,a{sv}); hyprland reads
// only "description" from the data map and ignores trigger preferences
// (the user binds the ID via the compositor's `global` dispatcher).
type shortcutImpl struct {
	ID   string
	Data map[string]dbus.Variant
}

// RegisterToggle registers the dictation hotkey through the portal and
// calls onActivate each time the user triggers it. Blocks forever
// servicing activation events (session dies with the process, taking the
// bind with it). Linux-only via the facade; other platforms stubbed in
// shortcuts_other.go.
func RegisterToggle(id, description, preferredTrigger string, onActivate func()) (stop func(), err error) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil, fmt.Errorf("session bus: %w", err)
	}
	obj := conn.Object(portalName, portalPath)

	sigCh := make(chan *dbus.Signal, 16)
	// Activated arrives on the session handle with this interface.
	if err := conn.AddMatchSignal(dbus.WithMatchInterface(portalIface)); err != nil {
		return nil, err
	}
	conn.Signal(sigCh)

	requestPath := func(token string) dbus.ObjectPath {
		// Spec: request/<sender-unique-name>_<token>, sender's ':' stripped
		// and '.'s replaced with '_'. Names()[0] is this connection's
		// unique name (":1.42" style), populated by the Hello handshake.
		names := conn.Names()
		if len(names) == 0 {
			return ""
		}
		sender := strings.NewReplacer(":", "", ".", "_").Replace(names[0])
		return dbus.ObjectPath(fmt.Sprintf("/org/freedesktop/portal/desktop/request/%s/%s", sender, token))
	}

	token := fmt.Sprintf("steno_%d", os.Getpid())
	token2 := token + "_bind"
	req1 := requestPath(token)
	req2 := requestPath(token2)

	// Matches MUST be on the bus before the calls: CreateSession's Response
	// can fire before the method reply returns (spec warns about exactly
	// this race - we lost signals to it once).
	for _, p := range []dbus.ObjectPath{req1, req2} {
		if p == "" {
			return nil, fmt.Errorf("no dbus unique name")
		}
		if err := conn.AddMatchSignal(
			dbus.WithMatchObjectPath(p),
			dbus.WithMatchInterface(requestIface),
		); err != nil {
			return nil, err
		}
	}

	// awaitResponse reads the pre-matched signal queue for reqPath's
	// Response. timeout: CreateSession answers instantly; BindShortcuts
	// may wait on the compositor's one-time authorization dialog.
	awaitResponse := func(reqPath dbus.ObjectPath, timeout time.Duration) (map[string]dbus.Variant, error) {
		deadline := time.After(timeout)
		for {
			select {
			case sig := <-sigCh:
				if sig.Path != reqPath || sig.Name != requestIface+".Response" {
					continue // Activated / other requests - keep waiting
				}
				if len(sig.Body) < 2 {
					return nil, fmt.Errorf("malformed portal Response")
				}
				response := sig.Body[0].(uint32)
				results, _ := sig.Body[1].(map[string]dbus.Variant)
				if response != 0 {
					return nil, fmt.Errorf("portal request denied (%d)", response)
				}
				return results, nil
			case <-deadline:
				return nil, fmt.Errorf("portal response timeout (%s)", reqPath)
			}
		}
	}

	// 1. CreateSession - options a{sv}, ONE arg (no parent_window here).
	// Both tokens required: handle_token (Request path) and
	// session_handle_token (Session path - "Missing token" without it).
	// app_id here is advisory; the router resolves the real one from the
	// systemd unit name (app-stenolive-*.scope) + stenolive.desktop.
	if err := obj.Call(portalIface+".CreateSession", 0, map[string]dbus.Variant{
		"handle_token":         dbus.MakeVariant(token),
		"session_handle_token": dbus.MakeVariant(token + "_s"),
		"app_id":               dbus.MakeVariant("stenolive"),
	}).Err; err != nil {
		return nil, fmt.Errorf("CreateSession: %w", err)
	}
	results, err := awaitResponse(req1, 5*time.Second)
	if err != nil {
		return nil, err
	}
	sh, ok := results["session_handle"]
	if !ok {
		return nil, fmt.Errorf("portal returned no session_handle")
	}
	sessionPath := dbus.ObjectPath(fmt.Sprint(sh.Value()))

	// 2. BindShortcuts - the compositor may prompt the user here, so the
	// response timeout is generous (one-time authorization).
	sc := shortcutImpl{ID: id, Data: map[string]dbus.Variant{
		"description":       dbus.MakeVariant(description),
		"preferred_trigger": dbus.MakeVariant(preferredTrigger),
	}}
	// Hyprland arg order: (session o, shortcuts a(sa{sv}), parent s, opts a{sv})
	if err := obj.Call(portalIface+".BindShortcuts", 0, sessionPath,
		[]shortcutImpl{sc}, "",
		map[string]dbus.Variant{"handle_token": dbus.MakeVariant(token2)}).Err; err != nil {
		return nil, fmt.Errorf("BindShortcuts: %w", err)
	}
	results, err = awaitResponse(req2, 90*time.Second)
	if err != nil {
		return nil, err
	}

	// 3. Service Activated events for the life of the process.
	go func() {
		for sig := range sigCh {
			if sig.Path != sessionPath || sig.Name != portalIface+".Activated" {
				continue
			}
			if len(sig.Body) > 0 {
				if sid, ok := sig.Body[0].(string); ok && sid == id {
					onActivate()
				}
			}
		}
	}()
	return func() { _ = conn.Close() }, nil
}
