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

func TestParsePactlSinksJSON(t *testing.T) {
	data := []byte(`[
		{"name":"alsa_output.headset","description":"G733 Headset","monitor_source":"alsa_output.headset.monitor"},
		{"name":"null.sink","description":"","monitor_source":""}
	]`)
	srcs, err := parsePactlSinksJSON(data, "alsa_output.headset")
	if err != nil {
		t.Fatal(err)
	}
	if len(srcs) != 2 {
		t.Fatalf("sources = %+v", srcs)
	}
	if srcs[0].ID != "alsa_output.headset.monitor" || srcs[0].Label != "G733 Headset" || !srcs[0].Default {
		t.Fatalf("src0 = %+v", srcs[0])
	}
	if srcs[1].ID != "null.sink.monitor" || srcs[1].Default {
		t.Fatalf("src1 = %+v", srcs[1])
	}
}

func TestParsePactlSourcesJSON(t *testing.T) {
	data := []byte(`[
		{"name":"alsa_input.mic","description":"QuadCast","monitor_of_sink":null},
		{"name":"alsa_output.sink.monitor","description":"Monitor","monitor_of_sink":"alsa_output.sink"}
	]`)
	srcs, err := parsePactlSourcesJSON(data, "alsa_input.mic")
	if err != nil {
		t.Fatal(err)
	}
	if len(srcs) != 1 || srcs[0].ID != "alsa_input.mic" || srcs[0].Label != "QuadCast" || !srcs[0].Default {
		t.Fatalf("sources = %+v", srcs)
	}
}
