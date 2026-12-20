//go:build !linux

package filedialog

import "context"

// Save is unavailable off Linux; callers use their native toolkit dialog.
func Save(context.Context, Options) (string, error) {
	return "", ErrUnavailable
}
