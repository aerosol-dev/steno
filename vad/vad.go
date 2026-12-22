// Package vad is the shared energy-based voice-activity detector.
//
// It is deliberately simple - no ML: 20ms frame RMS, an adaptive threshold
// (max absolute floor, p10 of the last ~10s of frames x sensitivity),
// voiced-frame runs padded/merged into speech spans, and a minimum voiced
// frame count so a lone breath blip is not treated as speech.
//
// Both shared by:
//   - live/   dictation live preview + final VAD-segmented decode
//   - meetings/ chunked channel ASR (speech spans -> overlapping windows)
package vad

import (
	"encoding/binary"
	"math"
	"sort"
)

const (
	// FrameRMSFloor is the absolute minimum voiced threshold (0.002 ≈
	// -54 dBFS). Paired with DC-removed frame RMS and the relative noise
	// floor, quiet microphones still register while ambient bursts remain
	// well below MinSpeechPeak.
	FrameRMSFloor = 0.002
	// DefaultSensitivity is the noise-floor multiplier default
	// (config asr.vad_sensitivity).
	DefaultSensitivity = 2.2
	// FloorWindowSec is the trailing window used for the noise-floor p10.
	FloorWindowSec = 10
	// MinVoicedFrames: a merged speech span needs at least 8 x 20ms =
	// 160ms of voiced frames, else it is a noise blip.
	MinVoicedFrames = 8
	// MinSpeechPeak is the minimum peak frame RMS for a window worth
	// decoding (0.020). Ambient bursts can pass the adaptive floor at
	// 0.006 and Parakeet decodes them as "Yeah."; measured real speech
	// peaks are >= ~0.02 (normal speech 0.05-0.27).
	MinSpeechPeak = 0.020

	// FrameDurMS is the analysis frame size.
	FrameDurMS = 20
	// PadFrames pads speech spans by 160ms each side.
	PadFrames = 8
	// MergeGapFrames merges voiced runs closer than 500ms apart.
	MergeGapFrames = 25
)

// Span is a byte range of speech within the source PCM (s16le mono).
type Span struct {
	Start int
	End   int
}

// FrameRMS returns the DC-removed RMS amplitude (normalized 0..1) of one
// PCM frame. A constant offset (common on USB and far-field microphones)
// reads as silence instead of biasing the noise floor and energy gate.
func FrameRMS(f []byte) float64 {
	n := len(f) / 2
	if n == 0 {
		return 0
	}
	var mean float64
	for i := 0; i < n; i++ {
		mean += float64(int16(binary.LittleEndian.Uint16(f[i*2:i*2+2]))) / 32768
	}
	mean /= float64(n)
	var sum float64
	for i := 0; i < n; i++ {
		v := float64(int16(binary.LittleEndian.Uint16(f[i*2:i*2+2])))/32768 - mean
		sum += v * v
	}
	return math.Sqrt(sum / float64(n))
}

// HasSpeechEnergy reports whether pcm has at least MinVoicedFrames (160ms)
// of frames above MinSpeechPeak. One stray noise spike is not enough to
// let Parakeet hallucinate on a mostly quiet window.
func HasSpeechEnergy(pcm []byte, rate int) bool {
	return VoicedFrames(pcm, rate, MinSpeechPeak) >= MinVoicedFrames
}

// PeakRMS returns the highest 20ms frame RMS in pcm.
func PeakRMS(pcm []byte, rate int) float64 {
	frameBytes := rate * 2 / 50
	if frameBytes <= 0 {
		return 0
	}
	peak := 0.0
	for off := 0; off+frameBytes <= len(pcm); off += frameBytes {
		if r := FrameRMS(pcm[off : off+frameBytes]); r > peak {
			peak = r
		}
	}
	return peak
}

