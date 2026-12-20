//go:build linux

// Global Shortcuts portal runtime hotkey backend for non-Hyprland Wayland
// and portal-capable X11 desktops. The portal owns the shortcut and emits
// Activated while the app's session is open.
package hotkey

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"
)

const (
	portalDest      = "org.freedesktop.portal.Desktop"
	portalPath      = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	portalReqIface  = "org.freedesktop.portal.Request"
	portalSessIface = "org.freedesktop.portal.Session"
	portalGsIface   = "org.freedesktop.portal.GlobalShortcuts"
	shortcutID      = "dictation"
)

type portalShortcut struct {
	ID      string
	Options map[string]dbus.Variant
}

type portalBinding struct {
	conn    *dbus.Conn
	session dbus.ObjectPath
	signals chan *dbus.Signal
	done    chan struct{}
	once    sync.Once
}

func (b *portalBinding) Close() error {
	if b == nil {
		return nil
	}
	var err error
	b.once.Do(func() {
		close(b.done)
		if b.session != "" && b.conn != nil {
			err = b.conn.Object(portalDest, b.session).Call(portalSessIface+".Close", 0).Err
		}
		if b.conn != nil {
			_ = b.conn.Close()
		}
	})
	return err
}

func (b *portalBinding) listen(onTrigger func()) {
	for {
		select {
		case <-b.done:
			return
		case sig, ok := <-b.signals:
			if !ok || sig == nil {
				return
			}
			if sig.Name != portalGsIface+".Activated" || len(sig.Body) < 2 {
				continue
			}
			if !sameSession(sig.Body[0], b.session) {
				continue
			}
			id, _ := sig.Body[1].(string)
			if id != shortcutID || onTrigger == nil {
				continue
			}
			go onTrigger()
		}
	}
}

func portalKeyName(token string) string {
	switch strings.ToUpper(token) {
	case "RETURN", "ENTER":
		return "Return"
	case "ESC", "ESCAPE":
		return "Escape"
	case "SPACE":
		return "space"
	case "TAB":
		return "Tab"
	case "BACKSPACE":
		return "BackSpace"
	case "DELETE":
		return "Delete"
	case "INSERT":
		return "Insert"
	case "HOME":
		return "Home"
	case "END":
		return "End"
	case "PAGEUP", "PAGE_UP":
		return "Prior"
	case "PAGEDOWN", "PAGE_DOWN":
		return "Next"
	case "LEFT":
		return "Left"
	case "RIGHT":
		return "Right"
	case "UP":
		return "Up"
	case "DOWN":
		return "Down"
	}
	if len(token) == 1 {
		return strings.ToLower(token)
	}
	return token
}

func portalTrigger(p Parsed) string {
	parts := make([]string, 0, len(p))
	for i, tok := range p {
		if i == len(p)-1 {
			parts = append(parts, portalKeyName(tok))
			continue
		}
		switch strings.ToUpper(tok) {
		case "SUPER":
			parts = append(parts, "LOGO")
		case "CTRL":
			parts = append(parts, "CTRL")
		case "ALT":
			parts = append(parts, "ALT")
		case "SHIFT":
			parts = append(parts, "SHIFT")
		default:
			parts = append(parts, strings.ToUpper(tok))
		}
	}
	return strings.Join(parts, "+")
}

func newPortalToken(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("steno_%s_%d_%s", prefix, os.Getpid(), hex.EncodeToString(b[:]))
}

func portalRequest(ctx context.Context, conn *dbus.Conn, signals <-chan *dbus.Signal, method string, args ...any) (map[string]dbus.Variant, error) {
	call := conn.Object(portalDest, portalPath).Call(method, 0, args...)
	if call.Err != nil {
		return nil, call.Err
	}
	var handle dbus.ObjectPath
	if err := call.Store(&handle); err != nil {
		return nil, fmt.Errorf("request handle: %w", err)
	}
	if handle == "" {
		return nil, errors.New("portal returned empty request handle")
	}
	for {
		select {
		case sig, ok := <-signals:
			if !ok || sig == nil {
				return nil, errors.New("portal response channel closed")
			}
			if sig.Path != handle || sig.Name != portalReqIface+".Response" {
				continue
			}
			return decodePortalResponse(sig.Body)
		case <-ctx.Done():
			_ = conn.Object(portalDest, handle).Call(portalReqIface+".Close", 0).Err
			return nil, ctx.Err()
		}
	}
}

