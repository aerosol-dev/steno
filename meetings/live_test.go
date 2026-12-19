package meetings

import (
	"context"
	"testing"
	"time"
)

func TestLiveChannelIncrementalCommit(t *testing.T) {
	// 14s speech -> first Tick decodes 2 chunks (0-10s, 9-14s) and commits
	// the finished first chunk, holding the last chunk as provisional tail.
	tx := &seqTx{texts: []string{"first long chunk", "second tail"}}
	live := NewLiveChannel(ChannelOther, 16000, TranscribeOptions{Model: "parakeet"})
	live.Feed(tonePCM(14))
	snap, committed, err := live.Tick(context.Background(), tx)
	if err != nil {
		t.Fatal(err)
	}
	if committed != 1 || len(live.Committed()) != 1 || live.Committed()[0].Text != "first long chunk" {
		t.Fatalf("committed=%d segs=%+v", committed, live.Committed())
	}
	if snap != "first long chunk second tail" {
		t.Fatalf("snapshot = %q", snap)
	}
	// Next tick with enough new audio must decode only the uncommitted
	// window (committedEnd - overlap .. end), not from byte 0.
	before := tx.lens
	live.Feed(tonePCM(12))
	tx.calls = 0
	tx.texts = []string{"second tail", "fresh words"}
	tx.lens = nil
	snap2, committed2, err := live.Tick(context.Background(), tx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tx.lens) == 0 {
		t.Fatal("no decode call")
	}
	if tx.lens[0] >= len(tonePCM(26)) {
		t.Fatalf("second tick decoded whole buffer (%d bytes); before=%v", tx.lens[0], before)
	}
	if committed2 != 1 || snap2 != "first long chunk second tail fresh words" {
		t.Fatalf("committed2=%d snapshot=%q", committed2, snap2)
	}
	if _, n, err := live.Tick(context.Background(), tx); err != nil || n != 0 {
		t.Fatalf("no-new-PCM tick = n=%d err=%v", n, err)
	}
}

func TestLiveChannelStableTailCommits(t *testing.T) {
	tx := &seqTx{texts: []string{"short phrase", "short phrase"}}
	live := NewLiveChannel(ChannelMe, 16000, TranscribeOptions{Model: "parakeet"})
	live.Feed(tonePCM(0.8))
	snap, n, err := live.Tick(context.Background(), tx)
	if err != nil || n != 0 || snap != "short phrase" {
		t.Fatalf("tick1: snap=%q n=%d err=%v", snap, n, err)
	}
	silence := make([]byte, 3200) // 0.1s new audio, still same speech region
	live.Feed(silence)
	snap, n, err = live.Tick(context.Background(), tx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 || snap != "short phrase" || len(live.Committed()) != 1 {
		t.Fatalf("tick2: snap=%q n=%d committed=%+v", snap, n, live.Committed())
	}
	if live.Committed()[0].T1 <= 0 {
		t.Fatalf("committed times = %+v", live.Committed()[0])
	}
}

func TestLiveChannelSegmentsAndMerge(t *testing.T) {
	tx := &seqTx{texts: []string{"first long chunk", "second tail"}}
	live := NewLiveChannel(ChannelOther, 16000, TranscribeOptions{Model: "parakeet"})
	live.Feed(tonePCM(14))
	if _, _, err := live.Tick(context.Background(), tx); err != nil {
		t.Fatal(err)
	}
	segs := live.Segments()
	if len(segs) != 2 || segs[0].Text != "first long chunk" || segs[0].Provisional ||
		segs[1].Text != "second tail" || !segs[1].Provisional {
		t.Fatalf("segments = %+v", segs)
	}
	if segs[0].Channel != ChannelOther || segs[1].T0Ms <= 0 {
		t.Fatalf("segment metadata = %+v", segs)
	}
	merged := MergeLiveSegments(
		[]LiveSegment{{Channel: ChannelOther, T0Ms: 5000, Text: "other later"}},
		[]LiveSegment{{Channel: ChannelMe, T0Ms: 1000, Text: "me first"}, {Channel: ChannelOther, T0Ms: 3000, Text: "other next"}},
	)
	if len(merged) != 3 || merged[0].Text != "me first" || merged[1].Text != "other next" || merged[2].Text != "other later" {
		t.Fatalf("merged = %+v", merged)
	}
}

func TestLiveChannelFinalizeReusesCommittedChunks(t *testing.T) {
	tx := &seqTx{texts: []string{"first long chunk", "second tail", "final tail"}}
	live := NewLiveChannel(ChannelOther, 16000, TranscribeOptions{Model: "parakeet"})
	full := tonePCM(14)
	live.Feed(full)
	if _, _, err := live.Tick(context.Background(), tx); err != nil {
		t.Fatal(err)
	}
	if len(live.Committed()) != 1 {
		t.Fatalf("committed after tick = %+v", live.Committed())
	}
	segs, err := live.Finalize(context.Background(), tx, full)
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) != 2 || segs[0].Text != "first long chunk" || segs[1].Text != "final tail" {
		t.Fatalf("final segments = %+v", segs)
	}
	if len(tx.lens) != 3 {
		t.Fatalf("decode calls = %d, want 2 tick + 1 finalize", len(tx.lens))
	}
	if tx.lens[2] >= len(full) {
		t.Fatalf("finalize decoded whole buffer: %d >= %d", tx.lens[2], len(full))
	}
	if segs[1].T1Bytes <= segs[0].T1Bytes || segs[1].T0 != segs[0].T1 {
		t.Fatalf("final timing = %+v", segs)
	}
}

func TestClampOverlapDropsSegmentInsideOverlap(t *testing.T) {
	committed := []TranscribedSegment{{
		Channel: ChannelOther, T0: 0, T1: 11000 * time.Millisecond,
		T0Bytes: 0, T1Bytes: 352000, Text: "already done",
	}}
	// Segment entirely within the 1s overlap must be dropped, not clamped
	// to T0 > T1 (the invalid segment times bug).
	segs := []TranscribedSegment{{
		Channel: ChannelOther, T0: 10500 * time.Millisecond, T1: 11000 * time.Millisecond,
		T0Bytes: 336000, T1Bytes: 352000, Text: "already done",
	}}
	got := clampOverlapSegments(segs, committed, 352000, 16000)
	if len(got) != 0 {
		t.Fatalf("overlap-only segment kept: %+v", got)
	}
	// Segment crossing the boundary is clamped to start at committedEnd.
	segs = []TranscribedSegment{{
		Channel: ChannelOther, T0: 10800 * time.Millisecond, T1: 12000 * time.Millisecond,
		T0Bytes: 345600, T1Bytes: 384000, Text: "already done fresh words",
	}}
	got = clampOverlapSegments(segs, committed, 352000, 16000)
	if len(got) != 1 || got[0].T0 != 11*time.Second || got[0].T1 != 12*time.Second ||
		got[0].T0Bytes != 352000 || got[0].Text != "fresh words" {
		t.Fatalf("clamped segment = %+v", got)
	}
}

func TestLivePreviewIntervalDefaults(t *testing.T) {
	if got := LivePreviewIntervalMS(0, false); got != 2000 {
		t.Fatalf("cpu auto = %d, want 2000", got)
	}
	if got := LivePreviewIntervalMS(0, true); got != 1000 {
		t.Fatalf("gpu auto = %d, want 1000", got)
	}
	if got := LivePreviewIntervalMS(3000, true); got != 3000 {
		t.Fatalf("explicit = %d, want 3000", got)
	}
	if got := LivePreviewIntervalMS(200, false); got != 2000 {
		t.Fatalf("invalid fallback = %d, want 2000", got)
	}
}
