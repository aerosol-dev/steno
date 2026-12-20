//go:build linux

package filedialog

import (
	"errors"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestFileURIToPath(t *testing.T) {
	cases := map[string]string{
		"file:///home/me/Meeting.md":      "/home/me/Meeting.md",
		"file:///home/me/My%20Meeting.md": "/home/me/My Meeting.md",
		"file://localhost/tmp/x.txt":      "/tmp/x.txt",
	}
	for raw, want := range cases {
		got, err := fileURIToPath(raw)
		if err != nil || got != want {
			t.Fatalf("fileURIToPath(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"https://example.com/x", "smb://host/x", "file:///"} {
		if _, err := fileURIToPath(raw); err == nil {
			t.Fatalf("fileURIToPath(%q) unexpectedly succeeded", raw)
		}
	}
}

func TestPortalOptions(t *testing.T) {
	opts := portalOptions("tok", Options{
		DefaultName: "Meeting.md",
		Filters: []Filter{
			{Name: "Markdown (*.md)", Pattern: "*.md;*.markdown"},
			{Name: "Text (*.txt)", Pattern: "*.txt"},
		},
	})
	if opts["handle_token"].Value() != "tok" || opts["current_name"].Value() != "Meeting.md" {
		t.Fatalf("options = %+v", opts)
	}
	filters, ok := opts["filters"]
	if !ok {
		t.Fatal("filters missing")
	}
	sig := dbus.SignatureOf(filters.Value())
	if sig.String() != "a(sa(us))" {
		t.Fatalf("filters signature = %q, want a(sa(us))", sig)
	}
}

func TestHandleResponseCancel(t *testing.T) {
	_, err := handleResponse(&dbus.Signal{
		Body: []any{uint32(1), map[string]dbus.Variant{}},
	})
	if !errors.Is(err, ErrCancelled) {
		t.Fatalf("cancel error = %v", err)
	}
	_, err = handleResponse(&dbus.Signal{
		Body: []any{uint32(2), map[string]dbus.Variant{}},
	})
	if err == nil || errors.Is(err, ErrCancelled) || !strings.Contains(err.Error(), "response 2") {
		t.Fatalf("response 2 error = %v", err)
	}
}

func TestSaveUnavailableWithoutBus(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent/steno-no-bus")
	_, err := Save(t.Context(), Options{Title: "Test", DefaultName: "x.md"})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Save without bus error = %v, want ErrUnavailable", err)
	}
}
