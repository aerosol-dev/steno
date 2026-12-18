package live

import (
	"context"
	"encoding/binary"
	"math"
	"sync/atomic"
	"testing"
	"time"

	"steno"
)

// instantTx is a fake transcriber that answers immediately, so the test
// measures the SCHEDULE (tick + min-new-audio gating), not inference.
type instantTx struct{}

func (instantTx) Transcribe(_ context.Context, pcm []byte, _ steno.AudioFormat) (steno.Transcript, error) {
	return steno.Transcript{
		Text:     "hello",
		Segments: []steno.Segment{{Text: "hello"}},
	}, nil
}

// TestFirstWordsAppearQuickly pins the low-latency live schedule: the
// first preview must land well under a second (liveTick 350ms, minNew
// 0.3s — previously liveTick 900ms + minNew 2s → ~3s before first words).
func TestFirstWordsAppearQuickly(t *testing.T) {
	updates := make(chan string, 16)
	start := time.Now()
	sess, err := Start(instantTx{}, 16000, Callbacks{OnUpdate: func(s string) {
		select {
		case updates <- s:
		default:
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Stop()

	// feed audio in real time: 20ms chunks every 20ms (like capture).
	// Non-silent tone so the speech-energy gate admits the window.
	go func() {
		chunk := make([]byte, 640) // 20ms @16kHz s16 mono
		for i := 0; i < 50; i++ {
			for s := 0; s < 320; s++ {
				v := int16(4000 * math.Sin(2*math.Pi*220*float64(i*320+s)/16000))
				binary.LittleEndian.PutUint16(chunk[s*2:], uint16(v))
			}
			sess.Feed(chunk)
			time.Sleep(20 * time.Millisecond)
		}
	}()

	select {
	case <-updates:
		if d := time.Since(start); d > 900*time.Millisecond {
			t.Fatalf("first live update took %v, want < 900ms", d)
		}
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("no live update within 1.5s")
	}
}

func TestStripOverlapPrefixLongAndNormalized(t *testing.T) {
	cases := []struct {
		name, tail, confirmed, want string
	}{
		{"basic 2 words", "out quickly", ".......", "out quickly"},
		{"overlap 5 words", "let's test this out. and more", "Alright, let's test this out.",
			"and more"},
		{"capital at edge", "Hello world", "well hello world", ""},
		{"punctuation at edge", "world, next", "hello world", "next"},
		{"no overlap", "brand new words", "completely unrelated stuff", "brand new words"},
		{"overlap 12 words", "a b c d e f g h i j k l tail", "x y a b c d e f g h i j k l", "tail"},
	}
	for _, tc := range cases {
		// weird first case: check just no-panic shape (confirmed junk)
		got := stripOverlapPrefix(tc.tail, tc.confirmed)
		if tc.name == "basic 2 words" {
			if got != tc.want {
				t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
			}
			continue
		}
		if got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}

func TestStripOverlapKeepsWhenNoMatch(t *testing.T) {
	got := stripOverlapPrefix("the quick brown fox", "hello world")
	if got != "the quick brown fox" {
		t.Fatalf("got %q", got)
	}
}

// countingTx always returns text (like a hallucination) and counts calls.
type countingTx struct{ calls atomic.Int32 }

func (c *countingTx) Transcribe(context.Context, []byte, steno.AudioFormat) (steno.Transcript, error) {
	c.calls.Add(1)
	return steno.Transcript{Text: "Thank you.", Segments: []steno.Segment{{Text: "Thank you."}}}, nil
}

// TestSilenceGateBlocksHallucinations: feeding silence must not call the
// transcriber at all (Parakeet hallucinated "Yeah."/"Thank you." on noise).
func TestSilenceGateBlocksHallucinations(t *testing.T) {
	var tx countingTx
	updates := make(chan string, 8)
	sess, err := Start(&tx, 16000, Callbacks{OnUpdate: func(s string) { updates <- s }})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		quiet := make([]byte, 640) // 20ms of digital silence
		for i := 0; i < 90; i++ {  // 1.8s
			sess.Feed(quiet)
			time.Sleep(20 * time.Millisecond)
		}
	}()
	select {
	case u := <-updates:
		t.Fatalf("update %q on silence — hallucination gate failed", u)
	case <-time.After(1200 * time.Millisecond):
	}
	if n := tx.calls.Load(); n != 0 {
		t.Fatalf("transcriber called %d times on silence", n)
	}
	sess.Stop()
}
