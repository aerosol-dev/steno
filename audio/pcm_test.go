package audio

import (
	"encoding/binary"
	"math"
	"testing"
)

func float32Frames(rate, channels, frames int, left, right float32) []byte {
	out := make([]byte, 0, frames*channels*4)
	var b [4]byte
	for i := 0; i < frames; i++ {
		binary.LittleEndian.PutUint32(b[:], math.Float32bits(left))
		out = append(out, b[:]...)
		if channels > 1 {
			binary.LittleEndian.PutUint32(b[:], math.Float32bits(right))
			out = append(out, b[:]...)
		}
	}
	return out
}

func s16Frames(values []int16) []byte {
	out := make([]byte, len(values)*2)
	for i, v := range values {
		binary.LittleEndian.PutUint16(out[i*2:], uint16(v))
	}
	return out
}

func TestPCMConverter48kStereoFloatTo16kMono(t *testing.T) {
	c, err := newPCMConverter(48000, 2, 32, true, 16000)
	if err != nil {
		t.Fatal(err)
	}
	raw := float32Frames(48000, 2, 48000, 0.4, 0.2) // 1 second
	var out []byte
	// Feed in uneven chunks to exercise partial-frame handling.
	for len(raw) > 0 {
		n := 777
		if n > len(raw) {
			n = len(raw)
		}
		out = append(out, c.Feed(raw[:n])...)
		raw = raw[n:]
	}
	out = append(out, c.Flush()...)
	if len(out) < 31998 || len(out) > 32002 {
		t.Fatalf("output bytes = %d, want about 32000", len(out))
	}
	got := int16(binary.LittleEndian.Uint16(out[:2]))
	want := int16(math.Round(0.3 * 32767))
	if diff := int(got) - int(want); diff < -2 || diff > 2 {
		t.Fatalf("first sample = %d, want about %d", got, want)
	}
}

func TestPCMConverter44100MonoS16To16k(t *testing.T) {
	c, err := newPCMConverter(44100, 1, 16, false, 16000)
	if err != nil {
		t.Fatal(err)
	}
	samples := make([]int16, 44100)
	for i := range samples {
		samples[i] = int16(1000 * math.Sin(2*math.Pi*440*float64(i)/44100))
	}
	out := c.Feed(s16Frames(samples))
	out = append(out, c.Flush()...)
	if len(out) < 31990 || len(out) > 32010 {
		t.Fatalf("output bytes = %d, want about 32000", len(out))
	}
}

func TestPCMConverter16kPassthrough(t *testing.T) {
	c, err := newPCMConverter(16000, 1, 16, false, 16000)
	if err != nil {
		t.Fatal(err)
	}
	in := s16Frames([]int16{0, 1000, -1000, 32767, -32768})
	out := c.Feed(in)
	out = append(out, c.Flush()...)
	if len(out) != len(in) {
		t.Fatalf("output bytes = %d, want %d", len(out), len(in))
	}
	for i := 0; i < len(in); i += 2 {
		got := int16(binary.LittleEndian.Uint16(out[i:]))
		want := int16(binary.LittleEndian.Uint16(in[i:]))
		if diff := int(got) - int(want); diff < -2 || diff > 2 {
			t.Fatalf("sample %d = %d, want %d", i/2, got, want)
		}
	}
}

func TestPCMConverterGainRaisesQuietSpeech(t *testing.T) {
	c, err := newPCMConverter(16000, 1, 32, true, 16000)
	if err != nil {
		t.Fatal(err)
	}
	c.SetGain(3)
	out := c.Feed(float32Frames(16000, 1, 2, 0.005, 0))
	if len(out) < 2 {
		t.Fatalf("output bytes = %d", len(out))
	}
	got := int16(binary.LittleEndian.Uint16(out[:2]))
	want := int16(math.Round(0.015 * 32767))
	if diff := int(got) - int(want); diff < -3 || diff > 3 {
		t.Fatalf("gained sample = %d, want about %d", got, want)
	}
}

