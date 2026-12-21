package audio

import "time"

// Options configures one recording session.
type Options struct {
	// Device is the OS-specific capture target. Empty = system default.
	// On PipeWire this is a node id or name passed to pw-record --target;
	// on PulseAudio fallback, a source name for parec --device.
	// On Windows this is a WASAPI endpoint id, optionally prefixed with
	// "loopback:" for render-endpoint loopback capture.
	// For Linux system-audio capture (phase 2), set this to "<sink>.monitor".
	Device string

	SampleRate int // 16000 in v1
	Channels   int // 1 (mono) in v1
}

func (o *Options) fillDefaults() {
	if o.SampleRate == 0 {
		o.SampleRate = 16000
	}
	if o.Channels == 0 {
		o.Channels = 1
	}
}

// Duration converts a PCM byte count into wall-clock length.
func (o Options) Duration(pcmBytes int) time.Duration {
	bytesPerFrame := o.Channels * 2 // s16le: 2 bytes per sample per channel
	frames := pcmBytes / bytesPerFrame
	return time.Duration(frames) * time.Second / time.Duration(o.SampleRate)
}
