//go:build !linux && !windows

// Non-Linux capture is intentionally unimplemented until the Linux path has
// proven the shared pipeline. The error is a real value (ErrUnsupportedOS)
// so callers and tests can branch on it instead of string-matching.
package audio

import (
	"context"
	"errors"
	"os"
	"os/exec"
)

// ErrUnsupportedOS is returned by Start on platforms without an
// implementation yet.
var ErrUnsupportedOS = errors.New("audio: capture not implemented on this OS yet")

func sigInt() os.Signal { return nil } // unused here; keeps the shared build honest

func startCommand(ctx context.Context, opts Options) (*exec.Cmd, error) {
	return nil, ErrUnsupportedOS
}