func TestPCMConverterAGCNormalizesQuietSpeech(t *testing.T) {
	c, err := newPCMConverter(16000, 1, 32, true, 16000)
	if err != nil {
		t.Fatal(err)
	}
	c.EnableAGC()
	const n = 16000
	raw := make([]byte, 0, n*4)
	var b [4]byte
	for i := 0; i < n; i++ {
		v := float32(0.01 * math.Sin(2*math.Pi*220*float64(i)/16000))
		binary.LittleEndian.PutUint32(b[:], math.Float32bits(v))
		raw = append(raw, b[:]...)
	}
	out := c.Feed(raw)
	out = append(out, c.Flush()...)
	if len(out) < 16000 {
		t.Fatalf("output bytes = %d", len(out))
	}
	start := len(out) - 3200*2 // last 200 ms
	var maxAbs int
	var sum float64
	for i := start; i+1 < len(out); i += 2 {
		v := int(int16(binary.LittleEndian.Uint16(out[i : i+2])))
		abs := v
		if abs < 0 {
			abs = -abs
		}
		if abs > maxAbs {
			maxAbs = abs
		}
		sum += float64(v) * float64(v)
	}
	peak := float64(maxAbs) / 32768
	rms := math.Sqrt(sum/3200) / 32768
	if peak < 0.12 || peak > 0.35 || rms < 0.05 {
		t.Fatalf("AGC peak=%.3f rms=%.3f, want peak 0.12-0.35 and rms >= 0.05", peak, rms)
	}
}

func TestPCMConverterPeakDownmixKeepsLoudestChannel(t *testing.T) {
	c, err := newPCMConverter(16000, 2, 32, true, 16000)
	if err != nil {
		t.Fatal(err)
	}
	c.SetPeakDownmix(true)
	raw := float32Frames(16000, 2, 2, 0.04, 0.4)
	out := c.Feed(raw)
	if len(out) < 4 {
		t.Fatalf("output bytes = %d", len(out))
	}
	first := int16(binary.LittleEndian.Uint16(out[:2]))
	if diff := int(first) - int(int16(math.Round(0.4*32767))); diff < -2 || diff > 2 {
		t.Fatalf("peak downmix sample = %d, want about %d", first, int16(math.Round(0.4*32767)))
	}
}

func TestPCMConverter32BitPCMModerateLevel(t *testing.T) {
	c, err := newPCMConverter(16000, 1, 32, false, 16000)
	if err != nil {
		t.Fatal(err)
	}
	raw := make([]byte, 0, 8)
	for _, v := range []int32{0x20000000, -0x20000000} {
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], uint32(v))
		raw = append(raw, b[:]...)
	}
	out := c.Feed(raw)
	out = append(out, c.Flush()...)
	if len(out) != 4 {
		t.Fatalf("output bytes = %d, want 4", len(out))
	}
	first := int16(binary.LittleEndian.Uint16(out[:2]))
	second := int16(binary.LittleEndian.Uint16(out[2:4]))
	if first != 8192 || second != -8192 {
		t.Fatalf("samples = %d, %d, want 8192, -8192", first, second)
	}
}

func TestPCMConverterRejectsUnsupportedWidth(t *testing.T) {
	if _, err := newPCMConverter(48000, 2, 24, false, 16000); err == nil {
		t.Fatal("24-bit converter unexpectedly succeeded")
	}
}

func TestPCMConverterDCBlockRemovesOffset(t *testing.T) {
	c, err := newPCMConverter(16000, 1, 32, true, 16000)
	if err != nil {
		t.Fatal(err)
	}
	c.EnableDCBlock()
	data := make([]float32, 16000)
	raw := make([]byte, len(data)*4)
	for i := range data {
		data[i] = 0.2 + 0.01*float32(math.Sin(2*math.Pi*220*float64(i)/16000))
		binary.LittleEndian.PutUint32(raw[i*4:], math.Float32bits(data[i]))
	}
	out := c.Feed(raw)
	out = append(out, c.Flush()...)
	// Ignore the initial transient; the tail must be centered near zero.
	start := len(out) - 3200*2
	var sum float64
	for i := start; i+1 < len(out); i += 2 {
		sum += float64(int16(binary.LittleEndian.Uint16(out[i : i+2])))
	}
	mean := sum / (3200 * 32768)
	if math.Abs(mean) > 0.01 {
		t.Fatalf("DC blocked mean = %.4f, want near 0", mean)
	}
}
