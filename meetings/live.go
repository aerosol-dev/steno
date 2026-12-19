package meetings

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"steno"
)

// LiveChannel is the incremental live-preview state for one channel.
//
// Instead of re-decoding the whole recording every tick, it only decodes
// from a small overlap before the committed audio boundary through the
// latest captured audio. Finished segments are committed (their end byte
// offset becomes the new boundary) while the last segment stays as a
// provisional tail. Stable single-segment tails also commit when the same
// text appears twice or after a short silence. The final pass at Stop
// still re-decodes everything for the authoritative transcript.
type LiveChannel struct {
	channel Channel
	rate    int
	opts    TranscribeOptions

	pcm          []byte
	committed    []TranscribedSegment
	committedEnd int
	lastScanned  int
	tail         string
	tailSeg      *TranscribedSegment
	tailStable   int
}

// LiveSegment is one dashboard timeline row during live preview: channel
// label, elapsed time in ms and text. Provisional is true for the newest
// uncommitted tail chunk.
type LiveSegment struct {
	Channel     Channel `json:"channel"`
	T0Ms        int64   `json:"t0Ms"`
	T1Ms        int64   `json:"t1Ms"`
	Text        string  `json:"text"`
	Provisional bool    `json:"provisional,omitempty"`
}

// NewLiveChannel creates incremental live state for one channel.
func NewLiveChannel(channel Channel, rate int, opts TranscribeOptions) *LiveChannel {
	if rate <= 0 {
		rate = 16000
	}
	opts.fillDefaults()
	return &LiveChannel{channel: channel, rate: rate, opts: opts}
}

// Feed appends newly captured PCM to the channel buffer.
func (l *LiveChannel) Feed(pcm []byte) {
	if len(pcm) == 0 {
		return
	}
	l.pcm = append(l.pcm, pcm...)
}

// Segments returns the live timeline for this channel: committed segments
// followed by the provisional tail (if any).
func (l *LiveChannel) Segments() []LiveSegment {
	out := make([]LiveSegment, 0, len(l.committed)+1)
	for _, s := range l.committed {
		if strings.TrimSpace(s.Text) == "" {
			continue
		}
		out = append(out, LiveSegment{
			Channel: l.channel,
			T0Ms:    max(0, s.T0.Milliseconds()),
			T1Ms:    max(0, s.T1.Milliseconds()),
			Text:    strings.TrimSpace(s.Text),
		})
	}
	if l.tailSeg != nil && strings.TrimSpace(l.tail) != "" {
		out = append(out, LiveSegment{
			Channel:     l.channel,
			T0Ms:        max(0, l.tailSeg.T0.Milliseconds()),
			T1Ms:        max(0, l.tailSeg.T1.Milliseconds()),
			Text:        strings.TrimSpace(l.tail),
			Provisional: true,
		})
	}
	return out
}

// Sync appends any captured PCM beyond what this live channel has already
// seen. fullPCM must be a prefix-compatible snapshot of the channel's full
// capture buffer (as captured so far).
func (l *LiveChannel) Sync(fullPCM []byte) {
	if len(fullPCM) > len(l.pcm) {
		l.pcm = append(l.pcm, fullPCM[len(l.pcm):]...)
	}
}

// Finalize turns the committed live segments plus the remaining tail into
// the final channel transcript. It decodes only the still-uncommitted
// window (from the last committed boundary minus overlap) over the complete
// capture buffer, strips the repeated overlap, and returns all segments in
// order. It must not run concurrently with Tick.
func (l *LiveChannel) Finalize(ctx context.Context, tx steno.Transcriber, fullPCM []byte) ([]TranscribedSegment, error) {
	if tx == nil {
		return nil, errors.New("meetings: nil transcriber")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	l.Sync(fullPCM)
	if len(l.pcm) == 0 {
		return append([]TranscribedSegment(nil), l.committed...), nil
	}
	byteRate := l.rate * 2
	overlapBytes := int(l.opts.Overlap.Seconds() * float64(byteRate))
	start := l.committedEnd - overlapBytes
	if start < 0 {
		start = 0
	}
	if start%2 != 0 {
		start--
	}
	if start < len(l.pcm) {
		segs, err := TranscribeChannel(ctx, tx, l.channel, l.pcm[start:], l.rate, l.opts)
		if err != nil {
			return nil, err
		}
		offset := durationForBytes(start, l.rate)
		for i := range segs {
			segs[i].T0 += offset
			segs[i].T1 += offset
			segs[i].T0Bytes += start
			segs[i].T1Bytes += start
		}
		segs = clampOverlapSegments(segs, l.committed, l.committedEnd, l.rate)
		for _, s := range segs {
			l.committed = append(l.committed, s)
			if s.T1Bytes > l.committedEnd {
				l.committedEnd = s.T1Bytes
			}
		}
	}
	l.tail = ""
	l.tailSeg = nil
	l.tailStable = 0
	l.lastScanned = len(l.pcm)
	return append([]TranscribedSegment(nil), l.committed...), nil
}

// MergeLiveSegments merges channel timelines in elapsed-time order so the
// live preview looks like the saved transcript timeline.
func MergeLiveSegments(lists ...[]LiveSegment) []LiveSegment {
	total := 0
	for _, list := range lists {
		total += len(list)
	}
	out := make([]LiveSegment, 0, total)
	for _, list := range lists {
		out = append(out, list...)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].T0Ms != out[j].T0Ms {
			return out[i].T0Ms < out[j].T0Ms
		}
		if out[i].Channel != out[j].Channel {
			return out[i].Channel < out[j].Channel
		}
		return false
	})
	return out
}

