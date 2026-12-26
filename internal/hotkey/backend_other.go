//go:build !linux && !windows

package hotkey

import (
	"context"
	"errors"
)

// BindRuntime is unimplemented off Linux.
func BindRuntime(context.Context, Parsed, string, string, func()) (BindingInfo, Binding, error) {
	return BindingInfo{}, nil, errors.New("automatic hotkey setup is not implemented on this OS yet")
}
