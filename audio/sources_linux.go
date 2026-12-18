//go:build linux

package audio

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

func init() { DefaultSystemSource = defaultSystemSourceLinux }

// defaultSystemSourceLinux asks PulseAudio/PipeWire for the default sink
// and returns its `.monitor` source name. This works on both the host and
// inside the Flatpak sandbox (pactl is in the GNOME runtime and the pulse
// socket is forwarded).
func defaultSystemSourceLinux(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "pactl", "get-default-sink").Output()
	if err == nil {
		if sink := strings.TrimSpace(string(out)); sink != "" {
			return MonitorSource(sink)
		}
	}
	// Older pactl without get-default-sink: parse `pactl info`.
	if info, ierr := exec.CommandContext(ctx, "pactl", "info").Output(); ierr == nil {
		if sink := parsePactlInfoDefaultSink(string(info)); sink != "" {
			return MonitorSource(sink)
		}
	} else if err == nil {
		err = ierr
	}
	if err != nil {
		return "", fmt.Errorf("audio: default sink (pactl): %w", err)
	}
	return "", errors.New("audio: pactl reported no default sink")
}
