package meetings

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"steno"
	"steno/audio"
	"steno/store"
	"steno/vad"
)

// TranscribeOptions tunes the final-pass chunked ASR.
type TranscribeOptions struct {
	// MaxChunk is the longest audio window sent to the engine (default
	// 10s; DESIGN phase 2 says 5-10s windows).
	MaxChunk time.Duration
	// Overlap is how much audio consecutive windows share (default 1s).
	Overlap time.Duration
	// VadSensitivity is the adaptive VAD noise-floor multiplier
	// (config asr.vad_sensitivity; default 2.2).
	VadSensitivity float64
	// Model is stored on each segment (e.g. "parakeet").
	Model string
}

func (o *TranscribeOptions) fillDefaults() {
	if o.MaxChunk <= 0 {
		o.MaxChunk = 10 * time.Second
	}
	if o.Overlap < 0 {
		o.Overlap = 0
	}
	if o.Overlap == 0 {
		o.Overlap = time.Second
	}
	if o.Overlap >= o.MaxChunk {
		o.Overlap = o.MaxChunk / 2
	}
	if o.VadSensitivity <= 0 {
		o.VadSensitivity = vad.DefaultSensitivity
	}
}

// TranscribedSegment is one channel-labelled chunk result before storage.
type TranscribedSegment struct {
	Channel Channel
	T0      time.Duration
	T1      time.Duration
	T0Bytes int // byte offset in source PCM (for live commit boundaries)
	T1Bytes int
	Text    string
	Model   string
}

