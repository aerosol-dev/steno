//go:build linux

// Remote Desktop portal keyboard injection for non-Hyprland Wayland.
//
// A Wayland client cannot synthesize input into other clients, and Flatpak
// cannot use /dev/uinput. The XDG RemoteDesktop portal exposes
// NotifyKeyboardKeysym() for an approved session, which is enough to send
// the paste chord without special device access. The session is created
// lazily on the first paste and kept open for the process lifetime.
package portalinput

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"steno/config"
)

const (
	portalDest   = "org.freedesktop.portal.Desktop"
	portalPath   = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	requestIface = "org.freedesktop.portal.Request"
	sessionIface = "org.freedesktop.portal.Session"
	rdIface      = "org.freedesktop.portal.RemoteDesktop"
	rdKeyboard   = uint32(1)

	keysymControlL = 0xffe3
	keysymShiftL   = 0xffe1
	keysymV        = 0x76
)

var (
	mu     sync.Mutex
	active *remoteSession
)

type remoteSession struct {
	conn    *dbus.Conn
	session dbus.ObjectPath
}

var (
	// ErrUnavailable means the Remote Desktop portal could not provide
	// keyboard input.
	ErrUnavailable = errors.New("portalinput: unavailable")
	// ErrPermDenied means the user denied or cancelled the portal permission
	// dialog. Callers should not bypass it with a less restricted fallback.
	ErrPermDenied = errors.New("portalinput: permission denied")
	errCancelled  = errors.New("cancelled")
)

// SendPasteChord injects Ctrl+V (or Ctrl+Shift+V) through an approved
// RemoteDesktop portal session. The first call may show the desktop's
// permission dialog; later calls reuse the same session.
func SendPasteChord(terminal bool) error {
	mu.Lock()
	defer mu.Unlock()
	if active == nil {
		s, err := startSession()
		if err != nil {
			return err
		}
		active = s
	}
	if err := active.sendChord(terminal); err != nil {
		_ = active.close()
		active = nil
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return nil
}

// Close releases the active portal session. Safe to call repeatedly.
func Close() error {
	mu.Lock()
	defer mu.Unlock()
	if active == nil {
		return nil
	}
	err := active.close()
	active = nil
	return err
}

func (s *remoteSession) close() error {
	if s == nil || s.conn == nil {
		return nil
	}
	var firstErr error
	if s.session != "" {
		if err := s.conn.Object(portalDest, s.session).Call(sessionIface+".Close", 0).Err; err != nil {
			firstErr = err
		}
	}
	_ = s.conn.Close()
	s.conn = nil
	return firstErr
}

func newToken(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("steno_%s_%d_%s", prefix, os.Getpid(), hex.EncodeToString(b[:]))
}

func sessionHandle(v any) dbus.ObjectPath {
	switch x := v.(type) {
	case string:
		return dbus.ObjectPath(x)
	case dbus.ObjectPath:
		return x
	default:
		return ""
	}
}

func requestOptions(extra map[string]dbus.Variant) map[string]dbus.Variant {
	out := map[string]dbus.Variant{"handle_token": dbus.MakeVariant(newToken("req"))}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func startSession() (*remoteSession, error) {
	conn, err := dbus.SessionBusPrivate()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if err := conn.Auth(nil); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("%w: auth: %v", ErrUnavailable, err)
	}
	if err := conn.Hello(); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("%w: hello: %v", ErrUnavailable, err)
	}
	if err := conn.AddMatchSignal(
		dbus.WithMatchInterface(requestIface),
		dbus.WithMatchMember("Response"),
	); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("%w: match response: %v", ErrUnavailable, err)
	}
	signals := make(chan *dbus.Signal, 8)
	conn.Signal(signals)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	version := portalVersion(conn)
	createOpts := requestOptions(map[string]dbus.Variant{
		"session_handle_token": dbus.MakeVariant(newToken("rd")),
	})
	createRes, err := portalRequest(ctx, conn, signals, rdIface+".CreateSession", createOpts)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("%w: CreateSession: %v", ErrUnavailable, err)
	}
	sessionRaw, ok := createRes["session_handle"]
	if !ok {
		_ = conn.Close()
		return nil, fmt.Errorf("%w: CreateSession returned no session_handle", ErrUnavailable)
	}
	session := sessionHandle(sessionRaw.Value())
	if session == "" {
		_ = conn.Close()
		return nil, fmt.Errorf("%w: CreateSession returned invalid session_handle", ErrUnavailable)
	}

	selectOpts := map[string]dbus.Variant{"types": dbus.MakeVariant(rdKeyboard)}
	if version >= 2 {
		selectOpts["persist_mode"] = dbus.MakeVariant(uint32(2))
		if tok := readRestoreToken(); tok != "" {
			selectOpts["restore_token"] = dbus.MakeVariant(tok)
		}
	}
	if _, err := portalRequest(ctx, conn, signals, rdIface+".SelectDevices", session, requestOptions(selectOpts)); err != nil {
		closeSession(conn, session)
		_ = conn.Close()
		if errors.Is(err, errCancelled) {
			return nil, fmt.Errorf("%w: SelectDevices cancelled", ErrPermDenied)
		}
		return nil, fmt.Errorf("%w: SelectDevices: %v", ErrUnavailable, err)
	}
	startRes, err := portalRequest(ctx, conn, signals, rdIface+".Start", session, "", map[string]dbus.Variant{
		"handle_token": dbus.MakeVariant(newToken("start")),
	})
	if err != nil {
		closeSession(conn, session)
		_ = conn.Close()
		if errors.Is(err, errCancelled) {
			return nil, fmt.Errorf("%w: Start cancelled", ErrPermDenied)
		}
		return nil, fmt.Errorf("%w: Start: %v", ErrUnavailable, err)
	}
	devVar, hasDevices := startRes["devices"]
	dev, ok := uint32(0), false
	if hasDevices {
		dev, ok = devVar.Value().(uint32)
	}
	if !hasDevices || !ok || dev&rdKeyboard == 0 {
		closeSession(conn, session)
		_ = conn.Close()
		return nil, fmt.Errorf("%w: keyboard input permission was not granted", ErrPermDenied)
	}
	if tokVar, ok := startRes["restore_token"]; ok {
		if tok, ok := tokVar.Value().(string); ok && tok != "" {
			writeRestoreToken(tok)
		}
	}
	return &remoteSession{conn: conn, session: session}, nil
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
			if sig.Path != handle || sig.Name != requestIface+".Response" {
				continue
			}
			return decodeResponse(sig.Body)
		case <-ctx.Done():
			_ = conn.Object(portalDest, handle).Call(requestIface+".Close", 0).Err
			return nil, ctx.Err()
		}
	}
}

