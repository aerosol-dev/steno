//go:build linux

package audio

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
)

func init() {
	DefaultSystemSource = defaultSystemSourceLinux
	SystemSources = systemSourcesLinux
	MicrophoneSources = microphoneSourcesLinux
}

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

func defaultSinkLinux(ctx context.Context) string {
	if out, err := exec.CommandContext(ctx, "pactl", "get-default-sink").Output(); err == nil {
		if sink := strings.TrimSpace(string(out)); sink != "" {
			return sink
		}
	}
	if info, err := exec.CommandContext(ctx, "pactl", "info").Output(); err == nil {
		return parsePactlInfoDefaultSink(string(info))
	}
	return ""
}

// systemSourcesLinux lists output sinks (via pactl JSON) as selectable
// monitor sources; the default output is marked and sorted first.
func systemSourcesLinux(ctx context.Context) ([]SystemSource, error) {
	out, err := exec.CommandContext(ctx, "pactl", "-f", "json", "list", "sinks").Output()
	if err != nil {
		return nil, fmt.Errorf("audio: list sinks: %w", err)
	}
	srcs, err := parsePactlSinksJSON(out, defaultSinkLinux(ctx))
	if err != nil {
		return nil, err
	}
	sort.SliceStable(srcs, func(i, j int) bool {
		if srcs[i].Default != srcs[j].Default {
			return srcs[i].Default
		}
		return strings.ToLower(srcs[i].Label) < strings.ToLower(srcs[j].Label)
	})
	return srcs, nil
}

func defaultSourceLinux(ctx context.Context) string {
	if out, err := exec.CommandContext(ctx, "pactl", "get-default-source").Output(); err == nil {
		if src := strings.TrimSpace(string(out)); src != "" {
			return src
		}
	}
	if info, err := exec.CommandContext(ctx, "pactl", "info").Output(); err == nil {
		return parsePactlInfoDefaultSource(string(info))
	}
	return ""
}

// microphoneSourcesLinux lists microphone input sources (monitor sources
// filtered out), marking the default input first.
func microphoneSourcesLinux(ctx context.Context) ([]MicrophoneSource, error) {
	out, err := exec.CommandContext(ctx, "pactl", "-f", "json", "list", "sources").Output()
	if err != nil {
		return nil, fmt.Errorf("audio: list sources: %w", err)
	}
	srcs, err := parsePactlSourcesJSON(out, defaultSourceLinux(ctx))
	if err != nil {
		return nil, err
	}
	sort.SliceStable(srcs, func(i, j int) bool {
		if srcs[i].Default != srcs[j].Default {
			return srcs[i].Default
		}
		return strings.ToLower(srcs[i].Label) < strings.ToLower(srcs[j].Label)
	})
	return srcs, nil
}
