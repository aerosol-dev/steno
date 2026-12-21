package meetings

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"testing"
	"time"

	"steno"
	"steno/audio"
	"steno/store"
	"steno/vad"
)

func tonePCM(sec float64) []byte {
	n := int(16000 * sec)
	buf := make([]byte, n*2)
	for i := 0; i < n; i++ {
		t := float64(i) / 16000
		env := math.Abs(math.Sin(2 * math.Pi * 2.5 * t))
		v := int16(4000 * env * math.Sin(2*math.Pi*220*t))
		binary.LittleEndian.PutUint16(buf[i*2:], uint16(v))
	}
	return buf
}

type seqTx struct {
	texts []string
	lens  []int
	calls int
}

func (s *seqTx) Transcribe(_ context.Context, pcm []byte, _ steno.AudioFormat) (steno.Transcript, error) {
	i := s.calls
	s.calls++
	s.lens = append(s.lens, len(pcm))
	if i >= len(s.texts) {
		return steno.Transcript{}, nil
	}
	return steno.Transcript{Text: s.texts[i], Segments: []steno.Segment{{Text: s.texts[i]}}}, nil
}

func TestTranscribeChannelSilenceSkipsDecoder(t *testing.T) {
	tx := &seqTx{}
	segs, err := TranscribeChannel(context.Background(), tx, ChannelMe, make([]byte, 32000), 16000, TranscribeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) != 0 || tx.calls != 0 {
		t.Fatalf("segments=%+v calls=%d, want none", segs, tx.calls)
	}
	// Low-level noise transient (peak ~0.009, below MinSpeechPeak) passes
	// the VAD floor but must not reach the decoder (Parakeet "Yeah.").
	quiet := make([]byte, 16000)
	for i := 0; i+1 < len(quiet); i += 2 {
		binary.LittleEndian.PutUint16(quiet[i:], uint16(int16(300)))
	}
	tx2 := &seqTx{texts: []string{"Yeah."}}
	segs, err = TranscribeChannel(context.Background(), tx2, ChannelMe, quiet, 16000, TranscribeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) != 0 || tx2.calls != 0 {
		t.Fatalf("low-energy noise decoded: segments=%+v calls=%d", segs, tx2.calls)
	}
}

func TestTranscribeChannelChunksAndStripsOverlap(t *testing.T) {
	// 25s of continuous speech-like audio -> 10s, 1s-overlap windows:
	// 0-10s, 9-19s, 18-25s (3 decodes).
	pcm := tonePCM(25)
	tx := &seqTx{
		texts: []string{"alpha beta gamma", "gamma delta", "delta epsilon"},
	}
	segs, err := TranscribeChannel(context.Background(), tx, ChannelOther, pcm, 16000, TranscribeOptions{
		MaxChunk: 10 * time.Second,
		Overlap:  time.Second,
		Model:    "parakeet",
	})
	if err != nil {
		t.Fatal(err)
	}
	if tx.calls != 3 || len(segs) != 3 {
		t.Fatalf("calls=%d segs=%+v, want 3 each (lens=%v)", tx.calls, segs, tx.lens)
	}
	want := []string{"alpha beta gamma", "delta", "epsilon"}
	for i, s := range segs {
		if s.Text != want[i] {
			t.Errorf("seg[%d] text = %q, want %q", i, s.Text, want[i])
		}
		if s.Channel != ChannelOther || s.Model != "parakeet" {
			t.Errorf("seg[%d] = %+v", i, s)
		}
		if s.T1 <= s.T0 {
			t.Errorf("seg[%d] times %v..%v", i, s.T0, s.T1)
		}
	}
	if segs[0].T0 != 0 || segs[0].T1 != 10*time.Second {
		t.Errorf("seg0 times = %v..%v", segs[0].T0, segs[0].T1)
	}
	if segs[1].T0 != 10*time.Second || segs[1].T1 != 19*time.Second {
		t.Errorf("seg1 times = %v..%v", segs[1].T0, segs[1].T1)
	}
	if segs[2].T0 != 19*time.Second || segs[2].T1 != 25*time.Second {
		t.Errorf("seg2 times = %v..%v", segs[2].T0, segs[2].T1)
	}
}

