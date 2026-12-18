// Package meetings is the phase 2 meeting pipeline: dual-channel capture
// (mic + system loopback), channel labels, chunked ASR, transcripts and
// notes.
//
// This first slice is the capture foundation: Start spawns two audio
// recorders concurrently (mic = channel "me", system monitor = channel
// "other"); Stop returns both PCM buffers. Audio itself is the shared
// mono 16 kHz s16le wire format, so the same ASR engines consume either
// channel.
package meetings

import (
	"context"
	"fmt"
	"time"

	"steno/audio"
)

// Channel is a channel-based speaker label.
type Channel string

const (
	ChannelMe    Channel = "me"    // microphone (the local user)
	ChannelOther Channel = "other" // system loopback (everyone else)
)

// CaptureOptions configures a dual-channel capture.
type CaptureOptions struct {
	// MicDevice is the mic capture target; empty means the system default
	// source (pw-record/parec default).
	MicDevice string
	// SystemDevice is the loopback source; empty resolves the default
	// sink's `.monitor` source via audio.DefaultSystemSource.
	SystemDevice string
	SampleRate   int // 16000 when zero
	Channels     int // 1 when zero
}

func (o *CaptureOptions) fillDefaults() {
	if o.SampleRate == 0 {
		o.SampleRate = 16000
	}
	if o.Channels == 0 {
		o.Channels = 1
	}
}

// CaptureResult is the stopped audio from both channels.
type CaptureResult struct {
	MicDevice    string        `json:"micDevice"`
	SystemDevice string        `json:"systemDevice"`
	SampleRate   int           `json:"sampleRate"`
	Channels     int           `json:"channels"`
	Duration     time.Duration `json:"duration"`
	MicPCM       []byte        `json:"-"`
	SystemPCM    []byte        `json:"-"`
}

// Capture is one running dual-channel recording.
type Capture struct {
	opts   CaptureOptions
	mic    *audio.Recorder
	system *audio.Recorder
	start  time.Time
}

// Start launches mic and system-loopback capture concurrently.
func Start(ctx context.Context, opts CaptureOptions) (*Capture, error) {
	opts.fillDefaults()
	if opts.SystemDevice == "" {
		src, err := audio.DefaultSystemSource(ctx)
		if err != nil {
			return nil, fmt.Errorf("meetings: system audio source: %w", err)
		}
		opts.SystemDevice = src
	}
	mic, err := audio.Start(ctx, audio.Options{
		Device:     opts.MicDevice,
		SampleRate: opts.SampleRate,
		Channels:   opts.Channels,
	})
	if err != nil {
		return nil, fmt.Errorf("meetings: start mic capture: %w", err)
	}
	sys, err := audio.Start(ctx, audio.Options{
		Device:     opts.SystemDevice,
		SampleRate: opts.SampleRate,
		Channels:   opts.Channels,
	})
	if err != nil {
		mic.Cancel()
		return nil, fmt.Errorf("meetings: start system capture: %w", err)
	}
	return &Capture{opts: opts, mic: mic, system: sys, start: time.Now()}, nil
}

// Options returns the normalized capture options (including the resolved
// system source name).
func (c *Capture) Options() CaptureOptions { return c.opts }

// Duration is how long capture has been running (or ran after Stop).
func (c *Capture) Duration() time.Duration {
	if c.mic == nil {
		return 0
	}
	m := c.mic.Duration()
	s := c.system.Duration()
	if s > m {
		return s
	}
	return m
}

// Stop gracefully finishes both capture processes and returns their PCM.
func (c *Capture) Stop() (CaptureResult, error) {
	micPCM, micErr := c.mic.Stop()
	sysPCM, sysErr := c.system.Stop()
	result := CaptureResult{
		MicDevice:    c.opts.MicDevice,
		SystemDevice: c.opts.SystemDevice,
		SampleRate:   c.opts.SampleRate,
		Channels:     c.opts.Channels,
		Duration:     c.Duration(),
		MicPCM:       micPCM,
		SystemPCM:    sysPCM,
	}
	if micErr != nil || sysErr != nil {
		return result, fmt.Errorf("meetings: capture stop: mic=%v system=%v", micErr, sysErr)
	}
	return result, nil
}

// Cancel hard-kills both capture processes and discards audio.
func (c *Capture) Cancel() {
	if c.mic != nil {
		c.mic.Cancel()
	}
	if c.system != nil {
		c.system.Cancel()
	}
}
