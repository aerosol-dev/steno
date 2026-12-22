//go:build cgo

// Package transcribe is steno's sys-layer adapter over transcribe.cpp's C
// API. It owns the GGUF model, offline transcription and incremental
// streaming queries, and converts our s16le PCM into the float32 samples
// transcribe.cpp expects.
package transcribe

/*
#cgo CFLAGS: -I${SRCDIR}/../../third_party/toolchain/include
#cgo LDFLAGS: -L${SRCDIR}/../../third_party/toolchain/lib -lsteno-transcribe -Wl,-rpath,${SRCDIR}/../../third_party/toolchain/lib
#include <stdlib.h>
#include <string.h>
#include <transcribe.h>
#include <transcribe/parakeet.h>
*/
import "C"

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"steno"
)

// Options controls model loading and inference.
type Options struct {
	Threads int  // 0 lets transcribe.cpp pick a sensible default
	UseGPU  bool // AUTO probes Vulkan then CPU; false forces CPU
}

// Model is a loaded transcribe.cpp model. Compute calls are serialized:
// transcribe.cpp allows one active compute across sessions of one model.
type Model struct {
	mu          sync.Mutex
	model       *C.struct_transcribe_model
	offline     *C.struct_transcribe_session
	threads     int
	streaming   bool
	buffered    bool
	backend     string
	arch        string
	variant     string
	vocabBiased bool
	closed      bool
}

// HasGPU reports whether the Vulkan backend is available. This probes
// transcribe.cpp's device registry without loading a model.
func HasGPU() bool {
	return bool(C.transcribe_backend_available(C.TRANSCRIBE_BACKEND_VULKAN))
}

// Load opens a GGUF model and prepares one reusable offline session.
func Load(path string, opts Options) (*Model, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("sys/transcribe: empty model path")
	}
	if opts.Threads == 0 {
		opts.Threads = runtime.NumCPU()
	}
	var lp C.struct_transcribe_model_load_params
	C.transcribe_model_load_params_init(&lp)
	if opts.UseGPU {
		lp.backend = C.TRANSCRIBE_BACKEND_AUTO
	} else {
		lp.backend = C.TRANSCRIBE_BACKEND_CPU
	}
	cPath := C.CString(path)
	defer C.free(unsafe.Pointer(cPath))
	var cm *C.struct_transcribe_model
	rc := C.transcribe_model_load_file(cPath, &lp, &cm)
	if rc != C.TRANSCRIBE_OK || cm == nil {
		return nil, fmt.Errorf("sys/transcribe: load model: %s", statusString(rc))
	}
	var caps C.struct_transcribe_capabilities
	C.transcribe_capabilities_init(&caps)
	if rc := C.transcribe_model_get_capabilities(cm, &caps); rc != C.TRANSCRIBE_OK {
		C.transcribe_model_free(cm)
		return nil, fmt.Errorf("sys/transcribe: capabilities: %s", statusString(rc))
	}
	var sp C.struct_transcribe_session_params
	C.transcribe_session_params_init(&sp)
	sp.n_threads = C.int(opts.Threads)
	var sess *C.struct_transcribe_session
	if rc := C.transcribe_session_init(cm, &sp, &sess); rc != C.TRANSCRIBE_OK || sess == nil {
		C.transcribe_model_free(cm)
		return nil, fmt.Errorf("sys/transcribe: session: %s", statusString(rc))
	}
	m := &Model{
		model:       cm,
		offline:     sess,
		threads:     opts.Threads,
		streaming:   bool(caps.supports_streaming),
		buffered:    bool(C.transcribe_model_accepts_ext_kind(cm, C.TRANSCRIBE_EXT_SLOT_STREAM, C.uint32_t(C.TRANSCRIBE_EXT_KIND_PARAKEET_BUFFERED_STREAM))),
		vocabBiased: bool(C.transcribe_model_supports(cm, C.TRANSCRIBE_FEATURE_VOCABULARY)),
		backend:     C.GoString(C.transcribe_model_backend(cm)),
		arch:        C.GoString(C.transcribe_model_arch_string(cm)),
		variant:     C.GoString(C.transcribe_model_variant_string(cm)),
	}
	return m, nil
}

// Close releases the model and its sessions. Callers must close/stop any
// live Stream first.
func (m *Model) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	m.closed = true
	if m.offline != nil {
		C.transcribe_session_free(m.offline)
		m.offline = nil
	}
	if m.model != nil {
		C.transcribe_model_free(m.model)
		m.model = nil
	}
	return nil
}

// Backend reports the runtime backend selected at load ("vulkan", "cpu").
func (m *Model) Backend() string { return m.backend }

// SupportsStreaming reports whether the model advertises streaming.
func (m *Model) SupportsStreaming() bool { return m.streaming }

// SupportsVocabulary reports whether the model accepts vocabulary biasing.
func (m *Model) SupportsVocabulary() bool { return m.vocabBiased }

// ErrNoSpeech is returned when a valid decode produced no text.
var ErrNoSpeech = errors.New("sys/transcribe: no speech detected")

