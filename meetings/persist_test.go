package meetings

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"steno/audio"
	"steno/store"
)

func TestDefaultTitle(t *testing.T) {
	now := time.Date(2026, 12, 18, 9, 5, 0, 0, time.Local)
	if got := DefaultTitle(now); got != "Meeting 2026-12-18 09:05" {
		t.Fatalf("title = %q", got)
	}
}

func TestSessionAudioStreamsAndFinalizes(t *testing.T) {
	dir := t.TempDir()
	sa, err := OpenSessionAudio(dir, "sess-1", 16000, 1)
	if err != nil {
		t.Fatal(err)
	}
	mic := tonePCM(0.5)
	sys := tonePCM(0.25)
	if err := sa.WriteMic(mic[:1000]); err != nil {
		t.Fatal(err)
	}
	if err := sa.WriteMic(mic[1000:]); err != nil {
		t.Fatal(err)
	}
	if err := sa.WriteSystem(sys); err != nil {
		t.Fatal(err)
	}
	if sa.MicBytes() != len(mic) || sa.SystemBytes() != len(sys) {
		t.Fatalf("bytes mic=%d sys=%d", sa.MicBytes(), sa.SystemBytes())
	}
	if err := sa.Close(); err != nil {
		t.Fatal(err)
	}
	// WAV headers are valid after streaming close.
	gotMic, rate, ch, err := audio.ReadWAVFile(sa.MicPath)
	if err != nil {
		t.Fatal(err)
	}
	if rate != 16000 || ch != 1 || !bytes.Equal(gotMic, mic) {
		t.Fatalf("mic WAV rate=%d ch=%d len=%d", rate, ch, len(gotMic))
	}
	gotSys, _, _, err := audio.ReadWAVFile(sa.SystemPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotSys, sys) {
		t.Fatalf("system WAV len=%d want %d", len(gotSys), len(sys))
	}
	if err := sa.WriteMic(mic); err == nil {
		t.Fatal("write after close should fail")
	}
}

func TestSessionAudioDiscardRemovesDir(t *testing.T) {
	dir := t.TempDir()
	sa, err := OpenSessionAudio(dir, "sess-2", 16000, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := sa.WriteMic(tonePCM(0.1)); err != nil {
		t.Fatal(err)
	}
	if err := sa.Discard(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "meetings", "sess-2")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("session dir still exists: %v", err)
	}
}

func TestOpenSessionAudioValidation(t *testing.T) {
	if _, err := OpenSessionAudio("", "id", 16000, 1); err == nil {
		t.Fatal("want empty data dir error")
	}
	if _, err := OpenSessionAudio(t.TempDir(), "", 16000, 1); err == nil {
		t.Fatal("want empty session id error")
	}
	if _, err := OpenSessionAudio(t.TempDir(), "id", 0, 1); err == nil {
		t.Fatal("want bad sample rate error")
	}
}

func TestStreamingCaptureToTranscribedSession(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	sess, err := st.CreateSession(ctx, store.Session{
		Title:        "Streaming test",
		Kind:         store.KindMeeting,
		MicDevice:    "mic-1",
		SystemDevice: "sink.monitor",
	})
	if err != nil {
		t.Fatal(err)
	}
	sa, err := OpenSessionAudio(t.TempDir(), sess.ID, 16000, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := sa.WriteMic(tonePCM(0.5)); err != nil {
		t.Fatal(err)
	}
	if err := sa.WriteSystem(tonePCM(0.5)); err != nil {
		t.Fatal(err)
	}
	if err := sa.Close(); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSessionAudio(ctx, sess.ID, "mic-1", "sink.monitor", sa.MicPath, sa.SystemPath); err != nil {
		t.Fatal(err)
	}
	if err := st.EndSession(ctx, sess.ID, 500, store.StatusCompleted); err != nil {
		t.Fatal(err)
	}
	tx := &seqTx{texts: []string{"from mic", "from system"}}
	segs, err := TranscribeSession(ctx, st, tx, sess.ID, TranscribeOptions{Model: "parakeet"})
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) != 2 {
		t.Fatalf("segments = %+v", segs)
	}
	detail, err := st.GetSession(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Segments) != 2 || detail.AudioMic == "" || detail.Status != store.StatusCompleted {
		t.Fatalf("detail = %+v", detail)
	}
}

func TestRemoveSessionAudioDeletesFilesAndClearsPaths(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	sess, err := st.CreateSession(ctx, store.Session{
		Title:        "cleanup",
		Kind:         store.KindMeeting,
		MicDevice:    "mic-1",
		SystemDevice: "sink.monitor",
	})
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	sa, err := OpenSessionAudio(dataDir, sess.ID, 16000, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := sa.WriteMic(tonePCM(0.1)); err != nil {
		t.Fatal(err)
	}
	if err := sa.WriteSystem(tonePCM(0.1)); err != nil {
		t.Fatal(err)
	}
	if err := sa.Close(); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSessionAudio(ctx, sess.ID, "mic-1", "sink.monitor", sa.MicPath, sa.SystemPath); err != nil {
		t.Fatal(err)
	}
	if err := RemoveSessionAudio(ctx, st, sess.ID); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{sa.MicPath, sa.SystemPath} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s still exists: %v", p, err)
		}
	}
	if _, err := os.Stat(sa.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("session dir still exists: %v", err)
	}
	got, err := st.GetSession(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.AudioMic != "" || got.AudioSystem != "" || got.MicDevice != "mic-1" || got.SystemDevice != "sink.monitor" {
		t.Fatalf("session after cleanup = %+v", got)
	}
	// Idempotent: no files/paths left.
	if err := RemoveSessionAudio(ctx, st, sess.ID); err != nil {
		t.Fatal(err)
	}
}
