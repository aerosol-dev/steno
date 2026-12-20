//go:build linux

package hotkey

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

type fakePortalRequest struct{}

func (fakePortalRequest) Close() *dbus.Error { return nil }

type fakePortalSession struct {
	svc  *fakePortalService
	path dbus.ObjectPath
}

func (s *fakePortalSession) Close() *dbus.Error {
	s.svc.mu.Lock()
	s.svc.sessionClosed = true
	s.svc.mu.Unlock()
	return nil
}

type fakePortalService struct {
	conn           *dbus.Conn
	mu             sync.Mutex
	next           int
	bindCount      int
	trigger        string
	session        dbus.ObjectPath
	sessionClosed  bool
	emptyShortcuts bool
}

func startFakePortal(t *testing.T) *fakePortalService {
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
	svc := &fakePortalService{conn: conn}
	if err := conn.Export(svc, portalPath, portalGsIface); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return svc
}

func (p *fakePortalService) nextPath(prefix string) (dbus.ObjectPath, int) {
	p.mu.Lock()
	p.next++
	n := p.next
	p.mu.Unlock()
	return dbus.ObjectPath(fmt.Sprintf("/org/freedesktop/portal/desktop/%s/test/%d", prefix, n)), n
}

func (p *fakePortalService) emitResponse(handle dbus.ObjectPath, results map[string]dbus.Variant) {
	go func() {
		time.Sleep(5 * time.Millisecond)
		_ = p.conn.Emit(handle, portalReqIface+".Response", uint32(0), results)
	}()
}

func (p *fakePortalService) CreateSession(options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	handle, _ := p.nextPath("request")
	session, _ := p.nextPath("session")
	if err := p.conn.Export(fakePortalRequest{}, handle, portalReqIface); err != nil {
		return "", dbus.MakeFailedError(err)
	}
	if err := p.conn.Export(&fakePortalSession{svc: p, path: session}, session, portalSessIface); err != nil {
		return "", dbus.MakeFailedError(err)
	}
	p.mu.Lock()
	p.session = session
	p.mu.Unlock()
	p.emitResponse(handle, map[string]dbus.Variant{
		"session_handle": dbus.MakeVariant(string(session)),
	})
	return handle, nil
}

func (p *fakePortalService) BindShortcuts(session dbus.ObjectPath, shortcuts []portalShortcut, parent string, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	handle, _ := p.nextPath("request")
	if err := p.conn.Export(fakePortalRequest{}, handle, portalReqIface); err != nil {
		return "", dbus.MakeFailedError(err)
	}
	trigger := ""
	if len(shortcuts) > 0 {
		if v, ok := shortcuts[0].Options["preferred_trigger"]; ok {
			trigger, _ = v.Value().(string)
		}
	}
	p.mu.Lock()
	p.bindCount++
	p.trigger = trigger
	p.mu.Unlock()
	bound := shortcuts
	if p.emptyShortcuts {
		bound = nil
	}
	p.emitResponse(handle, map[string]dbus.Variant{
		"shortcuts": dbus.MakeVariant(bound),
	})
	return handle, nil
}

func (p *fakePortalService) activate() {
	p.mu.Lock()
	session := p.session
	p.mu.Unlock()
	_ = p.conn.Emit(portalPath, portalGsIface+".Activated", session, shortcutID, uint64(0), map[string]dbus.Variant{})
}

func TestPortalGlobalShortcutsFlow(t *testing.T) {
	if os.Getenv("STENO_PORTAL_TEST") == "" {
		t.Skip("set STENO_PORTAL_TEST=1 under dbus-run-session")
	}
	svc := startFakePortal(t)
	triggered := make(chan struct{}, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	binding, err := bindPortalGlobalShortcut(ctx, Parsed{"SUPER", "SHIFT", "D"}, func() {
		triggered <- struct{}{}
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.mu.Lock()
	trigger := svc.trigger
	svc.mu.Unlock()
	if trigger != "LOGO+SHIFT+d" {
		t.Fatalf("portal trigger = %q, want LOGO+SHIFT+d", trigger)
	}
	svc.activate()
	select {
	case <-triggered:
	case <-time.After(2 * time.Second):
		t.Fatal("portal Activated signal did not trigger callback")
	}
	if err := binding.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	svc.mu.Lock()
	closed := svc.sessionClosed
	binds := svc.bindCount
	svc.mu.Unlock()
	if binds != 1 {
		t.Fatalf("BindShortcuts calls = %d, want 1", binds)
	}
	if !closed {
		t.Fatal("Session.Close was not called")
	}
}

func TestPortalGlobalShortcutsRejectsEmptyBinding(t *testing.T) {
	if os.Getenv("STENO_PORTAL_TEST") == "" {
		t.Skip("set STENO_PORTAL_TEST=1 under dbus-run-session")
	}
	svc := startFakePortal(t)
	svc.emptyShortcuts = true
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := bindPortalGlobalShortcut(ctx, Parsed{"SUPER", "SHIFT", "D"}, func() {})
	if err == nil {
		t.Fatal("expected empty shortcut binding error")
	}
	svc.mu.Lock()
	closed := svc.sessionClosed
	svc.mu.Unlock()
	if !closed {
		t.Fatal("session was not closed after empty binding")
	}
}