func decodePortalResponse(body []any) (map[string]dbus.Variant, error) {
	if len(body) < 2 {
		return nil, errors.New("malformed portal response")
	}
	code, ok := body[0].(uint32)
	if !ok {
		return nil, errors.New("invalid portal response code")
	}
	switch code {
	case 0:
	case 1:
		return nil, errors.New("cancelled")
	default:
		return nil, fmt.Errorf("portal response %d", code)
	}
	results, _ := body[1].(map[string]dbus.Variant)
	if results == nil {
		results = map[string]dbus.Variant{}
	}
	return results, nil
}

func sameSession(v any, want dbus.ObjectPath) bool {
	switch x := v.(type) {
	case dbus.ObjectPath:
		return x == want
	case string:
		return dbus.ObjectPath(x) == want
	default:
		return false
	}
}

func portalShortcutBound(results map[string]dbus.Variant, id string) bool {
	v, ok := results["shortcuts"]
	if !ok {
		return false
	}
	return hasShortcutID(reflect.ValueOf(v.Value()), id)
}

func hasShortcutID(rv reflect.Value, id string) bool {
	if !rv.IsValid() {
		return false
	}
	if rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return false
		}
		return hasShortcutID(rv.Elem(), id)
	}
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return false
	}
	for i := 0; i < rv.Len(); i++ {
		item := rv.Index(i)
		if item.Kind() == reflect.Interface && !item.IsNil() {
			item = item.Elem()
		}
		switch item.Kind() {
		case reflect.Struct:
			if item.NumField() > 0 && item.Field(0).Kind() == reflect.String && item.Field(0).String() == id {
				return true
			}
		case reflect.Slice, reflect.Array:
			if item.Len() > 0 {
				first := item.Index(0)
				if first.Kind() == reflect.Interface && !first.IsNil() {
					first = first.Elem()
				}
				if first.Kind() == reflect.String && first.String() == id {
					return true
				}
			}
		}
	}
	return false
}

func bindPortalGlobalShortcut(ctx context.Context, p Parsed, onTrigger func()) (Binding, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	conn, err := dbus.SessionBusPrivate()
	if err != nil {
		return nil, fmt.Errorf("portal unavailable: %w", err)
	}
	if err := conn.Auth(nil); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("portal auth: %w", err)
	}
	if err := conn.Hello(); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("portal hello: %w", err)
	}
	for _, match := range []dbus.MatchOption{
		dbus.WithMatchInterface(portalReqIface),
		dbus.WithMatchInterface(portalGsIface),
	} {
		if err := conn.AddMatchSignal(match); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("portal match signal: %w", err)
		}
	}
	signals := make(chan *dbus.Signal, 32)
	conn.Signal(signals)

	createOpts := map[string]dbus.Variant{
		"handle_token":         dbus.MakeVariant(newPortalToken("req")),
		"session_handle_token": dbus.MakeVariant(newPortalToken("gs")),
	}
	createRes, err := portalRequest(ctx, conn, signals, portalGsIface+".CreateSession", createOpts)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("GlobalShortcuts CreateSession: %w", err)
	}
	sessionVar, ok := createRes["session_handle"]
	if !ok {
		_ = conn.Close()
		return nil, errors.New("GlobalShortcuts CreateSession returned no session_handle")
	}
	var session dbus.ObjectPath
	switch x := sessionVar.Value().(type) {
	case string:
		session = dbus.ObjectPath(x)
	case dbus.ObjectPath:
		session = x
	}
	if session == "" {
		_ = conn.Close()
		return nil, errors.New("GlobalShortcuts CreateSession returned invalid session_handle")
	}

	shortcuts := []portalShortcut{{
		ID: shortcutID,
		Options: map[string]dbus.Variant{
			"description":       dbus.MakeVariant("Start or stop dictation"),
			"preferred_trigger": dbus.MakeVariant(portalTrigger(p)),
		},
	}}
	bindOpts := map[string]dbus.Variant{
		"handle_token": dbus.MakeVariant(newPortalToken("req")),
	}
	bindRes, err := portalRequest(ctx, conn, signals, portalGsIface+".BindShortcuts",
		session, shortcuts, "", bindOpts)
	if err != nil {
		_ = conn.Object(portalDest, session).Call(portalSessIface+".Close", 0).Err
		_ = conn.Close()
		return nil, fmt.Errorf("GlobalShortcuts BindShortcuts: %w", err)
	}
	if !portalShortcutBound(bindRes, shortcutID) {
		_ = conn.Object(portalDest, session).Call(portalSessIface+".Close", 0).Err
		_ = conn.Close()
		return nil, errors.New("GlobalShortcuts BindShortcuts bound no shortcut")
	}

	b := &portalBinding{
		conn:    conn,
		session: session,
		signals: signals,
		done:    make(chan struct{}),
	}
	go b.listen(onTrigger)
	return b, nil
}
