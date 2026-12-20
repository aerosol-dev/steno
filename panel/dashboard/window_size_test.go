package main

import (
	"testing"

	"steno/hyprland"
)

func TestDashboardWindowSizeClampsToMonitor(t *testing.T) {
	cases := []struct {
		name     string
		monitors []hyprland.Monitor
		wantW    int
		wantH    int
	}{
		{
			name: "1080p focused uses 720p target",
			monitors: []hyprland.Monitor{
				{Width: 1920, Height: 1080, Scale: 1, Focused: true},
			},
			wantW: 1280, wantH: 720,
		},
		{
			name: "1440p caps at 720p",
			monitors: []hyprland.Monitor{
				{Width: 2560, Height: 1440, Scale: 1, Focused: true},
			},
			wantW: 1280, wantH: 720,
		},
		{
			name: "small laptop clamps to 80 percent",
			monitors: []hyprland.Monitor{
				{Width: 1366, Height: 768, Scale: 1, Focused: true},
			},
			wantW: 1092, wantH: 614,
		},
		{
			name: "1024x768 clamps to 80 percent",
			monitors: []hyprland.Monitor{
				{Width: 1024, Height: 768, Scale: 1, Focused: true},
			},
			wantW: 819, wantH: 614,
		},
		{
			name: "hidpi scale uses logical size",
			monitors: []hyprland.Monitor{
				{Width: 3840, Height: 2160, Scale: 2, Focused: true},
			},
			wantW: 1280, wantH: 720,
		},
		{
			name: "tiny display keeps minimums",
			monitors: []hyprland.Monitor{
				{Width: 800, Height: 600, Scale: 1, Focused: true},
			},
			wantW: 760, wantH: 520,
		},
		{
			name: "focused monitor wins over earlier monitor",
			monitors: []hyprland.Monitor{
				{Width: 2560, Height: 1440, Scale: 1, Focused: false},
				{Width: 1366, Height: 768, Scale: 1, Focused: true},
			},
			wantW: 1092, wantH: 614,
		},
		{
			name: "no focused flag uses first monitor",
			monitors: []hyprland.Monitor{
				{Width: 2560, Height: 1440, Scale: 1},
			},
			wantW: 1280, wantH: 720,
		},
		{
			name:  "no monitors falls back",
			wantW: 960, wantH: 660,
		},
		{
			name: "invalid geometry falls back",
			monitors: []hyprland.Monitor{
				{Width: 0, Height: 0, Focused: true},
			},
			wantW: 960, wantH: 660,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, h := dashboardWindowSize(tc.monitors)
			if w != tc.wantW || h != tc.wantH {
				t.Fatalf("size = %dx%d, want %dx%d", w, h, tc.wantW, tc.wantH)
			}
		})
	}
}
