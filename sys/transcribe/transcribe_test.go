//go:build cgo

package transcribe

import (
	"context"
	"encoding/binary"
	"math"
	"os"
	"testing"
	"time"

	"steno/audio"
)

func TestModelOfflineAndStreaming(t *testing.T) {
	modelPath := os.Getenv("STENO_TRANSCRIBE_TEST_MODEL")
	if modelPath == "" {
		t.Skip("set STENO_TRANSCRIBE_TEST_MODEL")
	}
	pcm, rate, channels, err := audio.ReadWAVFile("../../third_party/whisper.cpp/samples/jfk.wav")
	if err != nil {
		t.Fatal(err)
	}
	if rate != 16000 || channels != 1 {
		t.Fatalf("wav = %d Hz %d ch", rate, channels)
	}
	useGPU := os.Getenv("STENO_TRANSCRIBE_TEST_CPU") == ""
	m, err := Load(modelPath, Options{UseGPU: useGPU})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	t.Logf("backend=%s arch=%s variant=%s streaming=%v buffered=%v vocab=%v", m.Backend(), m.arch, m.variant, m.streaming, m.buffered, m.vocabBiased)
	segs, err := m.Transcribe(context.Background(), pcm, rate, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) == 0 || segs[0].Text == "" {
		t.Fatal("empty offline transcript")
	}
	t.Logf("offline: %q", segs[0].Text)
	if !m.SupportsStreaming() {
		return
	}
	s, err := m.NewStream(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	chunk := 3200 // 100ms s16
	var last Snapshot
	for off := 0; off < len(pcm); off += chunk {
		end := off + chunk
		if end > len(pcm) {
			end = len(pcm)
		}
		snap, err := s.Feed(context.Background(), pcm[off:end])
		if err != nil {
			t.Fatal(err)
		}
		if snap.Committed != last.Committed || snap.Tentative != last.Tentative {
			t.Logf("feed %dms: committed=%q tentative=%q", end/32, snap.Committed, snap.Tentative)
		}
		last = snap
	}
	final, err := s.Finalize(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("stream final: committed=%q tentative=%q full=%q", final.Committed, final.Tentative, final.Full)
	if final.Full == "" && final.Committed == "" {
		t.Fatal("empty stream transcript")
	}
}

// keep imports used if test skipped
var _ = binary.LittleEndian
var _ = math.Pi
var _ = time.Second
