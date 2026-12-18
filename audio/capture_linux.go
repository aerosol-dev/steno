//go:build linux

// Linux capture: PipeWire's pw-cat tools (pw-record), with a PulseAudio
// fallback (parec) for non-PipeWire systems. Both write raw signed-16-bit
// PCM to stdout when told to, which is exactly our wire format.
//
// These subprocesses coexist with anything else capturing the mic
// (PipeWire multiplexes streams), so steno never monopolizes the device.
package audio

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// sigInt is the graceful-stop signal (Linux/POSIX). Capture tools treat it
// as end-of-stream and flush cleanly.
func sigInt() os.Signal { return syscall.SIGINT }

// startCommand builds and validates the capture command for this session.
// It is the ONLY platform-specific function this package needs; everything
// else is shared.
func startCommand(ctx context.Context, opts Options) (*exec.Cmd, error) {
	tool, err := pickTool()
	if err != nil {
		return nil, err
	}
	cmd := commandFor(ctx, tool, opts)
	if err := cmd.Err; err != nil { // exec.CommandContext pre-validates LookPath errors
		return nil, fmt.Errorf("audio: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return cmd, nil
}

// pickTool returns the NAME of the best available capture tool.
// The name is what commandFor switches on - returning LookPath's absolute
// path here caused a real bug: the switch missed and built parec-style args
// for pw-record. exec.CommandContext resolves PATH itself; we never need the
// absolute path.
func pickTool() (string, error) {
	for _, tool := range []string{"pw-record", "parec"} {
		if _, err := exec.LookPath(tool); err == nil {
			return tool, nil
		}
	}
	return "", errors.New("audio: neither pw-record (pipewire) nor parec (pulseaudio) found in PATH")
}

// commandFor builds the exec.Cmd for a specific tool. Split from
// startCommand so unit tests can assert exact arguments without a
// microphone or PATH dependency (tests pass context.Background()).
func commandFor(ctx context.Context, tool string, opts Options) *exec.Cmd {
	rate := fmt.Sprint(opts.SampleRate)
	channels := fmt.Sprint(opts.Channels)

	var args []string
	switch tool {
	case "pw-record":
		// pw-record [options] TARGET  - TARGET "-" means stdout.
		// -a/--raw: emit bare PCM (default wraps output in an .snd header,
		// which would double-wrap when we export our own WAV).
		args = []string{
			"--raw",
			"--format", "s16",
			"--rate", rate,
			"--channels", channels,
		}
		if opts.Device != "" {
			args = append(args, "--target", opts.Device)
		}
		args = append(args, "-")
	case "parec":
		// parec writes raw PCM to stdout by default; formats are
		// endian-explicit (s16le).
		args = []string{
			"--format=s16le",
			"--rate=" + rate,
			"--channels=" + channels,
		}
		if opts.Device != "" {
			args = append(args, "--device=" + opts.Device)
		}
	default:
		// Unknown tools must fail loudly, never fall into a guess.
		return &exec.Cmd{Err: fmt.Errorf("audio: unknown capture tool %q", tool)}
	}

	return exec.CommandContext(ctx, tool, args...)
}
