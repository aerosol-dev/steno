// System-audio source discovery (shared helpers). Meeting capture needs a
// loopback source for everything the user hears (the default sink's
// `.monitor` on PipeWire/PulseAudio; WASAPI loopback on Windows later).
package audio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// SystemSource is one selectable system-audio (output monitor) source.
type SystemSource struct {
	ID      string `json:"id"`      // Pulse/PipeWire monitor source name
	Label   string `json:"label"`   // human output-device description
	Default bool   `json:"default"` // currently the default sink
}

// SystemSources lists output devices' monitor sources for the settings UI.
// Implemented per OS in sources_linux.go / sources_other.go.
var SystemSources func(ctx context.Context) ([]SystemSource, error)

// parsePactlSinksJSON parses `pactl -f json list sinks` into system sources
// (every output sink's monitor_source). defaultSink marks the default.
func parsePactlSinksJSON(data []byte, defaultSink string) ([]SystemSource, error) {
	type sink struct {
		Name          string `json:"name"`
		Description   string `json:"description"`
		MonitorSource string `json:"monitor_source"`
	}
	var sinks []sink
	if err := json.Unmarshal(data, &sinks); err != nil {
		return nil, fmt.Errorf("audio: parse sinks: %w", err)
	}
	var out []SystemSource
	for _, s := range sinks {
		id := strings.TrimSpace(s.MonitorSource)
		if id == "" && strings.TrimSpace(s.Name) != "" {
			if m, err := MonitorSource(s.Name); err == nil {
				id = m
			}
		}
		if id == "" {
			continue
		}
		label := strings.TrimSpace(s.Description)
		if label == "" {
			label = s.Name
		}
		out = append(out, SystemSource{ID: id, Label: label, Default: s.Name != "" && s.Name == defaultSink})
	}
	return out, nil
}

// MicrophoneSource is one selectable input source (microphone).
type MicrophoneSource struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Default bool   `json:"default"`
}

// MicrophoneSources lists input sources (microphones, not monitors) for
// the settings UI. Implemented per OS in sources_linux.go / sources_other.go.
var MicrophoneSources func(ctx context.Context) ([]MicrophoneSource, error)

// parsePactlSourcesJSON parses `pactl -f json list sources`, skipping
// monitor sources (loopbacks), and marks defaultSource.
func parsePactlSourcesJSON(data []byte, defaultSource string) ([]MicrophoneSource, error) {
	type source struct {
		Name          string `json:"name"`
		Description   string `json:"description"`
		MonitorOfSink string `json:"monitor_of_sink"`
	}
	var sources []source
	if err := json.Unmarshal(data, &sources); err != nil {
		return nil, fmt.Errorf("audio: parse sources: %w", err)
	}
	var out []MicrophoneSource
	for _, s := range sources {
		id := strings.TrimSpace(s.Name)
		if id == "" || strings.HasSuffix(id, ".monitor") || strings.TrimSpace(s.MonitorOfSink) != "" {
			continue
		}
		label := strings.TrimSpace(s.Description)
		if label == "" {
			label = id
		}
		out = append(out, MicrophoneSource{ID: id, Label: label, Default: id == defaultSource})
	}
	return out, nil
}

// parsePactlInfoDefaultSource extracts "Default Source:" from pactl info.
func parsePactlInfoDefaultSource(info string) string {
	for _, line := range strings.Split(info, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(key), "Default Source") {
			return strings.TrimSpace(val)
		}
	}
	return ""
}
