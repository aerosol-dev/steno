package live

import (
	"context"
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

	// feed audio in real time: 20ms chunks every 20ms (like capture)
	go func() {
		chunk := make([]byte, 640) // 20ms @16kHz s16 mono
		for i := 0; i < 50; i++ {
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
