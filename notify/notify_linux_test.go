//go:build linux

package notify

import (
	"os"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

type notifyCall struct {
	appName  string
	replaces uint32
	appIcon  string
	summary  string
	body     string
	actions  []string
	timeout  int32
}

type fakeServer struct {
	calls  chan notifyCall
	closes chan uint32
	conn   *dbus.Conn
	nextID uint32
}

func (f *fakeServer) Notify(appName string, replacesID uint32, appIcon, summary, body string, actions []string, hints map[string]dbus.Variant, expireTimeout int32) (uint32, *dbus.Error) {
	f.calls <- notifyCall{appName, replacesID, appIcon, summary, body, actions, expireTimeout}
	f.nextID++
	return f.nextID, nil
}

func (f *fakeServer) CloseNotification(id uint32) *dbus.Error {
	f.closes <- id
	return nil
}

func startFakeServer(t *testing.T) (*fakeServer, func()) {
	t.Helper()
	if os.Getenv("STENO_NOTIFY_TEST") != "1" || os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		t.Skip("set STENO_NOTIFY_TEST=1 with dbus-run-session")
	}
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
	s := &fakeServer{calls: make(chan notifyCall, 4), closes: make(chan uint32, 4), conn: conn}
	if err := conn.Export(s, notifyPath, notifyIface); err != nil {
		t.Fatal(err)
	}
	reply, err := conn.RequestName(notifyDest, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("request name: reply=%v err=%v", reply, err)
	}
	return s, func() { _ = conn.Close() }
}

func TestSendNotificationAndAction(t *testing.T) {
	s, stop := startFakeServer(t)
	defer stop()

	actionCh := make(chan string, 1)
	n, err := Send(Options{
		Title: "Discord call detected",
		Body:  "#project",
		Actions: []Action{
			{ID: "start", Label: "Start meeting"},
			{ID: "dismiss", Label: "Dismiss"},
		},
		OnAction: func(id string) { actionCh <- id },
	})
	if err != nil {
		t.Fatal(err)
	}
	call := <-s.calls
	if call.summary != "Discord call detected" || call.body != "#project" || call.timeout != 0 {
		t.Fatalf("Notify call = %+v", call)
	}
	wantActions := []string{"start", "Start meeting", "dismiss", "Dismiss"}
	if len(call.actions) != len(wantActions) {
		t.Fatalf("actions = %q", call.actions)
	}
	for i := range wantActions {
		if call.actions[i] != wantActions[i] {
			t.Fatalf("actions = %q, want %q", call.actions, wantActions)
		}
	}
	if err := s.conn.Emit(notifyPath, notifyIface+".ActionInvoked", uint32(1), "start"); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-actionCh:
		if id != "start" {
			t.Fatalf("action = %q", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("action callback timed out")
	}
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDismissClosedNotification(t *testing.T) {
	s, stop := startFakeServer(t)
	defer stop()

	dismissCh := make(chan struct{}, 1)
	n, err := Send(Options{
		Title:     "Zoom call detected",
		Body:      "Zoom Meeting",
		Actions:   []Action{{ID: "dismiss", Label: "Dismiss"}},
		OnDismiss: func() { dismissCh <- struct{}{} },
	})
	if err != nil {
		t.Fatal(err)
	}
	<-s.calls
	if err := s.conn.Emit(notifyPath, notifyIface+".NotificationClosed", uint32(1), uint32(2)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-dismissCh:
	case <-time.After(2 * time.Second):
		t.Fatal("dismiss callback timed out")
	}
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestCloseRemovesNotification(t *testing.T) {
	s, stop := startFakeServer(t)
	defer stop()

	n, err := Send(Options{Title: "Discord call detected"})
	if err != nil {
		t.Fatal(err)
	}
	<-s.calls
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-s.closes:
		if id != 1 {
			t.Fatalf("closed id = %d, want 1", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("CloseNotification not called")
	}
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
}
