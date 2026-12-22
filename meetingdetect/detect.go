// Package meetingdetect recognizes active calls from microphone ownership,
// matching invoice processes to known call apps and permissive browser title
// heuristics. It is read-only: it never captures audio, writes configuration
// or touches the network.
package meetingdetect

import "context"

// WindowSignal is one compositor window relevant to call detection.
type WindowSignal struct {
	Class  string
	Title  string
	PID    int
	Hidden bool
	// Binary is the process executable base name without .exe when the
	// platform can resolve it (Windows). Empty on Linux, where window class
	// and PID matching are used.
	Binary string
}

// AudioSignal is one application process currently holding an active
// microphone capture stream.
type AudioSignal struct {
	PID    int
	Binary string
	Name   string
}

// Snapshot is the platform-agnostic input to Classify.
type Snapshot struct {
	Windows []WindowSignal
	Audio   []AudioSignal
}

// Result is one detection outcome. Confidence is 0..1. Detected is true at
// or above ConfidenceThreshold.
type Result struct {
	Detected   bool    `json:"detected"`
	App        string  `json:"app,omitempty"`
	Label      string  `json:"label,omitempty"`
	Title      string  `json:"title,omitempty"`
	Confidence float64 `json:"confidence"`
	Reason     string  `json:"reason,omitempty"`
}

// ConfidenceThreshold is the minimum confidence that counts as a meeting.
const ConfidenceThreshold = 0.60

// Detect probes the current platform and classifies the snapshot.
func Detect(ctx context.Context) Result {
	return Classify(probe(ctx))
}
