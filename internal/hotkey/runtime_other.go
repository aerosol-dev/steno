//go:build !linux

package hotkey

import "context"

// EnsureRuntimeBind is a no-op off Linux; non-Hyprland platforms will
// register their own global hotkeys in the platform facade.
func EnsureRuntimeBind(context.Context, Parsed, string, string) error { return nil }

// ClearRuntimeBind is a no-op off Linux.
func ClearRuntimeBind(context.Context) error { return nil }
