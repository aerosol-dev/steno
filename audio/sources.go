// System-audio source discovery (shared helpers). Meeting capture needs a
// loopback source for everything the user hears (the default sink's
// `.monitor` on PipeWire/PulseAudio; WASAPI loopback on Windows later).
package audio

import (
	"context"
	"errors"
	"strings"
)

// ErrUnsupportedSystemAudio means this OS has no system-loopback helper yet.
var ErrUnsupportedSystemAudio = errors.New("audio: system audio capture is not implemented on this OS")

// MonitorSource converts a default sink name into its PipeWire/Pulse
// monitor source name. A name that is already a monitor is returned as-is.
func MonitorSource(sink string) (string, error) {
	sink = strings.TrimSpace(sink)
	if sink == "" {
		return "", errors.New("audio: empty sink name")
	}
	if strings.HasSuffix(sink, ".monitor") {
		return sink, nil
	}
	return sink + ".monitor", nil
}

// parsePactlInfoDefaultSink extracts the "Default Sink:" field from
// `pactl info` output (fallback for older pactl without get-default-sink).
func parsePactlInfoDefaultSink(info string) string {
	for _, line := range strings.Split(info, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(key), "Default Sink") {
			return strings.TrimSpace(val)
		}
	}
	return ""
}

// DefaultSystemSource returns the monitor source for the current default
// output sink. Implemented per OS in sources_linux.go / sources_other.go.
var DefaultSystemSource func(ctx context.Context) (string, error)