func TestTranscribeChannelDropsSilenceBetweenSpans(t *testing.T) {
	// Two 0.5s speech spans separated by 1s silence; first span starts at
	// 0 after a 0.5s silent lead-in.
	pcm := append(make([]byte, 16000), tonePCM(0.5)...)
	pcm = append(pcm, make([]byte, 32000)...)
	pcm = append(pcm, tonePCM(0.5)...)
	tx := &seqTx{texts: []string{"one", "two"}}
	segs, err := TranscribeChannel(context.Background(), tx, ChannelMe, pcm, 16000, TranscribeOptions{Model: "parakeet"})
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) != 2 || segs[0].Text != "one" || segs[1].Text != "two" {
		t.Fatalf("segments = %+v", segs)
	}
	if segs[0].T0 < 300*time.Millisecond || segs[0].T0 > 400*time.Millisecond {
		t.Errorf("first span should start after lead-in silence minus 160ms pad, t0=%v", segs[0].T0)
	}
	if len(tx.lens) != 2 || tx.lens[0] >= len(pcm) {
		t.Errorf("silence not dropped from decode windows: lens=%v total=%d", tx.lens, len(pcm))
	}
}

func writeTestWAV(path string, pcm []byte) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := audio.WriteWAV(f, pcm, 16000, 1); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func TestTranscribeSessionReplacesSegments(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	// Write a real WAV file for the mic channel.
	dir := t.TempDir()
	// Build a WAV via audio in a temp file; avoid import cycle? store test package can import audio.
	sess, err := st.CreateSession(ctx, store.Session{Title: "t", Kind: store.KindMeeting})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendSegment(ctx, store.Segment{SessionID: sess.ID, Channel: store.ChannelMe, T1MS: 10, Text: "old"}); err != nil {
		t.Fatal(err)
	}
	micPath := dir + "/mic.wav"
	if err := writeTestWAV(micPath, tonePCM(0.5)); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSessionAudio(ctx, sess.ID, "mic", "sys", micPath, ""); err != nil {
		t.Fatal(err)
	}
	tx := &seqTx{texts: []string{"fresh words"}}
	segs, err := TranscribeSession(ctx, st, tx, sess.ID, TranscribeOptions{Model: "parakeet"})
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) != 1 || segs[0].Text != "fresh words" || segs[0].Channel != store.ChannelMe {
		t.Fatalf("segments = %+v", segs)
	}
	got, err := st.GetSession(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Segments) != 1 || got.Segments[0].Text != "fresh words" {
		t.Fatalf("stored segments = %+v", got.Segments)
	}
}

func writeEmptyWAV(path string) (err error) {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	ww, err := audio.NewWAVWriter(f, 16000, 1)
	if err != nil {
		return err
	}
	return ww.Close()
}

func TestTranscribeSessionHandlesEmptyChannelWAV(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	dir := t.TempDir()
	sess, err := st.CreateSession(ctx, store.Session{Title: "silent system", Kind: store.KindMeeting})
	if err != nil {
		t.Fatal(err)
	}
	micPath := dir + "/mic.wav"
	sysPath := dir + "/system.wav"
	if err := writeTestWAV(micPath, tonePCM(0.5)); err != nil {
		t.Fatal(err)
	}
	if err := writeEmptyWAV(sysPath); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSessionAudio(ctx, sess.ID, "mic", "sys", micPath, sysPath); err != nil {
		t.Fatal(err)
	}
	tx := &seqTx{texts: []string{"mic only"}}
	segs, err := TranscribeSession(ctx, st, tx, sess.ID, TranscribeOptions{Model: "parakeet"})
	if err != nil {
		t.Fatalf("TranscribeSession with empty system channel: %v", err)
	}
	if len(segs) != 1 || segs[0].Channel != store.ChannelMe || segs[0].Text != "mic only" {
		t.Fatalf("segments = %+v", segs)
	}
}

func TestTranscribeChannelReturnsContextError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	tx := &seqTx{texts: []string{"x"}}
	if _, err := TranscribeChannel(ctx, tx, ChannelMe, tonePCM(0.5), 16000, TranscribeOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if got := stripOverlapPrefix("world hello", "hello world"); got != "hello" {
		t.Fatalf("strip = %q", got)
	}
	_ = vad.DefaultSensitivity
}
