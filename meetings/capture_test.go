package meetings

import (
	"context"
	"testing"

	"steno/audio"
)

func TestCaptureOptionsDefaults(t *testing.T) {
	opts := CaptureOptions{}
	opts.fillDefaults()
	if opts.SampleRate != 16000 || opts.Channels != 1 {
		t.Fatalf("defaults = %+v", opts)
	}
	opts2 := CaptureOptions{SampleRate: 48000, Channels: 2}
	opts2.fillDefaults()
	if opts2.SampleRate != 48000 || opts2.Channels != 2 {
		t.Fatalf("explicit values changed: %+v", opts2)
	}
}

func TestStartFailsWithoutSystemSource(t *testing.T) {
	orig := audio.DefaultSystemSource
	t.Cleanup(func() { audio.DefaultSystemSource = orig })
	audio.DefaultSystemSource = func(context.Context) (string, error) {
		return "", audio.ErrUnsupportedSystemAudio
	}
	if _, err := Start(context.Background(), CaptureOptions{}); err == nil {
		t.Fatal("want system source error")
	}
}
