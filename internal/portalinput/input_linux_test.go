//go:build linux

package portalinput

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"steno/config"
)

func TestDecodeResponse(t *testing.T) {
	res, err := decodeResponse([]any{uint32(0), map[string]dbus.Variant{"devices": dbus.MakeVariant(uint32(1))}})
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := res["devices"].Value().(uint32); !ok || got != 1 {
		t.Fatalf("devices = %#v", res["devices"].Value())
	}
	if _, err := decodeResponse([]any{uint32(1), map[string]dbus.Variant{}}); err == nil || err.Error() != "cancelled" {
		t.Fatalf("cancel err = %v", err)
	}
	if _, err := decodeResponse([]any{[]byte("bad"), map[string]dbus.Variant{}}); err == nil {
		t.Fatal("expected malformed code error")
	}
}

type fakeRDRequest struct{}

func (fakeRDRequest) Close() *dbus.Error { return nil }

type fakeRDSession struct {
	svc *fakeRDService
}

func (s *fakeRDSession) Close() *dbus.Error {
	s.svc.mu.Lock()
	s.svc.sessionClosed = true
	s.svc.mu.Unlock()
	return nil
}

type rdCall struct {
	keysym int32
	state  uint32
}

type fakeRDService struct {
	conn          *dbus.Conn
	mu            sync.Mutex
	next          int
	selected      []map[string]dbus.Variant
	notifies      []rdCall
	sessionClosed bool
	denyStart     bool
}

type fakeRDProps struct{ svc *fakeRDService }

func (p *fakeRDProps) Get(iface, name string) (dbus.Variant, *dbus.Error) {
	if name == "version" {
		return dbus.MakeVariant(uint32(2)), nil
	}
	return dbus.MakeVariant(uint32(0)), nil
}

