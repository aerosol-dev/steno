package audio

import (
	"encoding/binary"
	"errors"
	"math"
)

// pcmConverter turns shared-mode Windows mix audio into the project wire
// format: 16 kHz mono s16le PCM. It accepts arbitrary chunk boundaries and
// keeps partial input frames, the resampler position and pending mono
// samples across calls.
type pcmConverter struct {
	srcRate     int
	dstRate     int
	channels    int
	bits        int
	isFloat     bool
	ratio       float64
	nextOut     float64
	pending     []float32
	raw         []byte
	peakDownmix bool
	dcBlock     bool
	dcState     []float32
	dcAlpha     float32
	gain        float32
	agc         bool
	agcEnv      float64
	agcGain     float32
	agcTarget   float64
	agcMin      float64
	agcMax      float64
	agcEnvDecay float64
	agcAttack   float64
	agcRelease  float64
}

func newPCMConverter(srcRate, channels, bits int, isFloat bool, dstRate int) (*pcmConverter, error) {
	if srcRate <= 0 || channels <= 0 || dstRate <= 0 {
		return nil, errors.New("audio: invalid PCM converter parameters")
	}
	if bits != 16 && bits != 32 {
		return nil, errors.New("audio: unsupported sample width")
	}
	if !isFloat && bits != 16 && bits != 32 {
		return nil, errors.New("audio: unsupported PCM format")
	}
	return &pcmConverter{
		srcRate:  srcRate,
		dstRate:  dstRate,
		channels: channels,
		bits:     bits,
		isFloat:  isFloat,
		ratio:    float64(srcRate) / float64(dstRate),
		gain:     1,
	}, nil
}

func (c *pcmConverter) bytesPerSample() int { return c.bits / 8 }
func (c *pcmConverter) frameBytes() int     { return c.channels * c.bytesPerSample() }

func (c *pcmConverter) decodeSample(b []byte) float32 {
	if c.isFloat {
		return math.Float32frombits(binary.LittleEndian.Uint32(b))
	}
	if c.bits == 16 {
		return float32(int16(binary.LittleEndian.Uint16(b))) / 32768
	}
	return float32(float64(int32(binary.LittleEndian.Uint32(b))) / 2147483648)
}

// Feed consumes raw mix-format bytes and returns converted s16le mono PCM.
// SetPeakDownmix selects the channel with the largest absolute sample
// instead of averaging channels. Microphone arrays can leave most channels
// quiet or carry independent capsules; averaging can lose most of the level.
func (c *pcmConverter) SetPeakDownmix(on bool) { c.peakDownmix = on }

// EnableDCBlock removes a constant/slow baseline offset per channel before
// downmix and AGC. It keeps a DC-offset microphone from pinning the AGC
// envelope high or the energy gate on without affecting normal speech.
func (c *pcmConverter) EnableDCBlock() {
	c.dcBlock = true
	if len(c.dcState) != c.channels {
		c.dcState = make([]float32, c.channels)
	}
	// One-pole high-pass time constant ~50ms.
	c.dcAlpha = 1 - float32(math.Exp(-1/(0.05*float64(c.srcRate))))
}

func (c *pcmConverter) decodeChannel(ch int, frame []byte) float32 {
	v := c.decodeSample(frame[ch*c.bytesPerSample() : (ch+1)*c.bytesPerSample()])
	if !c.dcBlock {
		return v
	}
	x := v - c.dcState[ch]
	c.dcState[ch] += c.dcAlpha * x
	return x
}

// SetGain applies a linear preamp before s16 sample clamping.
func (c *pcmConverter) SetGain(gain float32) {
	if gain > 0 {
		c.gain = gain
	}
}

// EnableAGC normalizes the microphone level to a target peak. Quiet
// far-field speech is raised up to maxGain while loud close speech is
// attenuated smoothly, keeping the VAD energy gate reachable regardless of
// microphone gain.
func (c *pcmConverter) EnableAGC() {
	c.agc = true
	c.agcTarget = 0.25
	c.agcMin = 0.25
	c.agcMax = 40
	c.agcGain = 1
	c.agcEnv = 0
	rate := float64(c.dstRate)
	c.agcEnvDecay = math.Exp(-1 / (0.35 * rate))
	c.agcAttack = 1 - math.Exp(-1/(0.03*rate))
	c.agcRelease = 1 - math.Exp(-1/(0.15*rate))
}

func (c *pcmConverter) applyAGC(v float32) float32 {
	abs := float64(v)
	if abs < 0 {
		abs = -abs
	}
	if abs > c.agcEnv {
		c.agcEnv = abs
	} else {
		c.agcEnv *= c.agcEnvDecay
	}
	target := c.agcMax
	if c.agcEnv > 1e-5 {
		target = c.agcTarget / c.agcEnv
	}
	if target < c.agcMin {
		target = c.agcMin
	} else if target > c.agcMax {
		target = c.agcMax
	}
	alpha := c.agcRelease
	if target < float64(c.agcGain) {
		alpha = c.agcAttack
	}
	c.agcGain += float32((target - float64(c.agcGain)) * alpha)
	out := float64(v) * float64(c.agcGain)
	if out > 1 {
		out = math.Tanh(out)
	} else if out < -1 {
		out = -math.Tanh(-out)
	}
	return float32(out)
}

func (c *pcmConverter) Feed(data []byte) []byte {
	c.raw = append(c.raw, data...)
	frameSize := c.frameBytes()
	for len(c.raw) >= frameSize {
		frame := c.raw[:frameSize]
		if c.peakDownmix && c.channels > 1 {
			best := float32(0)
			bestAbs := float32(-1)
			for ch := 0; ch < c.channels; ch++ {
				v := c.decodeChannel(ch, frame)
				abs := v
				if abs < 0 {
					abs = -abs
				}
				if abs > bestAbs {
					bestAbs = abs
					best = v
				}
			}
			c.pending = append(c.pending, best)
		} else {
			var sum float32
			for ch := 0; ch < c.channels; ch++ {
				sum += c.decodeChannel(ch, frame)
			}
			c.pending = append(c.pending, sum/float32(c.channels))
		}
		c.raw = c.raw[frameSize:]
	}
	return c.resample(false)
}

// Flush emits any remaining resampled samples at end of capture.
func (c *pcmConverter) Flush() []byte {
	return c.resample(true)
}

func (c *pcmConverter) resample(flush bool) []byte {
	if len(c.pending) == 0 {
		return nil
	}
	out := make([]byte, 0, int(float64(len(c.pending))/c.ratio)*2+2)
	for c.nextOut < float64(len(c.pending)) {
		i := int(c.nextOut)
		frac := c.nextOut - float64(i)
		v := c.pending[i]
		if i+1 < len(c.pending) {
			v = v*(1-float32(frac)) + c.pending[i+1]*float32(frac)
		}
		if c.agc {
			v = c.applyAGC(v)
		} else {
			v *= c.gain
		}
		out = appendS16(out, v)
		c.nextOut += c.ratio
	}
	drop := int(c.nextOut)
	if drop > len(c.pending) {
		drop = len(c.pending)
	}
	if drop > 0 {
		c.pending = c.pending[drop:]
		c.nextOut -= float64(drop)
	}
	if flush {
		c.pending = nil
		c.nextOut = 0
		c.raw = nil
	}
	return out
}

func appendS16(dst []byte, v float32) []byte {
	if v > 1 {
		v = 1
	} else if v < -1 {
		v = -1
	}
	s := int16(math.Round(float64(v) * 32767))
	return binary.LittleEndian.AppendUint16(dst, uint16(s))
}
