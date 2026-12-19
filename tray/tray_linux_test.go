//go:build linux

package tray

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

type fakeWatcher struct {
	ch chan string
}

func (w *fakeWatcher) RegisterStatusNotifierItem(service string) *dbus.Error {
	w.ch <- service
	return nil
}

func waitSignal(t *testing.T, ch <-chan struct{}, name string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", name)
	}
}

func TestStatusNotifierItem(t *testing.T) {
	if os.Getenv("STENO_TRAY_TEST") != "1" || os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		t.Skip("set STENO_TRAY_TEST=1 with dbus-run-session")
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
	defer func() { _ = conn.Close() }()

	watcher := &fakeWatcher{ch: make(chan string, 1)}
	if err := conn.Export(watcher, watcherPath, watcherName); err != nil {
		t.Fatal(err)
	}
	reply, err := conn.RequestName(watcherName, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("watcher name: reply=%v err=%v", reply, err)
	}

	activated := make(chan struct{}, 2)
	quit := make(chan struct{}, 2)
	stop, err := Start(Options{
		Id:          "steno",
		Title:       "steno",
		Description: "Local speech-to-text",
		OnActivate:  func() { activated <- struct{}{} },
		OnQuit:      func() { quit <- struct{}{} },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	var registered string
	select {
	case registered = <-watcher.ch:
	case <-time.After(2 * time.Second):
		t.Fatal("watcher was not called")
	}
	if !strings.HasSuffix(registered, "/StatusNotifierItem") {
		t.Fatalf("registered item = %q", registered)
	}
	busName := strings.SplitN(registered, "/", 2)[0]
	obj := conn.Object(busName, sniPath)
	id, err := obj.GetProperty(sniIface + ".Id")
	if err != nil {
		t.Fatal(err)
	}
	if id.Value() != "steno" {
		t.Fatalf("Id = %v", id.Value())
	}
	icon, err := obj.GetProperty(sniIface + ".IconPixmap")
	if err != nil {
		t.Fatal(err)
	}
	if icon.Signature().String() != "a(iiay)" {
		t.Fatalf("IconPixmap signature = %q", icon.Signature())
	}
	if err := obj.Call(sniIface+".Activate", 0, int32(4), int32(5)).Err; err != nil {
		t.Fatal(err)
	}
	waitSignal(t, activated, "Activate")

	menuObj := conn.Object(busName, menuPath)
	var revision uint32
	var root menuNode
	call := menuObj.Call(menuIface+".GetLayout", 0, int32(0), int32(-1), []string{})
	if call.Err != nil {
		t.Fatal(call.Err)
	}
	if err := call.Store(&revision, &root); err != nil {
		t.Fatalf("GetLayout decode: %v (body %#v)", err, call.Body)
	}
	if root.ID != 0 || len(root.Children) != 2 {
		t.Fatalf("layout root = %+v", root)
	}
	if err := menuObj.Call(menuIface+".Event", 0, int32(itemOpen), "clicked", dbus.MakeVariant(""), uint32(0)).Err; err != nil {
		t.Fatal(err)
	}
	waitSignal(t, activated, "Open menu click")
	if err := menuObj.Call(menuIface+".Event", 0, int32(itemQuit), "clicked", dbus.MakeVariant(""), uint32(0)).Err; err != nil {
		t.Fatal(err)
	}
	waitSignal(t, quit, "Quit menu click")
}