func startFakeRD(t *testing.T) *fakeRDService {
	t.Helper()
	conn, err := dbus.SessionBusPrivate()
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Auth(nil); err != nil {
		t.Fatal(err)
	}
	if err := conn.Hello(); err != nil {
		t.Fatal(err)
	}
	reply, err := conn.RequestName("org.freedesktop.portal.Desktop", dbus.NameFlagDoNotQueue)
	if err != nil {
		t.Fatal(err)
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("portal name reply = %v", reply)
	}
	svc := &fakeRDService{conn: conn}
	if err := conn.Export(svc, portalPath, rdIface); err != nil {
		t.Fatal(err)
	}
	if err := conn.Export(&fakeRDProps{svc: svc}, portalPath, "org.freedesktop.DBus.Properties"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return svc
}

func (p *fakeRDService) nextPath(prefix string) dbus.ObjectPath {
	p.mu.Lock()
	p.next++
	n := p.next
	p.mu.Unlock()
	return dbus.ObjectPath(fmt.Sprintf("/org/freedesktop/portal/desktop/%s/test/%d", prefix, n))
}

func (p *fakeRDService) emitResponse(handle dbus.ObjectPath, results map[string]dbus.Variant) {
	go func() {
		time.Sleep(5 * time.Millisecond)
		_ = p.conn.Emit(handle, requestIface+".Response", uint32(0), results)
	}()
}

func (p *fakeRDService) CreateSession(options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	handle := p.nextPath("request")
	session := p.nextPath("session")
	if err := p.conn.Export(fakeRDRequest{}, handle, requestIface); err != nil {
		return "", dbus.MakeFailedError(err)
	}
	if err := p.conn.Export(&fakeRDSession{svc: p}, session, sessionIface); err != nil {
		return "", dbus.MakeFailedError(err)
	}
	p.emitResponse(handle, map[string]dbus.Variant{
		"session_handle": dbus.MakeVariant(string(session)),
	})
	return handle, nil
}

func (p *fakeRDService) SelectDevices(session dbus.ObjectPath, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	handle := p.nextPath("request")
	if err := p.conn.Export(fakeRDRequest{}, handle, requestIface); err != nil {
		return "", dbus.MakeFailedError(err)
	}
	p.mu.Lock()
	p.selected = append(p.selected, options)
	p.mu.Unlock()
	p.emitResponse(handle, map[string]dbus.Variant{})
	return handle, nil
}

func (p *fakeRDService) Start(session dbus.ObjectPath, parent string, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	handle := p.nextPath("request")
	if err := p.conn.Export(fakeRDRequest{}, handle, requestIface); err != nil {
		return "", dbus.MakeFailedError(err)
	}
	if p.denyStart {
		go func() {
			time.Sleep(5 * time.Millisecond)
			_ = p.conn.Emit(handle, requestIface+".Response", uint32(1), map[string]dbus.Variant{})
		}()
		return handle, nil
	}
	p.emitResponse(handle, map[string]dbus.Variant{
		"devices":       dbus.MakeVariant(uint32(1)),
		"restore_token": dbus.MakeVariant("tok-1"),
	})
	return handle, nil
}

func (p *fakeRDService) NotifyKeyboardKeysym(session dbus.ObjectPath, options map[string]dbus.Variant, keysym int32, state uint32) *dbus.Error {
	p.mu.Lock()
	p.notifies = append(p.notifies, rdCall{keysym: keysym, state: state})
	p.mu.Unlock()
	return nil
}

func TestRemoteDesktopPortalFlow(t *testing.T) {
	if os.Getenv("STENO_PORTAL_TEST") == "" {
		t.Skip("set STENO_PORTAL_TEST=1 under dbus-run-session")
	}
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	_ = Close()
	defer func() { _ = Close() }()
	svc := startFakeRD(t)

	if err := SendPasteChord(false); err != nil {
		t.Fatal(err)
	}
	svc.mu.Lock()
	if len(svc.selected) != 1 {
		svc.mu.Unlock()
		t.Fatalf("SelectDevices calls = %d, want 1", len(svc.selected))
	}
	sel := svc.selected[0]
	if sel["types"].Value().(uint32) != 1 {
		svc.mu.Unlock()
		t.Fatalf("types = %#v, want keyboard bit 1", sel["types"].Value())
	}
	if sel["persist_mode"].Value().(uint32) != 2 {
		svc.mu.Unlock()
		t.Fatalf("persist_mode missing, got %#v", sel)
	}
	got := append([]rdCall(nil), svc.notifies...)
	svc.mu.Unlock()
	want := []rdCall{
		{keysymControlL, 1},
		{keysymV, 1},
		{keysymV, 0},
		{keysymControlL, 0},
	}
	compareNotifies(t, got, want)

	// Token is saved in the XDG data dir so a restart can restore permission.
	tokPath, _ := config.DefaultDataDir()
	tokPath = filepath.Join(tokPath, "portal-remote-desktop.token")
	b, err := os.ReadFile(tokPath)
	if err != nil || strings.TrimSpace(string(b)) != "tok-1" {
		t.Fatalf("restore token file = %q, err=%v", string(b), err)
	}

	// A second send reuses the approved session (no new SelectDevices/Start)
	// and uses Shift for a terminal.
	if err := SendPasteChord(true); err != nil {
		t.Fatal(err)
	}
	svc.mu.Lock()
	if len(svc.selected) != 1 {
		svc.mu.Unlock()
		t.Fatalf("second call re-created session, SelectDevices = %d", len(svc.selected))
	}
	got = append([]rdCall(nil), svc.notifies...)
	svc.mu.Unlock()
	want = append(want,
		rdCall{keysymControlL, 1},
		rdCall{keysymShiftL, 1},
		rdCall{keysymV, 1},
		rdCall{keysymV, 0},
		rdCall{keysymShiftL, 0},
		rdCall{keysymControlL, 0},
	)
	compareNotifies(t, got, want)

	if err := Close(); err != nil {
		t.Fatal(err)
	}
	svc.mu.Lock()
	closed := svc.sessionClosed
	svc.mu.Unlock()
	if !closed {
		t.Fatal("Session.Close was not called")
	}

	// A fresh process session reuses the saved restore token.
	if err := SendPasteChord(false); err != nil {
		t.Fatal(err)
	}
	svc.mu.Lock()
	if len(svc.selected) != 2 {
		svc.mu.Unlock()
		t.Fatalf("restore attempt SelectDevices calls = %d, want 2", len(svc.selected))
	}
	restoreTok, _ := svc.selected[1]["restore_token"].Value().(string)
	svc.mu.Unlock()
	if restoreTok != "tok-1" {
		t.Fatalf("restore_token = %q, want tok-1", restoreTok)
	}
}

func TestRemoteDesktopPortalDeniedStart(t *testing.T) {
	if os.Getenv("STENO_PORTAL_TEST") == "" {
		t.Skip("set STENO_PORTAL_TEST=1 under dbus-run-session")
	}
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	_ = Close()
	defer func() { _ = Close() }()
	svc := startFakeRD(t)
	svc.denyStart = true
	err := SendPasteChord(false)
	if err == nil || !errors.Is(err, ErrPermDenied) || !strings.Contains(err.Error(), "Start cancelled") {
		t.Fatalf("SendPasteChord error = %v, want Start cancelled permission error", err)
	}
}

func compareNotifies(t *testing.T, got, want []rdCall) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("NotifyKeyboardKeysym calls = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("NotifyKeyboardKeysym calls = %+v, want %+v", got, want)
		}
	}
}
