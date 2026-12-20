//go:build linux

package portalinput

import (
	"testing"

	"github.com/godbus/dbus/v5"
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
