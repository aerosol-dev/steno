package audio

import "testing"

func TestMonitorSource(t *testing.T) {
	got, err := MonitorSource("alsa_output.usb-headset.analog-stereo")
	if err != nil || got != "alsa_output.usb-headset.analog-stereo.monitor" {
		t.Fatalf("MonitorSource = %q, %v", got, err)
	}
	got, err = MonitorSource("sink.monitor")
	if err != nil || got != "sink.monitor" {
		t.Fatalf("already-monitor = %q, %v", got, err)
	}
	if _, err := MonitorSource("  "); err == nil {
		t.Fatal("want empty sink error")
	}
}

func TestParsePactlInfoDefaultSink(t *testing.T) {
	info := "Server Name: PulseAudio (on PipeWire 1.6.12)\nDefault Sink: alsa_output.pci-0.analog-stereo\nDefault Source: mic\n"
	if got := parsePactlInfoDefaultSink(info); got != "alsa_output.pci-0.analog-stereo" {
		t.Fatalf("sink = %q", got)
	}
	if got := parsePactlInfoDefaultSink("nothing here"); got != "" {
		t.Fatalf("missing sink = %q", got)
	}
}
