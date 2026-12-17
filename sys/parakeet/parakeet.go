// Package parakeet is steno's sys-layer adapter over the Parakeet TDT C API
// (vendored in third_party/whisper.cpp — upstream ships it alongside
// whisper). Same shape as sys/whispercpp: thin Go API over C, model owned
// by C, PCM in / segments out.
//
// Parakeet is a single-pass transducer: one forward pass per clip, no
// autoregressive decode loop. In practice (4080 SUPER, q8_0 v3): ~90 ms for
// a 3-second clip — the dictation engine's speed comes from here.
//
// Link requirements: Makefile adds -lparakeet; the shared lib carries its
// ggml/vulkan deps (resolved via rpath into third_party/toolchain/lib).
package parakeet

/*
#include <stdlib.h>
#include <parakeet.h>
*/
import "C"

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"steno"
)

// Options for Load/Transcribe.
type Options struct {
	Threads int  // default: runtime.NumCPU()
	UseGPU  bool // default: true (ggml Vulkan backend). CPU fallback works.
	// Parakeet v3 handles English + 24 European languages automatically
	// (no language hint in the API — it's a multilingual transducer).
}

func (o *Options) fillDefaults() {
	if o.Threads == 0 {
		o.Threads = runtime.NumCPU()
	}
	// zero-value false is indistinguishable from explicit false; UseGPU is
	// passed explicitly by callers (Load defaults to true at its call sites).
}

// Model is a loaded Parakeet context. Not safe for concurrent use.
type Model struct {
	ctx  *C.struct_parakeet_context
	opts Options
}

// Load opens the model file and prepares an inference context.
func Load(modelPath string, opts Options) (*Model, error) {
	opts.fillDefaults()

	cParams := C.parakeet_context_default_params()
	cParams.use_gpu = C.bool(opts.UseGPU) // ggml Vulkan backend; CPU fallback automatic

	cPath := C.CString(modelPath)
	defer C.free(unsafe.Pointer(cPath))

	ctx := C.parakeet_init_from_file_with_params(cPath, cParams)
	if ctx == nil {
		return nil, errors.New("sys/parakeet: failed to init context (bad model file or format?)")
	}
	return &Model{ctx: ctx, opts: opts}, nil
}

// Close frees the Parakeet context. The GC cannot see C memory — mandatory.
func (m *Model) Close() error {
	if m.ctx != nil {
		C.parakeet_free(m.ctx)
		m.ctx = nil
	}
	return nil
}

// ErrNoSpeech is returned when inference produced no segments.
var ErrNoSpeech = errors.New("sys/parakeet: no speech detected")

// Transcribe converts s16le PCM into segments.
//
// Cancellation note: parakeet_full is a single C call and cannot be
// interrupted mid-run. The abort_callback hook exists in the API — wiring
// it (via a C trampoline into a Go flag) is a future refinement; keep
// recordings short enough that a decode is bounded.
func (m *Model) Transcribe(_ context.Context, pcmS16 []byte, sampleRate int) ([]steno.Segment, error) {
	if m.ctx == nil {
		return nil, errors.New("sys/parakeet: model not loaded")
	}

	samples, err := s16ToFloat32(pcmS16)
	if err != nil {
		return nil, err
	}
	if len(samples) == 0 {
		return nil, ErrNoSpeech
	}

	params := C.parakeet_full_default_params(C.PARAKEET_SAMPLING_GREEDY)
	params.n_threads = C.int(m.opts.Threads)

	rc := C.parakeet_full(
		m.ctx,
		params,
		(*C.float)(unsafe.Pointer(&samples[0])),
		C.int(len(samples)),
	)
	if rc != 0 {
		return nil, fmt.Errorf("sys/parakeet: inference failed (%d)", rc)
	}

	n := int(C.parakeet_full_n_segments(m.ctx))
	if n == 0 {
		return nil, ErrNoSpeech
	}

	segs := make([]steno.Segment, 0, n)
	for i := 0; i < n; i++ {
		ci := C.int(i)
		text := strings.TrimSpace(C.GoString(C.parakeet_full_get_segment_text(m.ctx, ci)))
		t0 := time.Duration(int64(C.parakeet_full_get_segment_t0(m.ctx, ci))) * time.Millisecond
		t1 := time.Duration(int64(C.parakeet_full_get_segment_t1(m.ctx, ci))) * time.Millisecond
		segs = append(segs, steno.Segment{Text: text, Start: t0, End: t1})
	}
	return segs, nil
}

// s16ToFloat32 converts little-endian s16 PCM to normalized f32 samples.
func s16ToFloat32(pcm []byte) ([]float32, error) {
	if len(pcm)%2 != 0 {
		return nil, errors.New("sys/parakeet: odd-length s16 buffer")
	}
	out := make([]float32, len(pcm)/2)
	for i := range out {
		v := int16(binary.LittleEndian.Uint16(pcm[i*2 : i*2+2]))
		out[i] = float32(v) / 32768.0
	}
	return out, nil
}