func decodeResponse(body []any) (map[string]dbus.Variant, error) {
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
		return nil, errCancelled
	default:
		return nil, fmt.Errorf("portal response %d", code)
	}
	results, _ := body[1].(map[string]dbus.Variant)
	if results == nil {
		results = map[string]dbus.Variant{}
	}
	return results, nil
}

func portalVersion(conn *dbus.Conn) uint32 {
	call := conn.Object(portalDest, portalPath).Call("org.freedesktop.DBus.Properties.Get", 0, rdIface, "version")
	if call.Err != nil {
		return 1
	}
	var v dbus.Variant
	if err := call.Store(&v); err != nil {
		return 1
	}
	if n, ok := v.Value().(uint32); ok && n > 0 {
		return n
	}
	return 1
}

func closeSession(conn *dbus.Conn, session dbus.ObjectPath) {
	_ = conn.Object(portalDest, session).Call(sessionIface+".Close", 0).Err
}

func (s *remoteSession) sendChord(terminal bool) error {
	if s == nil || s.conn == nil {
		return errors.New("portal session unavailable")
	}
	obj := s.conn.Object(portalDest, portalPath)
	send := func(keysym int32, pressed bool) error {
		state := uint32(0)
		if pressed {
			state = 1
		}
		return obj.Call(rdIface+".NotifyKeyboardKeysym", 0, s.session, map[string]dbus.Variant{}, keysym, state).Err
	}
	if err := send(keysymControlL, true); err != nil {
		return err
	}
	if terminal {
		if err := send(keysymShiftL, true); err != nil {
			return err
		}
	}
	if err := send(keysymV, true); err != nil {
		return err
	}
	if err := send(keysymV, false); err != nil {
		return err
	}
	if terminal {
		if err := send(keysymShiftL, false); err != nil {
			return err
		}
	}
	return send(keysymControlL, false)
}

func restoreTokenPath() string {
	dir, err := config.DefaultDataDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		return ""
	}
	return filepath.Join(dir, "portal-remote-desktop.token")
}

func readRestoreToken() string {
	p := restoreTokenPath()
	if p == "" {
		return ""
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func writeRestoreToken(token string) {
	p := restoreTokenPath()
	if p == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return
	}
	_ = os.WriteFile(p, []byte(token+"\n"), 0o600)
}
