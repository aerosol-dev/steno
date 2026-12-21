//go:build linux

package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"
)

// Table-driven tests: one struct slice of {name, input, want}, one loop.
// This is THE standard Go testing shape - add a case, not a function.
func TestCommandFor(t *testing.T) {
	tests := []struct {
		name     string
		tool     string
		opts     Options
		wantBin  string
		wantArgs []string
	}{
		{
			name:     "pw-record default device",
			tool:     "pw-record",
			opts:     Options{SampleRate: 16000, Channels: 1},
			wantBin:  "pw-record",
			wantArgs: []string{"--raw", "--format", "s16", "--rate", "16000", "--channels", "1", "-"},
		},
		{
			name:     "pw-record explicit target",
			tool:     "pw-record",
			opts:     Options{Device: "62", SampleRate: 16000, Channels: 1},
			wantBin:  "pw-record",
			wantArgs: []string{"--raw", "--format", "s16", "--rate", "16000", "--channels", "1", "--target", "62", "-"},
		},
		{
			name:     "pw-record monitor sink capture",
			tool:     "pw-record",
			opts:     Options{Device: "alsa_output.foo.monitor", SampleRate: 16000, Channels: 1},
			wantBin:  "pw-record",
			wantArgs: []string{"--raw", "--format", "s16", "--rate", "16000", "--channels", "1", "--target", "alsa_output.foo", "--properties", "stream.capture.sink=true", "-"},
		},
		{
			name:     "parec fallback with device",
			tool:     "parec",
			opts:     Options{Device: "alsa_output.monitor", SampleRate: 16000, Channels: 1},
			wantBin:  "parec",
			wantArgs: []string{"--format=s16le", "--rate=16000", "--channels=1", "--device=alsa_output.monitor"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) { // t.Run = subtests: each reports separately
			cmd := commandFor(context.Background(), tc.tool, tc.opts)
			if cmd.Path != tc.wantBin && cmd.Args[0] != tc.wantBin {
				t.Fatalf("binary = %q, want %q", cmd.Args[0], tc.wantBin)
			}
			got := cmd.Args[1:] // Args[0] is the program itself
			if len(got) != len(tc.wantArgs) {
				t.Fatalf("args = %v, want %v", got, tc.wantArgs)
			}
			for i, a := range tc.wantArgs {
				if got[i] != a {
					t.Errorf("args[%d] = %q, want %q", i, got[i], a)
				}
			}
		})
	}
}

func TestDuration(t *testing.T) {
	// 16000 frames/s × 2 bytes × 1 channel → 32000 bytes = exactly 1s.
	opts := Options{SampleRate: 16000, Channels: 1}
	if got := opts.Duration(32000); got.Seconds() != 1 {
		t.Errorf("Duration(32000 bytes) = %v, want 1s", got)
	}
	// Half a second.
	if got := opts.Duration(16000); got.Milliseconds() != 500 {
		t.Errorf("Duration(16000 bytes) = %v, want 500ms", got)
	}
}

func TestWriteWAVHeader(t *testing.T) {
	pcm := []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06} // 3 frames of s16 stereo
	var buf bytes.Buffer
	if err := WriteWAV(&buf, pcm, 16000, 2); err != nil {
		t.Fatal(err)
	}

	b := buf.Bytes()
	if len(b) != 44+len(pcm) {
		t.Fatalf("wav length = %d, want %d", len(b), 44+len(pcm))
	}
	if string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" || string(b[36:40]) != "data" {
		t.Errorf("missing RIFF/WAVE/data markers: %q", b[:12])
	}
	if got := binary.LittleEndian.Uint32(b[40:44]); got != uint32(len(pcm)) {
		t.Errorf("data size = %d, want %d", got, len(pcm))
	}
	if got := binary.LittleEndian.Uint32(b[4:8]); got != uint32(36+len(pcm)) {
		t.Errorf("riff size = %d, want %d", got, 36+len(pcm))
	}
}

func TestReadWAVRoundtrip(t *testing.T) {
	pcm := make([]byte, 3200)
	for i := range pcm {
		pcm[i] = byte(i)
	}
	var buf bytes.Buffer
	if err := WriteWAV(&buf, pcm, 16000, 1); err != nil {
		t.Fatal(err)
	}
	got, rate, channels, err := ReadWAV(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if rate != 16000 || channels != 1 || !bytes.Equal(got, pcm) {
		t.Fatalf("roundtrip rate=%d ch=%d len=%d", rate, channels, len(got))
	}
}

func TestReadWAVRejectsGarbage(t *testing.T) {
	if _, _, _, err := ReadWAV(bytes.NewReader([]byte("not a wav"))); err == nil {
		t.Fatal("want error for garbage")
	}
}

func TestCaptureTarget(t *testing.T) {
	target, sink := captureTarget("alsa_output.foo.monitor")
	if target != "alsa_output.foo" || !sink {
		t.Fatalf("captureTarget monitor = %q, %v", target, sink)
	}
	target, sink = captureTarget("62")
	if target != "62" || sink {
		t.Fatalf("captureTarget device = %q, %v", target, sink)
	}
}
