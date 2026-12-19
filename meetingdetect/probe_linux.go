//go:build linux

package meetingdetect

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"steno/hyprland"
)

func probe(ctx context.Context) Snapshot {
	var s Snapshot
	if windows, err := probeWindows(ctx); err == nil {
		s.Windows = windows
	}
	s.Audio = probeAudio(ctx)
	return s
}

func probeWindows(ctx context.Context) ([]WindowSignal, error) {
	c, err := hyprland.New()
	if err != nil {
		return nil, err
	}
	clients, err := c.Clients(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]WindowSignal, 0, len(clients))
	for _, w := range clients {
		out = append(out, WindowSignal{Class: w.Class, Title: w.Title, PID: w.PID, Hidden: w.Hidden})
	}
	return out, nil
}

func runProbeCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
	}
	return exec.CommandContext(ctx, name, args...).Output()
}

func probeAudio(ctx context.Context) []AudioSignal {
	if out, err := runProbeCommand(ctx, "pw-dump"); err == nil {
		if sigs, err := parsePwDump(out, os.Getpid()); err == nil {
			return sigs
		}
	}
	if out, err := runProbeCommand(ctx, "pactl", "-f", "json", "list", "source-outputs"); err == nil {
		if sigs, err := parsePactlSourceOutputs(out, os.Getpid()); err == nil {
			return sigs
		}
	}
	return nil
}

type pwInfo struct {
	State string         `json:"state"`
	Props map[string]any `json:"props"`
}

type pwObject struct {
	ID   int     `json:"id"`
	Type string  `json:"type"`
	Info *pwInfo `json:"info"`
}

type audioProcess struct {
	PID    int
	Binary string
	Name   string
}

func processFromProps(props map[string]any) audioProcess {
	return audioProcess{
		PID:    asInt(props["application.process.id"]),
		Binary: strings.TrimSpace(asString(props["application.process.binary"])),
		Name:   strings.TrimSpace(asString(props["application.name"])),
	}
}

func mergeAudioProcess(base, fallback audioProcess) audioProcess {
	if base.PID == 0 {
		base.PID = fallback.PID
	}
	if base.Binary == "" {
		base.Binary = fallback.Binary
	}
	if base.Name == "" {
		base.Name = fallback.Name
	}
	return base
}

func asString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	default:
		return ""
	}
}

func asInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	case json.Number:
		n, _ := x.Int64()
		return int(n)
	case string:
		x = strings.TrimSpace(x)
		if x == "" {
			return 0
		}
		n, err := strconv.Atoi(x)
		if err == nil {
			return n
		}
	}
	return 0
}

func truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "1", "true", "yes", "on":
			return true
		}
	case json.Number:
		n, err := x.Float64()
		return err == nil && n != 0
	case float64:
		return !math.IsNaN(x) && x != 0
	case int:
		return x != 0
	}
	return false
}

func isMonitorCapture(props map[string]any) bool {
	return truthy(props["stream.capture.sink"])
}

// parsePwDump projects active PipeWire microphone streams from a snapshot
// of `pw-dump`. Only running Stream/Input/Audio nodes count, and monitor
// captures (stream.capture.sink) are excluded so steno's own meeting
// loopback is never a microphone user. The ownPID argument is retained for
// callers but is not compared against stream PIDs: Flatpak apps have their
// own PID namespace where unrelated apps can both be PID 2. Steno's own
// streams are filtered by binary/name instead.
func parsePwDump(data []byte, _ int) ([]AudioSignal, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var objects []pwObject
	if err := dec.Decode(&objects); err != nil {
		return nil, err
	}
	clients := map[int]audioProcess{}
	for _, obj := range objects {
		if obj.Type != "PipeWire:Interface:Client" || obj.Info == nil {
			continue
		}
		clients[obj.ID] = processFromProps(obj.Info.Props)
	}
	var out []AudioSignal
	for _, obj := range objects {
		if obj.Type != "PipeWire:Interface:Node" || obj.Info == nil {
			continue
		}
		props := obj.Info.Props
		if strings.TrimSpace(asString(props["media.class"])) != "Stream/Input/Audio" {
			continue
		}
		if isMonitorCapture(props) {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(obj.Info.State), "running") {
			continue
		}
		proc := processFromProps(props)
		if clientID := asInt(props["client.id"]); clientID != 0 {
			if client, ok := clients[clientID]; ok {
				proc = mergeAudioProcess(proc, client)
			}
		}
		if proc.PID == 0 || ignoreAudioProc(proc.Binary, proc.Name) {
			continue
		}
		out = append(out, AudioSignal(proc))
	}
	return out, nil
}

type pactlSourceOutput struct {
	Index      int            `json:"index"`
	State      string         `json:"state"`
	Corked     any            `json:"corked"`
	Properties map[string]any `json:"properties"`
}

// parsePactlSourceOutputs is the PulseAudio/PipeWire-Pulse fallback when
// pw-dump is unavailable. It reads only source-output JSON and filters
// corked streams and monitor captures.
func parsePactlSourceOutputs(data []byte, _ int) ([]AudioSignal, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var outputs []pactlSourceOutput
	if err := dec.Decode(&outputs); err != nil {
		return nil, err
	}
	var out []AudioSignal
	for _, o := range outputs {
		if truthy(o.Corked) || strings.EqualFold(strings.TrimSpace(o.State), "CORKED") {
			continue
		}
		if isMonitorCapture(o.Properties) {
			continue
		}
		proc := processFromProps(o.Properties)
		if proc.PID == 0 || ignoreAudioProc(proc.Binary, proc.Name) {
			continue
		}
		out = append(out, AudioSignal(proc))
	}
	return out, nil
}
