//go:build linux

package clipboard

import (
	"fmt"
	"strings"
	"testing"

	"steno/internal/portalinput"
)

func TestChordTransport(t *testing.T) {
	t.Setenv("FLATPAK_ID", "")
	cases := map[string]string{
		"":            "auto",
		"auto":        "auto",
		"uinput":      "uinput",
		"UINPUT":      "uinput",
		"compositor":  "compositor",
		"compositor ": "compositor",
		"bogus":       "auto",
	}
	for in, want := range cases {
		t.Setenv("STENO_CHORD", in)
		if got := chordTransport(); got != want {
			t.Errorf("STENO_CHORD=%q -> %q, want %q", in, got, want)
		}
	}
}

func TestChordTransportFlatpakDefault(t *testing.T) {
	t.Setenv("FLATPAK_ID", "dev.aerosol.Steno")
	t.Setenv("STENO_CHORD", "")
	if got := chordTransport(); got != "compositor" {
		t.Fatalf("flatpak default transport = %q, want compositor", got)
	}
	t.Setenv("STENO_CHORD", "uinput")
	if got := chordTransport(); got != "uinput" {
		t.Fatalf("explicit STENO_CHORD wins = %q", got)
	}
}

func TestChordPlan(t *testing.T) {
	cases := []struct {
		name string
		env  chordEnv
		want []string
	}{
		{"hyprland auto", chordEnv{Desktop: "Hyprland"}, []string{"uinput", "compositor", "wtype"}},
		{"hyprland flatpak", chordEnv{Desktop: "Hyprland", Flatpak: true}, []string{"compositor"}},
		{"hyprland override", chordEnv{Desktop: "Hyprland", Override: "uinput"}, []string{"uinput"}},
		{"non-hyprland x11", chordEnv{Desktop: "KDE", Session: "x11"}, []string{"x11-xtest"}},
		{"non-hyprland wayland", chordEnv{Desktop: "GNOME", Session: "wayland"}, []string{"portal-remote-desktop", "wtype"}},
		{"unknown falls back to portal/wtype", chordEnv{Desktop: "unknown", Session: "unknown"}, []string{"portal-remote-desktop", "wtype"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := chordPlan(tc.env)
			if len(got) != len(tc.want) {
				t.Fatalf("plan = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("plan = %v, want %v", got, tc.want)
				}
			}
		})
	}
}

type fakeChordSender struct {
	name string
	err  error
	got  *[]string
}

func (f fakeChordSender) Name() string { return f.name }
func (f fakeChordSender) Send(bool) error {
	if f.got != nil {
		*f.got = append(*f.got, f.name)
	}
	return f.err
}

func TestRunChordSendersFallsBackWithFakes(t *testing.T) {
	var called []string
	senders := []chordSender{
		fakeChordSender{name: "portal-remote-desktop", err: fmt.Errorf("no session"), got: &called},
		fakeChordSender{name: "wtype", got: &called},
	}
	if err := runChordSenders(false, senders); err != nil {
		t.Fatal(err)
	}
	if len(called) != 2 || called[0] != "portal-remote-desktop" || called[1] != "wtype" {
		t.Fatalf("called = %v", called)
	}
}

func TestRunChordSendersReportsAllFailures(t *testing.T) {
	err := runChordSenders(true, []chordSender{
		fakeChordSender{name: "portal-remote-desktop", err: fmt.Errorf("cancelled")},
		fakeChordSender{name: "wtype", err: fmt.Errorf("not found")},
	})
	if err == nil {
		t.Fatal("expected failure")
	}
	for _, want := range []string{"portal-remote-desktop: cancelled", "wtype: not found"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q missing %q", err, want)
		}
	}
}

func TestRunChordSendersStopsOnPermissionDenied(t *testing.T) {
	var called []string
	err := runChordSenders(false, []chordSender{
		fakeChordSender{name: "portal-remote-desktop", err: fatalChordError{err: portalinput.ErrPermDenied}, got: &called},
		fakeChordSender{name: "wtype", got: &called},
	})
	if err == nil {
		t.Fatal("expected permission error")
	}
	if len(called) != 1 || called[0] != "portal-remote-desktop" {
		t.Fatalf("called = %v, want only portal", called)
	}
}
