package audio

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestWAVWriterRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stream.wav")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	ww, err := NewWAVWriter(f, 16000, 1)
	if err != nil {
		t.Fatal(err)
	}
	pcm := make([]byte, 0, 3200)
	for i := 0; i < 1600; i++ {
		pcm = append(pcm, byte(i&0xff), byte((i>>8)&0xff))
	}
	if n, err := ww.Write(pcm[:1000]); err != nil || n != 1000 {
		t.Fatalf("write 1 = %d, %v", n, err)
	}
	if n, err := ww.Write(pcm[1000:]); err != nil || n != 2200 {
		t.Fatalf("write 2 = %d, %v", n, err)
	}
	if ww.DataSize() != len(pcm) {
		t.Fatalf("data size = %d, want %d", ww.DataSize(), len(pcm))
	}
	// Header is patched per chunk, so a crash before Close still leaves a
	// readable WAV containing all written chunks.
	if got, _, _, err := ReadWAVFile(path); err != nil || !bytes.Equal(got, pcm) {
		t.Fatalf("read before close: len=%d err=%v", len(got), err)
	}
	if err := ww.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ww.Close(); err != nil {
		t.Fatalf("second close = %v", err)
	}
	if _, err := ww.Write([]byte{1, 2}); err == nil {
		t.Fatal("write after close should fail")
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	got, rate, channels, err := ReadWAVFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if rate != 16000 || channels != 1 || !bytes.Equal(got, pcm) {
		t.Fatalf("roundtrip rate=%d ch=%d len=%d want=%d equal=%v", rate, channels, len(got), len(pcm), bytes.Equal(got, pcm))
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Header RIFF size = total-8, data size = len(pcm).
	if got := int(raw[4]) | int(raw[5])<<8 | int(raw[6])<<16 | int(raw[7])<<24; got != len(raw)-8 {
		t.Fatalf("riff size = %d, want %d", got, len(raw)-8)
	}
	if got := int(raw[40]) | int(raw[41])<<8 | int(raw[42])<<16 | int(raw[43])<<24; got != len(pcm) {
		t.Fatalf("data size = %d, want %d", got, len(pcm))
	}
}

func TestWAVWriterValidation(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "bad.wav"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := NewWAVWriter(f, 0, 1); err == nil {
		t.Fatal("want bad sample rate error")
	}
	if _, err := NewWAVWriter(f, 16000, 0); err == nil {
		t.Fatal("want bad channels error")
	}
}

func TestReadWAVAllowsEmptyData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.wav")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	ww, err := NewWAVWriter(f, 16000, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := ww.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	pcm, rate, channels, err := ReadWAVFile(path)
	if err != nil {
		t.Fatalf("ReadWAVFile empty: %v", err)
	}
	if len(pcm) != 0 || rate != 16000 || channels != 1 {
		t.Fatalf("empty wav = pcm %d rate %d channels %d", len(pcm), rate, channels)
	}
}