// TranscribeChannel runs final-pass VAD-segmented chunked ASR on one
// channel's mono s16le PCM.
//
// Algorithm (matching docs/meetings.md):
//  1. Find speech spans with the shared adaptive VAD (silence gaps dropped).
//  2. Split each long span into overlapping windows (max chunk 10s, 1s
//     overlap) - short spans are one window.
//  3. Decode each window, strip words repeating the previous window's
//     overlap tail, and emit a timestamped segment covering fresh audio.
//
// Channel labels come from which capture buffer this is ("me" mic,
// "other" system loopback), so no diarization model is needed.
func TranscribeChannel(ctx context.Context, tx steno.Transcriber, channel Channel, pcm []byte, rate int, opts TranscribeOptions) ([]TranscribedSegment, error) {
	if tx == nil {
		return nil, errors.New("meetings: nil transcriber")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(pcm) == 0 {
		return nil, nil
	}
	if rate <= 0 {
		rate = 16000
	}
	opts.fillDefaults()
	byteRate := rate * 2 // mono s16le
	thresh := vad.Threshold(pcm, rate, opts.VadSensitivity)
	spans := vad.SpeechSpans(pcm, rate, thresh)
	if len(spans) == 0 {
		return nil, nil
	}
	maxBytes := int(opts.MaxChunk.Seconds() * float64(byteRate))
	overlapBytes := int(opts.Overlap.Seconds() * float64(byteRate))
	if maxBytes <= 0 {
		maxBytes = byteRate * 10
	}
	if overlapBytes < 0 {
		overlapBytes = 0
	}
	var out []TranscribedSegment
	for _, span := range spans {
		lastText := ""
		coveredEnd := span.Start
		start := span.Start
		for start < span.End {
			end := start + maxBytes
			if end > span.End {
				end = span.End
			}
			// Align to s16 sample boundaries.
			if start%2 != 0 {
				start--
			}
			if end%2 != 0 && end < len(pcm) {
				end++
			}
			// Low-energy guard: ambient clicks can pass the adaptive VAD
			// floor and Parakeet decodes them as "Yeah."/"Thank you.".
			// Require at least 160ms of frames above the speech-energy
			// floor (real speech has plenty; a lone noise spike does not).
			if !vad.HasSpeechEnergy(pcm[start:end], rate) {
				if end >= span.End {
					break
				}
				next := end - overlapBytes
				if next <= start {
					next = end
				}
				start = next
				continue
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			res, err := tx.Transcribe(ctx, pcm[start:end], steno.AudioFormat{SampleRate: rate, Channels: 1})
			if err != nil {
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					return nil, err
				}
				return nil, fmt.Errorf("meetings: transcribe %s %d-%d: %w", channel, start, end, err)
			}
			text := strings.TrimSpace(res.Text)
			if text == "" {
				text = joinSegmentTexts(res.Segments)
			}
			if lastText != "" && text != "" {
				text = stripOverlapPrefix(text, lastText)
			}
			text = strings.TrimSpace(text)
			priorCovered := coveredEnd
			if end > coveredEnd {
				coveredEnd = end
			}
			t0 := time.Duration(priorCovered) * time.Second / time.Duration(byteRate)
			t1 := time.Duration(coveredEnd) * time.Second / time.Duration(byteRate)
			if text != "" {
				out = append(out, TranscribedSegment{
					Channel: channel,
					T0:      t0,
					T1:      t1,
					T0Bytes: priorCovered,
					T1Bytes: coveredEnd,
					Text:    text,
					Model:   opts.Model,
				})
				lastText = text
			}
			if end >= span.End {
				break
			}
			next := end - overlapBytes
			if next <= start {
				next = end
			}
			start = next
		}
	}
	return out, nil
}

func joinSegmentTexts(segs []steno.Segment) string {
	var parts []string
	for _, s := range segs {
		if t := strings.TrimSpace(s.Text); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " ")
}

// stripOverlapPrefix removes words at the start of next that duplicate the
// end of prev (the shared 1s overlap region). Normalized comparison,
// plural-tolerant, up to 12 words - same idea as live/stripOverlapPrefix.
func stripOverlapPrefix(next, prev string) string {
	prevWords := strings.Fields(prev)
	nextWords := strings.Fields(next)
	if len(prevWords) == 0 || len(nextWords) == 0 {
		return next
	}
	maxK := 12
	if len(prevWords) < maxK {
		maxK = len(prevWords)
	}
	if len(nextWords) < maxK {
		maxK = len(nextWords)
	}
	for k := maxK; k >= 1; k-- {
		match := true
		for i := 0; i < k; i++ {
			if overlapWord(nextWords[i]) != overlapWord(prevWords[len(prevWords)-k+i]) {
				match = false
				break
			}
		}
		if match {
			return strings.Join(nextWords[k:], " ")
		}
	}
	return next
}

func overlapWord(w string) string {
	n := strings.Trim(strings.ToLower(w), ".,!?;:\"'()[]{}…–-")
	if len(n) > 3 && strings.HasSuffix(n, "s") && !strings.HasSuffix(n, "ss") {
		n = strings.TrimSuffix(n, "s")
	}
	return n
}

// TranscribeSession runs the final-pass chunked ASR over a saved session's
// mic and system WAV files and replaces its segments transactionally in
// the local store. The transcriber must already be loaded.
func TranscribeSession(ctx context.Context, st *store.Store, tx steno.Transcriber, sessionID string, opts TranscribeOptions) ([]store.Segment, error) {
	if st == nil {
		return nil, errors.New("meetings: nil store")
	}
	detail, err := st.GetSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	var all []TranscribedSegment
	for _, ch := range []struct {
		channel Channel
		path    string
	}{
		{ChannelMe, detail.AudioMic},
		{ChannelOther, detail.AudioSystem},
	} {
		if strings.TrimSpace(ch.path) == "" {
			continue
		}
		pcm, rate, channels, rerr := audio.ReadWAVFile(ch.path)
		if rerr != nil {
			return nil, fmt.Errorf("meetings: read %s: %w", ch.path, rerr)
		}
		if channels != 1 {
			return nil, fmt.Errorf("meetings: %s has %d channels, want mono", ch.path, channels)
		}
		segs, terr := TranscribeChannel(ctx, tx, ch.channel, pcm, rate, opts)
		if terr != nil {
			return nil, terr
		}
		all = append(all, segs...)
	}
	if len(all) == 0 && detail.AudioMic == "" && detail.AudioSystem == "" {
		return nil, errors.New("meetings: session has no audio files")
	}
	return ReplaceTranscribedSegments(ctx, st, sessionID, all)
}

// ReplaceTranscribedSegments converts channel-labelled transcribed chunks
// to store segments, sorts them in elapsed-time order and replaces the
// session's segments transactionally.
func ReplaceTranscribedSegments(ctx context.Context, st *store.Store, sessionID string, segs []TranscribedSegment) ([]store.Segment, error) {
	if st == nil {
		return nil, errors.New("meetings: nil store")
	}
	all := make([]store.Segment, 0, len(segs))
	for _, s := range segs {
		if strings.TrimSpace(s.Text) == "" {
			continue
		}
		all = append(all, store.Segment{
			SessionID: sessionID,
			Channel:   store.Channel(s.Channel),
			T0MS:      s.T0.Milliseconds(),
			T1MS:      s.T1.Milliseconds(),
			Text:      s.Text,
			RawText:   s.Text,
			Model:     s.Model,
		})
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].T0MS != all[j].T0MS {
			return all[i].T0MS < all[j].T0MS
		}
		return all[i].Channel < all[j].Channel
	})
	if err := st.ReplaceSegments(ctx, sessionID, all); err != nil {
		return nil, err
	}
	return all, nil
}
