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
	// Strip the overlap repeated from the last committed segment.
	if len(l.committed) > 0 && len(segs) > 0 {
		prev := l.committed[len(l.committed)-1].Text
		segs[0].Text = strings.TrimSpace(stripOverlapPrefix(segs[0].Text, prev))
		filtered := segs[:0]
		for _, s := range segs {
			if strings.TrimSpace(s.Text) != "" {
				filtered = append(filtered, s)
			}
		}
		segs = filtered
	}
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

func durationForBytes(n, rate int) time.Duration {
	return time.Duration(int64(n) * int64(time.Second) / int64(rate*2))
}
