//go:build !linux

// Non-Linux plain-window geometry stub; each platform gets its own
// positioning behind this facade.
package main

func locateBarWindow() bool                        { return false }
func resizeBarWindow(width, height, x, y int) bool { return false }
