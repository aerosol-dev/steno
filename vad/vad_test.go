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
		v := int16(200)
		if (i/2)%2 == 1 {
			v = -200
		}
		binary.LittleEndian.PutUint16(noise[i:], uint16(v))
	}
	if got := Threshold(noise, 16000, DefaultSensitivity); got <= FrameRMSFloor {
		t.Fatalf("noisy threshold = %v, want above floor", got)
	}
}

func TestSpeechThresholdDoesNotTreatSpeechAsNoiseFloor(t *testing.T) {
	// Low-dynamic speech: every 20ms frame is 0.016-0.025 RMS. Standard
	// Threshold uses p10 * 2.2 > the speech peak, so a speech-only live
	// window produces no voiced frames until a pause. SpeechThreshold caps
	// to MinSpeechPeak when the floor is at/below it.
	pcm := lowVarianceSpeech(1.0)
	adaptive := Threshold(pcm, 16000, DefaultSensitivity)
	if adaptive <= 0.03 {
		t.Fatalf("expected uncapped adaptive threshold above speech peak, got %v", adaptive)
	}
	th := SpeechThreshold(pcm, 16000, DefaultSensitivity)
	if th > MinSpeechPeak+1e-9 {
		t.Fatalf("speech threshold = %v, want <= %v", th, MinSpeechPeak)
	}
	if VoicedFrames(pcm, 16000, th) == 0 {
		t.Fatalf("no voiced frames at speech threshold %v", th)
	}
	// Loud ambient floor above MinSpeechPeak keeps the adaptive margin.
	loud := make([]byte, 32000)
	for i := 0; i+1 < len(loud); i += 2 {
		v := int16(1200)
		if (i/2)%2 == 1 {
			v = -1200
		}
		binary.LittleEndian.PutUint16(loud[i:], uint16(v))
	}
	loudTh := SpeechThreshold(loud, 16000, DefaultSensitivity)
	if loudTh <= MinSpeechPeak {
		t.Fatalf("loud floor threshold = %v, want adaptive above MinSpeechPeak", loudTh)
	}
}

func lowVarianceSpeech(sec float64) []byte {
	n := int(16000 * sec)
	buf := make([]byte, n*2)
	for i := 0; i < n; i++ {
		t := float64(i) / 16000
		env := 0.85 + 0.15*math.Sin(2*math.Pi*3*t)
		v := int16(1100 * env * math.Sin(2*math.Pi*220*t))
		binary.LittleEndian.PutUint16(buf[i*2:], uint16(v))
	}
	return buf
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

func TestFrameRMSIgnoresDCOffset(t *testing.T) {
	dc := make([]byte, 640)
	for i := 0; i+1 < len(dc); i += 2 {
		binary.LittleEndian.PutUint16(dc[i:], uint16(int16(4000)))
	}
	if r := FrameRMS(dc); r > 1e-9 {
		t.Fatalf("constant DC frame RMS = %v, want 0", r)
	}
	if VoicedFrames(dc, 16000, MinSpeechPeak) != 0 {
		t.Fatal("DC offset counted as voiced speech")
	}
}