// Snapshot is the current full preview text (committed + provisional tail).
func (l *LiveChannel) Snapshot() string {
	parts := make([]string, 0, len(l.committed)+1)
	for _, s := range l.committed {
		if t := strings.TrimSpace(s.Text); t != "" {
			parts = append(parts, t)
		}
	}
	if t := strings.TrimSpace(l.tail); t != "" {
		parts = append(parts, t)
	}
	return strings.Join(parts, " ")
}

// Committed returns a copy of the segments committed so far.
func (l *LiveChannel) Committed() []TranscribedSegment {
	return append([]TranscribedSegment(nil), l.committed...)
}

// Tick decodes only the uncommitted window (with overlap), commits finished
// segments, updates the provisional tail, and returns the snapshot and the
// number of newly committed segments. With no new PCM it is a no-op.
func (l *LiveChannel) Tick(ctx context.Context, tx steno.Transcriber) (string, int, error) {
	if tx == nil {
		return "", 0, errors.New("meetings: nil transcriber")
	}
	if len(l.pcm) == l.lastScanned {
		return l.Snapshot(), 0, nil
	}
	l.lastScanned = len(l.pcm)
	byteRate := l.rate * 2
	overlapBytes := int(l.opts.Overlap.Seconds() * float64(byteRate))
	start := l.committedEnd - overlapBytes
	if start < 0 {
		start = 0
	}
	if start%2 != 0 {
		start--
	}
	segs, err := TranscribeChannel(ctx, tx, l.channel, l.pcm[start:], l.rate, l.opts)
	if err != nil {
		return "", 0, err
	}
	// Shift window offsets back into channel timeline.
	for i := range segs {
		segs[i].T0 += durationForBytes(start, l.rate)
		segs[i].T1 += durationForBytes(start, l.rate)
		segs[i].T0Bytes += start
		segs[i].T1Bytes += start
	}
	// Strip repeated overlap text and clamp fresh timestamps to the previous
	// committed boundary, dropping segments that lie entirely in overlap.
	segs = clampOverlapSegments(segs, l.committed, l.committedEnd, l.rate)
	if len(segs) == 0 {
		l.tail = ""
		l.tailSeg = nil
		l.tailStable = 0
		return l.Snapshot(), 0, nil
	}
	commitN := 0
	var tail string
	var tailSeg *TranscribedSegment
	if len(segs) >= 2 {
		// Everything but the newest chunk is stable enough to commit.
		commitN = len(segs) - 1
		tail = segs[len(segs)-1].Text
		segCopy := segs[len(segs)-1]
		tailSeg = &segCopy
		l.tailStable = 0
	} else {
		// One speech chunk: hold it as a tail until identical across two
		// ticks or followed by enough silence to be done.
		tail = segs[0].Text
		if tail == l.tail {
			l.tailStable++
		} else {
			l.tailStable = 0
		}
		segCopy := segs[0]
		tailSeg = &segCopy
		silenceBytes := len(l.pcm) - segs[0].T1Bytes
		if l.tailStable >= 1 || silenceBytes >= byteRate*8/10 {
			commitN = 1
			tail = ""
			tailSeg = nil
			l.tailStable = 0
		}
	}
	newCommitted := 0
	if commitN > 0 {
		for _, s := range segs[:commitN] {
			l.committed = append(l.committed, s)
			if s.T1Bytes > l.committedEnd {
				l.committedEnd = s.T1Bytes
			}
			newCommitted++
		}
	}
	l.tail = strings.TrimSpace(tail)
	l.tailSeg = tailSeg
	return l.Snapshot(), newCommitted, nil
}

// clampOverlapSegments strips words repeated from the previous committed
// segment and keeps only fresh audio after committedEnd. A segment ending
// at or before committedEnd is entirely inside the overlap and is dropped
// (otherwise clamping its T0 past its T1 would create invalid times).
func clampOverlapSegments(segs, committed []TranscribedSegment, committedEnd, rate int) []TranscribedSegment {
	if len(committed) == 0 || len(segs) == 0 {
		return segs
	}
	prev := committed[len(committed)-1].Text
	segs[0].Text = strings.TrimSpace(stripOverlapPrefix(segs[0].Text, prev))
	prevEnd := durationForBytes(committedEnd, rate)
	filtered := make([]TranscribedSegment, 0, len(segs))
	for _, s := range segs {
		if s.T1Bytes <= committedEnd {
			continue
		}
		if s.T0Bytes < committedEnd {
			s.T0 = prevEnd
			s.T0Bytes = committedEnd
		}
		if strings.TrimSpace(s.Text) == "" {
			continue
		}
		filtered = append(filtered, s)
	}
	return filtered
}

// LivePreviewIntervalMS resolves the live transcript update cadence:
// an explicit configured value (500-10000) wins, otherwise auto defaults
// to 1000ms on GPU and 2000ms on CPU.
func LivePreviewIntervalMS(configured int, gpu bool) int {
	if configured >= 500 && configured <= 10000 {
		return configured
	}
	if gpu {
		return 1000
	}
	return 2000
}

func durationForBytes(n, rate int) time.Duration {
	return time.Duration(int64(n) * int64(time.Second) / int64(rate*2))
}
