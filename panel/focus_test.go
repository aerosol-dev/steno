package main

import "testing"

func TestCaptureFocusTarget(t *testing.T) {
	tests := []struct {
		name       string
		targetAddr string
		active     focusedWindow
		want       focusedWindow
	}{
		{
			name:   "uses active destination",
			active: focusedWindow{Class: "firefox", Address: "0xabc"},
			want:   focusedWindow{Class: "firefox", Address: "0xabc"},
		},
		{
			name:       "explicit target wins",
			targetAddr: "0xdef",
			active:     focusedWindow{Class: "firefox", Address: "0xabc"},
			want:       focusedWindow{Address: "0xdef"},
		},
		{
			name:   "active bar is not a target",
			active: focusedWindow{Class: "steno-live", Address: "0xbar"},
			want:   focusedWindow{},
		},
		{
			name: "no active window",
			want: focusedWindow{},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := captureFocusTarget(tc.targetAddr, tc.active)
			if got != tc.want {
				t.Fatalf("captureFocusTarget = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestFocusRestoreAddress(t *testing.T) {
	target := focusedWindow{Class: "firefox", Address: "0xabc"}
	tests := []struct {
		name    string
		current focusedWindow
		want    string
		wantOK  bool
	}{
		{
			name:    "restores when bar stole focus",
			current: focusedWindow{Class: "steno-live", Address: "0xbar"},
			want:    "0xabc", wantOK: true,
		},
		{
			name:    "restore is case insensitive",
			current: focusedWindow{Class: "Steno-Live", Address: "0xbar"},
			want:    "0xabc", wantOK: true,
		},
		{
			name:    "already focused",
			current: focusedWindow{Class: "firefox", Address: "0xabc"},
		},
		{
			name:    "user moved focus to another app",
			current: focusedWindow{Class: "kitty", Address: "0xkitty"},
		},
		{
			name:    "no focused window",
			current: focusedWindow{},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := focusRestoreAddress(target, tc.current)
			if got != tc.want || ok != tc.wantOK {
				t.Fatalf("focusRestoreAddress = %q, %v; want %q, %v", got, ok, tc.want, tc.wantOK)
			}
		})
	}
	if _, ok := focusRestoreAddress(focusedWindow{}, focusedWindow{Class: "steno-live"}); ok {
		t.Fatal("empty target must not restore")
	}
}
