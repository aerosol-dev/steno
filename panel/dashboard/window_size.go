package main

import (
	"context"
	"math"
	"time"

	"steno/hyprland"
)

const (
	dashboardTargetWidth    = 1280
	dashboardTargetHeight   = 720
	dashboardFallbackWidth  = 960
	dashboardFallbackHeight = 660
	dashboardMinWidth       = 760
	dashboardMinHeight      = 520
	dashboardScreenFraction = 0.8
)

// chooseDashboardMonitor prefers the focused monitor so the window opens
// at a sensible size for the display it appears on. Falls back to the first
// monitor with valid geometry.
func chooseDashboardMonitor(monitors []hyprland.Monitor) (hyprland.Monitor, bool) {
	for _, m := range monitors {
		if m.Focused && m.Width > 0 && m.Height > 0 {
			return m, true
		}
	}
	for _, m := range monitors {
		if m.Width > 0 && m.Height > 0 {
			return m, true
		}
	}
	return hyprland.Monitor{}, false
}

// dashboardSizeForMonitor clamps the 720p target to 80% of the monitor's
// logical size, keeping the configured minimum. Leaving margins avoids
// colliding with compositor bars and window borders on small displays.
func dashboardSizeForMonitor(m hyprland.Monitor) (int, int) {
	if m.Width <= 0 || m.Height <= 0 {
		return dashboardFallbackWidth, dashboardFallbackHeight
	}
	scale := m.Scale
	if scale <= 0 {
		scale = 1
	}
	logicalW := float64(m.Width) / scale
	logicalH := float64(m.Height) / scale
	maxW := int(math.Floor(logicalW * dashboardScreenFraction))
	maxH := int(math.Floor(logicalH * dashboardScreenFraction))
	w := min(dashboardTargetWidth, maxW)
	h := min(dashboardTargetHeight, maxH)
	if w < dashboardMinWidth {
		w = dashboardMinWidth
	}
	if h < dashboardMinHeight {
		h = dashboardMinHeight
	}
	return w, h
}

func dashboardWindowSize(monitors []hyprland.Monitor) (int, int) {
	m, ok := chooseDashboardMonitor(monitors)
	if !ok {
		return dashboardFallbackWidth, dashboardFallbackHeight
	}
	return dashboardSizeForMonitor(m)
}

// initialDashboardSize asks Hyprland for monitor geometry before Wails
// creates the window. Non-Hyprland sessions keep the current fallback size.
func initialDashboardSize() (int, int) {
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	c, err := hyprland.New()
	if err != nil {
		return dashboardFallbackWidth, dashboardFallbackHeight
	}
	mons, err := c.Monitors(ctx)
	if err != nil {
		return dashboardFallbackWidth, dashboardFallbackHeight
	}
	return dashboardWindowSize(mons)
}