// noiseFloor returns the p10 frame RMS over the last FloorWindowSec of pcm.
func noiseFloor(pcm []byte, rate int) (floor float64, ok bool) {
	frameBytes := rate * 2 / 50 // 20ms
	if frameBytes <= 0 {
		return 0, false
	}
	n := len(pcm) / frameBytes
	if n == 0 {
		return 0, false
	}
	maxFrames := FloorWindowSec * rate / 20
	start := 0
	if n > maxFrames {
		start = n - maxFrames
	}
	vals := make([]float64, 0, n-start)
	for i := start; i < n; i++ {
		vals = append(vals, FrameRMS(pcm[i*frameBytes:(i+1)*frameBytes]))
	}
	sort.Float64s(vals)
	return vals[len(vals)/10], true
}

// Threshold returns max(FrameRMSFloor, p10(frame RMS over the last ~10s) x
// mult). mult defaults to DefaultSensitivity when <= 0.
func Threshold(pcm []byte, rate int, mult float64) float64 {
	if mult <= 0 {
		mult = DefaultSensitivity
	}
	floor, ok := noiseFloor(pcm, rate)
	if !ok {
		return FrameRMSFloor
	}
	th := floor * mult
	if th < FrameRMSFloor {
		th = FrameRMSFloor
	}
	return th
}

// SpeechThreshold is Threshold capped at MinSpeechPeak when the observed
// noise floor is at or below that peak. A window containing only continuous
// speech otherwise treats its own p10 (speech dips) as the noise floor and
// raises the threshold above all speech, delaying the first live words until
// a pause arrives. Capping to MinSpeechPeak keeps ambient noise (below
// 0.020) out while still letting speech frames through immediately. When
// the measured floor is genuinely above MinSpeechPeak (loud environment),
// the uncapped adaptive threshold is preserved.
func SpeechThreshold(pcm []byte, rate int, mult float64) float64 {
	if mult <= 0 {
		mult = DefaultSensitivity
	}
	floor, ok := noiseFloor(pcm, rate)
	if !ok {
		return FrameRMSFloor
	}
	th := floor * mult
	if th < FrameRMSFloor {
		th = FrameRMSFloor
	}
	if floor <= MinSpeechPeak && th > MinSpeechPeak {
		th = MinSpeechPeak
	}
	return th
}

// VoicedFrames counts 20ms frames whose RMS exceeds thresh.
func VoicedFrames(pcm []byte, rate int, thresh float64) int {
	frameBytes := rate * 2 / 50
	if frameBytes <= 0 {
		return 0
	}
	n := 0
	for off := 0; off+frameBytes <= len(pcm); off += frameBytes {
		if FrameRMS(pcm[off:off+frameBytes]) > thresh {
			n++
		}
	}
	return n
}

// SpeechSpans splits PCM into speech byte ranges: voiced runs padded by
// 160ms each side, runs closer than 500ms merged, timestamps relative to
// pcm. Returns nil when nothing qualifies as speech.
func SpeechSpans(pcm []byte, rate int, thresh float64) []Span {
	frameBytes := rate * 2 / 50 // 20ms
	if frameBytes <= 0 {
		return nil
	}
	n := len(pcm) / frameBytes
	if n == 0 {
		return nil
	}
	type rng struct{ a, b, voiced int } // frame indices, inclusive
	var runs []rng
	for i := 0; i < n; {
		if FrameRMS(pcm[i*frameBytes:(i+1)*frameBytes]) <= thresh {
			i++
			continue
		}
		j := i
		for j+1 < n && FrameRMS(pcm[(j+1)*frameBytes:(j+2)*frameBytes]) > thresh {
			j++
		}
		nv := j - i + 1
		a, b := i-PadFrames, j+PadFrames
		if a < 0 {
			a = 0
		}
		if b >= n {
			b = n - 1
		}
		if len(runs) > 0 && a-runs[len(runs)-1].b <= MergeGapFrames {
			if b > runs[len(runs)-1].b {
				runs[len(runs)-1].b = b
			}
			runs[len(runs)-1].voiced += nv
		} else {
			runs = append(runs, rng{a, b, nv})
		}
		i = j + 1
	}
	var out []Span
	for _, r := range runs {
		if r.voiced < MinVoicedFrames {
			continue
		}
		out = append(out, Span{r.a * frameBytes, (r.b + 1) * frameBytes})
	}
	return out
}
