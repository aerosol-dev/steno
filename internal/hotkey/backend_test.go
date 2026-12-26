//go:build linux

package hotkey

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"

	"steno/platform"
)

type fakeBinding struct {
	closed int
}

func (f *fakeBinding) Close() error {
	f.closed++
	return nil
}

func TestBackendOrder(t *testing.T) {
	cases := []struct {
		name string
		env  platform.Info
		want []Backend
	}{
		{"hyprland first", platform.Info{Desktop: "Hyprland", Session: "wayland"}, []Backend{BackendHyprland, BackendPortal}},
		{"non-hyprland wayland portal", platform.Info{Desktop: "GNOME", Session: "wayland"}, []Backend{BackendPortal}},
		{"x11 uses grab first", platform.Info{Desktop: "KDE", Session: "x11"}, []Backend{BackendX11, BackendPortal}},
		{"unknown none", platform.Info{Desktop: "unknown", Session: "unknown"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := backendOrder(tc.env)
			if len(got) != len(tc.want) {
				t.Fatalf("order = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("order = %v, want %v", got, tc.want)
				}
			}
		})
	}
}

func TestBindWithBackendsFallsBackInOrder(t *testing.T) {
	var calls []string
	ok := &fakeBinding{}
	backends := []bindBackend{
		{backend: BackendHyprland, detail: "Hyprland IPC", bind: func(context.Context, Parsed, string, string, func()) (Binding, error) {
			calls = append(calls, "hyprland")
			return nil, errors.New("no socket")
		}},
		{backend: BackendPortal, detail: "Global Shortcuts portal", bind: func(context.Context, Parsed, string, string, func()) (Binding, error) {
			calls = append(calls, "portal")
			return ok, nil
		}},
	}
	info, binding, err := bindWithBackends(context.Background(), Parsed{"SUPER", "D"}, "steno record", "", func() {}, backends)
	if err != nil {
		t.Fatal(err)
	}
	if info.Backend != BackendPortal || info.Detail != "Global Shortcuts portal" || binding != ok {
		t.Fatalf("info=%+v binding=%v", info, binding)
	}
	if strings.Join(calls, ",") != "hyprland,portal" {
		t.Fatalf("calls = %v", calls)
	}
	if err := binding.Close(); err != nil || ok.closed != 1 {
		t.Fatalf("close err=%v closed=%d", err, ok.closed)
	}
}

func TestBindWithBackendsReportsAllErrors(t *testing.T) {
	backends := []bindBackend{
		{backend: BackendX11, bind: func(context.Context, Parsed, string, string, func()) (Binding, error) {
			return nil, errors.New("grab failed")
		}},
		{backend: BackendPortal, bind: func(context.Context, Parsed, string, string, func()) (Binding, error) {
			return nil, errors.New("portal unavailable")
		}},
	}
	_, _, err := bindWithBackends(context.Background(), Parsed{"SUPER", "D"}, "cmd", "", func() {}, backends)
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"x11: grab failed", "global-shortcuts: portal unavailable"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q missing %q", err, want)
		}
	}
	if _, _, err := bindWithBackends(context.Background(), Parsed{"SUPER", "D"}, "cmd", "", func() {}, nil); err == nil {
		t.Fatal("expected error with no backends")
	}
}

func TestPortalTrigger(t *testing.T) {
	cases := map[string]string{
		"SUPER + SHIFT + D":   "LOGO+SHIFT+d",
		"CTRL + ALT + RETURN": "CTRL+ALT+Return",
		"SUPER + F1":          "LOGO+F1",
	}
	for in, want := range cases {
		p, err := Parse(in)
		if err != nil {
			t.Fatal(err)
		}
		if got := portalTrigger(p); got != want {
			t.Errorf("portalTrigger(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDecodePortalResponse(t *testing.T) {
	if _, err := decodePortalResponse([]any{uint32(1), map[string]dbus.Variant{}}); err == nil || err.Error() != "cancelled" {
		t.Fatalf("cancel err = %v", err)
	}
	if _, err := decodePortalResponse([]any{uint32(2), map[string]dbus.Variant{}}); err == nil {
		t.Fatal("expected portal response error")
	}
}
