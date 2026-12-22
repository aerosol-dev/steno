//go:build !linux && !windows

package hotkey

import (
	"context"
	"errors"
)

// BindEscape is not implemented on this OS yet.
func BindEscape(context.Context, string, func()) (Binding, error) {
	return nil, errors.New("hotkey: Escape cancel is not implemented on this OS yet")
}
