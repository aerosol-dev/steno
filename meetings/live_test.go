package meetings

import (
	"context"
	"testing"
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