// Transcribe runs one offline inference over s16le PCM.
func (m *Model) Transcribe(ctx context.Context, pcm []byte, sampleRate int, vocabulary []string) ([]steno.Segment, error) {
	if sampleRate != 16000 {
		return nil, fmt.Errorf("sys/transcribe: unsupported sample rate %d", sampleRate)
	}
	if len(pcm) == 0 {
		return nil, ErrNoSpeech
	}
	samples, err := s16ToFloat32(pcm)
	if err != nil {
		return nil, err
	}
	if len(samples) == 0 {
		return nil, ErrNoSpeech
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.model == nil || m.offline == nil {
		return nil, errors.New("sys/transcribe: model not loaded")
	}
	var rp C.struct_transcribe_run_params
	C.transcribe_run_params_init(&rp)
	vocab, freeVocab := cVocabulary(vocabulary)
	if len(vocab) > 0 {
		rp.vocabulary = &vocab[0]
		rp.n_vocabulary = C.int32_t(len(vocab))
	}
	rc := C.transcribe_run(m.offline, (*C.float)(unsafe.Pointer(&samples[0])), C.int(len(samples)), &rp)
	freeVocab()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if rc != C.TRANSCRIBE_OK {
		if rc == C.TRANSCRIBE_ERR_ABORTED {
			return nil, context.Canceled
		}
		return nil, fmt.Errorf("sys/transcribe: transcribe: %s", statusString(rc))
	}
	segs := m.segmentsLocked(m.offline)
	if len(segs) == 0 {
		return nil, ErrNoSpeech
	}
	return segs, nil
}

// segmentsLocked copies the current result rows out of session into Go.
func (m *Model) segmentsLocked(sess *C.struct_transcribe_session) []steno.Segment {
	n := int(C.transcribe_n_segments(sess))
	segs := make([]steno.Segment, 0, n)
	if n > 0 {
		for i := 0; i < n; i++ {
			var row C.struct_transcribe_segment
			C.transcribe_segment_init(&row)
			if rc := C.transcribe_get_segment(sess, C.int(i), &row); rc != C.TRANSCRIBE_OK || row.text == nil {
				continue
			}
			text := strings.TrimSpace(C.GoString(row.text))
			if text == "" {
				continue
			}
			segs = append(segs, steno.Segment{
				Text:  text,
				Start: time.Duration(int64(row.t0_ms)) * time.Millisecond,
				End:   time.Duration(int64(row.t1_ms)) * time.Millisecond,
			})
		}
	}
	if len(segs) == 0 {
		if text := strings.TrimSpace(C.GoString(C.transcribe_full_text(sess))); text != "" {
			segs = append(segs, steno.Segment{Text: text})
		}
	}
	return segs
}

// Snapshot is one streaming text view. Committed is append-only and safe
// to show in normal color; Tentative may change on the next feed and is
// shown dimmed. Final is true after Finalize.
type Snapshot struct {
	Committed string
	Tentative string
	Full      string
	Final     bool
	Revision  int
}

// Stream is one active transcribe.cpp streaming session.
type Stream struct {
	m      *Model
	sess   *C.struct_transcribe_session
	mu     sync.Mutex
	closed bool
	final  bool
}

// NewStream starts a streaming session. Models without streaming return
// ErrNotStreaming.
func (m *Model) NewStream(ctx context.Context) (*Stream, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.model == nil {
		return nil, errors.New("sys/transcribe: model not loaded")
	}
	if !m.streaming {
		return nil, ErrNotStreaming
	}
	var sp C.struct_transcribe_session_params
	C.transcribe_session_params_init(&sp)
	sp.n_threads = C.int(m.threads)
	var sess *C.struct_transcribe_session
	if rc := C.transcribe_session_init(m.model, &sp, &sess); rc != C.TRANSCRIBE_OK || sess == nil {
		return nil, fmt.Errorf("sys/transcribe: stream session: %s", statusString(rc))
	}
	var beginParams C.struct_transcribe_stream_params
	C.transcribe_stream_params_init(&beginParams)
	var runParams C.struct_transcribe_run_params
	C.transcribe_run_params_init(&runParams)

	var extPtr *C.struct_transcribe_parakeet_buffered_stream_ext
	if m.buffered {
		// Balanced Parakeet buffered geometry: 7 frames chunk + 7 frames
		// right = 1.12s lookahead, with better WER than the model
		// default and half its latency. C memory keeps the nested family
		// pointer valid for cgo's pointer checks.
		mem := C.malloc(C.size_t(C.sizeof_struct_transcribe_parakeet_buffered_stream_ext))
		extPtr = (*C.struct_transcribe_parakeet_buffered_stream_ext)(mem)
		C.transcribe_parakeet_buffered_stream_ext_init(extPtr)
		extPtr.left_ms = -1
		extPtr.chunk_ms = 560
		extPtr.right_ms = 560
		beginParams.family = (*C.struct_transcribe_ext)(mem)
	}
	usedGeometry := extPtr != nil
	rc := C.transcribe_stream_begin(sess, &runParams, &beginParams)
	if rc != C.TRANSCRIBE_OK && usedGeometry {
		// A future model menu may reject this tuple; fall back to the
		// model default instead of failing the session.
		beginParams.family = nil
		C.transcribe_stream_reset(sess)
		rc = C.transcribe_stream_begin(sess, &runParams, &beginParams)
	}
	if extPtr != nil {
		C.free(unsafe.Pointer(extPtr))
	}
	if rc != C.TRANSCRIBE_OK {
		C.transcribe_session_free(sess)
		return nil, fmt.Errorf("sys/transcribe: stream begin: %s", statusString(rc))
	}
	return &Stream{m: m, sess: sess}, nil
}

// ErrNotStreaming is returned when a model has no streaming hooks.
var ErrNotStreaming = errors.New("sys/transcribe: model does not support streaming")

// Feed appends one chunk of s16le PCM and returns the current streaming
// snapshot. Small chunks are buffered internally by transcribe.cpp.
func (s *Stream) Feed(ctx context.Context, pcm []byte) (Snapshot, error) {
	if len(pcm) == 0 {
		return Snapshot{}, nil
	}
	samples, err := s16ToFloat32(pcm)
	if err != nil {
		return Snapshot{}, err
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.sess == nil {
		return Snapshot{}, errors.New("sys/transcribe: stream closed")
	}
	s.m.mu.Lock()
	var update C.struct_transcribe_stream_update
	C.transcribe_stream_update_init(&update)
	rc := C.transcribe_stream_feed(s.sess, (*C.float)(unsafe.Pointer(&samples[0])), C.int(len(samples)), &update)
	s.m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if rc != C.TRANSCRIBE_OK {
		return Snapshot{}, fmt.Errorf("sys/transcribe: stream feed: %s", statusString(rc))
	}
	return s.snapshotLocked(), nil
}

// Finalize flushes the remaining stream tail and returns the final
// snapshot. The stream transitions to FINISHED.
func (s *Stream) Finalize(ctx context.Context) (Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.sess == nil {
		return Snapshot{}, errors.New("sys/transcribe: stream closed")
	}
	if s.final {
		return s.snapshotLocked(), nil
	}
	s.m.mu.Lock()
	var update C.struct_transcribe_stream_update
	C.transcribe_stream_update_init(&update)
	rc := C.transcribe_stream_finalize(s.sess, &update)
	s.m.mu.Unlock()
	if rc != C.TRANSCRIBE_OK {
		return Snapshot{}, fmt.Errorf("sys/transcribe: stream finalize: %s", statusString(rc))
	}
	s.final = true
	return s.snapshotLocked(), nil
}

// Cancel abandons the active stream and clears its state.
func (s *Stream) Cancel() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.sess == nil {
		return
	}
	s.m.mu.Lock()
	C.transcribe_stream_reset(s.sess)
	s.m.mu.Unlock()
	s.final = false
}

// Close frees the streaming session.
func (s *Stream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.sess != nil {
		s.m.mu.Lock()
		C.transcribe_session_free(s.sess)
		s.m.mu.Unlock()
		s.sess = nil
	}
	return nil
}

func (s *Stream) snapshotLocked() Snapshot {
	var txt C.struct_transcribe_stream_text
	C.transcribe_stream_text_init(&txt)
	_ = C.transcribe_stream_get_text(s.sess, &txt)
	return Snapshot{
		Committed: cBytes(txt.committed_text, txt.committed_text_bytes),
		Tentative: cBytes(txt.tentative_text, txt.tentative_text_bytes),
		Full:      cBytes(txt.full_text, txt.full_text_bytes),
		Final:     s.final,
		Revision:  int(C.transcribe_stream_revision(s.sess)),
	}
}

func cBytes(p *C.char, n C.uint64_t) string {
	if p == nil || n == 0 {
		return ""
	}
	return strings.TrimSpace(C.GoStringN(p, C.int(n)))
}

func statusString(rc C.transcribe_status) string {
	s := C.GoString(C.transcribe_status_string(C.int(rc)))
	if s == "" {
		return fmt.Sprintf("status %d", int(rc))
	}
	return s
}

func cVocabulary(terms []string) ([]*C.char, func()) {
	if len(terms) == 0 {
		return nil, func() {}
	}
	out := make([]*C.char, 0, len(terms))
	free := func() {
		for _, p := range out {
			C.free(unsafe.Pointer(p))
		}
	}
	for _, t := range terms {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		out = append(out, C.CString(t))
	}
	if len(out) == 0 {
		return nil, func() {}
	}
	return out, free
}

func s16ToFloat32(pcm []byte) ([]float32, error) {
	if len(pcm)%2 != 0 {
		return nil, errors.New("sys/transcribe: odd-length s16 buffer")
	}
	out := make([]float32, len(pcm)/2)
	for i := range out {
		v := int16(binary.LittleEndian.Uint16(pcm[i*2 : i*2+2]))
		out[i] = float32(v) / 32768.0
	}
	return out, nil
}
