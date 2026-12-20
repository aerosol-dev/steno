package main

import "testing"

func TestDashboardWindowHasNoDisplayCap(t *testing.T) {
	opts := dashboardOptions(NewApp())
	if opts.MaxWidth != dashboardMaxWidth || opts.MaxHeight != dashboardMaxHeight {
		t.Fatalf("MaxWidth/MaxHeight = %d/%d, want %d/%d", opts.MaxWidth, opts.MaxHeight, dashboardMaxWidth, dashboardMaxHeight)
	}
	// Wails Linux substitutes the startup monitor size when MaxWidth or
	// MaxHeight is zero. Keep a large explicit bound so resize, maximize and
	// fullscreen work after moving to a larger monitor.
	if opts.MaxWidth < 8192 || opts.MaxHeight < 8192 {
		t.Fatalf("window max bounds are too small: %dx%d", opts.MaxWidth, opts.MaxHeight)
	}
	if opts.Width != dashboardDefaultWidth || opts.Height != dashboardDefaultHeight {
		t.Fatalf("default window size = %dx%d, want %dx%d", opts.Width, opts.Height, dashboardDefaultWidth, dashboardDefaultHeight)
	}
}
