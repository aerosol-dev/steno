//go:build !linux || nolayershell

// Layer-shell binding - non-Linux stub (X11/Windows/macOS overlays use
// the plain window path; each platform gets its own overlay mechanism
// behind this facade).
package main

var layerActive bool

func initLayerShell() bool { return false }

func layerResize(width, height, x, y int) bool { return false }
