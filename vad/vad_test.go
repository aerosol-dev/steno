package vad

import (
	"encoding/binary"
	"math"
	"testing"
)

func tonePCM(sec float64) []byte {
	n := int(16000 * sec)
	buf := make([]byte, n*2)
	for i := 0; i < n; i++ {
		t := float64(i) / 16000
		env := math.Abs(math.Sin(2 * math.Pi * 2.5 * t))
		v := int16(4000 * env * math.Sin(2*math.Pi*220*t))
		binary.LittleEndian.PutUint16(buf[i*2:], uint16(v))
	}
	return buf
}

func TestSpeechSpansSplitsAndDropsSilence(t *testing.T) {
	pcm := append(append(tonePCM(0.5), make([]byte, 32000)...), tonePCM(0.5)...)
	spans := SpeechSpans(pcm, 16000, FrameRMSFloor)
	if len(spans) != 2 {
		t.Fatalf("spans = %d, want 2", len(spans))
	}
	for i, sp := range spans {
		if l := sp.End - sp.Start; l < 15000 || l > 22000 {
			t.Errorf("span %d len %d", i, l)
		}
	}
	if got := SpeechSpans(make([]byte, 32000), 16000, FrameRMSFloor); got != nil {
		t.Fatalf("silence spans = %+v, want nil", got)
	}
}

func TestThresholdAdapts(t *testing.T) {
	silence := Threshold(make([]byte, 32000), 16000, DefaultSensitivity)
	if silence != FrameRMSFloor {
		t.Fatalf("silence threshold = %v, want floor", silence)
	}
	noise := make([]byte, 32000)
	for i := 0; i+1 < len(noise); i += 2 {
		binary.LittleEndian.PutUint16(noise[i:], uint16(200))
	}
	if got := Threshold(noise, 16000, DefaultSensitivity); got <= FrameRMSFloor {
		t.Fatalf("noisy threshold = %v, want above floor", got)
	}
}

func TestHasSpeechEnergy(t *testing.T) {
	if HasSpeechEnergy(make([]byte, 32000), 16000) {
		t.Fatal("silence has energy")
	}
	if !HasSpeechEnergy(tonePCM(0.5), 16000) {
		t.Fatal("tone should have speech energy")
	}
	// One loud click in otherwise quiet audio is not speech energy.
	quiet := make([]byte, 16000)
	for i := 0; i+1 < len(quiet); i += 2 {
		binary.LittleEndian.PutUint16(quiet[i:], uint16(int16(300)))
	}
	binary.LittleEndian.PutUint16(quiet[8000:], uint16(int16(2000)))
	if HasSpeechEnergy(quiet, 16000) {
		t.Fatal("single click should not count as speech energy")
	}
}
