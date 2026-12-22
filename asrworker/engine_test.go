package asrworker

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"steno"
)

type fakeTx struct {
	text string
	got  []byte
}

func (f *fakeTx) Transcribe(_ context.Context, pcm []byte, _ steno.AudioFormat) (steno.Transcript, error) {
	f.got = append([]byte(nil), pcm...)
	return steno.Transcript{
		Text:     f.text,
		Duration: time.Duration(len(pcm)/2) * time.Second / 16000,
		Segments: []steno.Segment{{Text: f.text}},
	}, nil
}

type fakeEngine struct {
	tx steno.Transcriber
}

func (f *fakeEngine) Name() string { return "fake" }
func (f *fakeEngine) Load(context.Context) (steno.Transcriber, error) {
	return f.tx, nil
}
func (f *fakeEngine) Unload() error { return nil }
func (f *fakeEngine) Loaded() bool  { return true }

func TestServerRoundTrip(t *testing.T) {
	tx := &fakeTx{text: "hello worker"}
	in := strings.NewReader(`{"id":7,"sampleRate":16000,"channels":1,"pcm":"AQIDBA=="}` + "\n")
	var out bytes.Buffer
	if err := Server(tx, "gpu", in, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %q", out.String())
	}
	var ready Ready
	if err := json.Unmarshal([]byte(lines[0]), &ready); err != nil || !ready.Ready || ready.Backend != "gpu" {
		t.Fatalf("ready = %+v err=%v", ready, err)
	}
	var resp Response
	if err := json.Unmarshal([]byte(lines[1]), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.ID != 7 || resp.Text != "hello worker" || len(resp.Segments) != 1 || resp.Error != "" {
		t.Fatalf("resp = %+v", resp)
	}
	if !bytes.Equal(tx.got, []byte{1, 2, 3, 4}) {
		t.Fatalf("pcm = %v", tx.got)
	}
}

func TestEngineFallsBackToCPUWhenWorkerMissing(t *testing.T) {
	ftx := &fakeTx{text: "cpu fallback"}
	fe := &fakeEngine{tx: ftx}
	eng := NewEngine("/nonexistent/steno-asr-worker", "/nonexistent/model", "auto", fe)
	tx, err := eng.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	tr, err := tx.Transcribe(context.Background(), []byte{1, 2}, steno.AudioFormat{SampleRate: 16000, Channels: 1})
	if err != nil || tr.Text != "cpu fallback" {
		t.Fatalf("transcript = %+v err=%v", tr, err)
	}
	if eng.Backend() != string(BackendCPU) {
		t.Fatalf("backend = %q", eng.Backend())
	}
	if err := eng.Unload(); err != nil {
		t.Fatal(err)
	}
}

type fakeStream struct {
	committed string
	tentative string
}

func (f *fakeStream) Feed(_ context.Context, pcm []byte) (steno.StreamSnapshot, error) {
	return steno.StreamSnapshot{Committed: f.committed, Tentative: f.tentative}, nil
}
func (f *fakeStream) Finalize(_ context.Context) (steno.StreamSnapshot, error) {
	return steno.StreamSnapshot{Committed: f.committed + " final", Text: f.committed + " final", Final: true}, nil
}
func (f *fakeStream) Cancel()      {}
func (f *fakeStream) Close() error { return nil }

type fakeStreamingTx struct {
	fakeTx
}

func (f *fakeStreamingTx) NewStream(context.Context) (steno.StreamSession, error) {
	return &fakeStream{committed: "hello", tentative: "world"}, nil
}

func TestServerStreamingProtocol(t *testing.T) {
	in := strings.NewReader(strings.Join([]string{
		`{"id":1,"op":"stream_begin","stream":3}`,
		`{"id":2,"op":"stream_feed","stream":3,"pcm":"AQID"}`,
		`{"id":3,"op":"stream_finish","stream":3}`,
	}, "\n") + "\n")
	var out bytes.Buffer
	if err := Server(&fakeStreamingTx{}, "gpu", in, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("lines = %q", out.String())
	}
	var feed Response
	if err := json.Unmarshal([]byte(lines[2]), &feed); err != nil {
		t.Fatal(err)
	}
	if feed.ID != 2 || feed.Stream != 3 || feed.Committed != "hello" || feed.Tentative != "world" || feed.Error != "" {
		t.Fatalf("feed response = %+v", feed)
	}
	var final Response
	if err := json.Unmarshal([]byte(lines[3]), &final); err != nil {
		t.Fatal(err)
	}
	if final.ID != 3 || !final.Final || final.Text != "hello final" || final.Error != "" {
		t.Fatalf("final response = %+v", final)
	}
}
