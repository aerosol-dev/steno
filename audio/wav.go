package audio

import (
	"encoding/binary"
	"errors"
	"io"
)

// WriteWAV wraps raw PCM in a RIFF/WAVE container (44-byte canonical header)
// so any player can play the captured file.
//
// Binary encoding lessons: WAV is little-endian throughout; the two size
// fields are self-referential (RIFF size counts everything AFTER that field,
// i.e. total - 8; data size counts only the PCM). Getting these wrong is
// the classic "WAV plays but shows the wrong duration" bug.
//
// Layout being written:
//
//	offset  size  field
//	0       4     "RIFF"
//	4       4     chunk size = 36 + len(pcm)
//	8       4     "WAVE"
//	12      4     "fmt "
//	16      4     16 (PCM format chunk size)
//	20      2     1 (uncompressed PCM)
//	22      2     channels
//	24      4     sample rate
//	28      4     byte rate = rate * channels * 2
//	32      2     block align = channels * 2
//	34      2     bits per sample = 16
//	36      4     "data"
//	40      4     data size = len(pcm)
//	44      ...   PCM bytes
func WriteWAV(w io.Writer, pcm []byte, sampleRate, channels int) error {
	if sampleRate <= 0 || channels <= 0 {
		return errors.New("audio: bad WAV parameters")
	}
	if len(pcm) == 0 {
		return errors.New("audio: no PCM data to write")
	}

	hdr := make([]byte, 44)
	copy(hdr[0:4], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:8], uint32(36+len(pcm)))
	copy(hdr[8:12], "WAVE")
	copy(hdr[12:16], "fmt ")
	binary.LittleEndian.PutUint32(hdr[16:20], 16) // fmt chunk size
	binary.LittleEndian.PutUint16(hdr[20:22], 1)  // PCM
	binary.LittleEndian.PutUint16(hdr[22:24], uint16(channels))
	binary.LittleEndian.PutUint32(hdr[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(hdr[28:32], uint32(sampleRate*channels*2)) // byte rate
	binary.LittleEndian.PutUint16(hdr[32:34], uint16(channels*2))            // block align
	binary.LittleEndian.PutUint16(hdr[34:36], 16)                            // bits
	copy(hdr[36:40], "data")
	binary.LittleEndian.PutUint32(hdr[40:44], uint32(len(pcm)))

	if _, err := w.Write(hdr); err != nil {
		return err
	}
	_, err := w.Write(pcm)
	return err
}

// WAVWriter streams PCM into a canonical WAV file: the 44-byte header is
// written first with sizes placeholders, Write appends PCM chunks, and
// Close patches the RIFF and data sizes. This lets meeting capture persist
// audio as it arrives instead of holding the whole recording in memory or
// losing it on a crash.
type WAVWriter struct {
	w          io.WriteSeeker
	sampleRate int
	channels   int
	dataSize   uint32
	closed     bool
}

// NewWAVWriter writes the placeholder header to w and returns a streaming
// writer. w must support seeking so Close can patch the two size fields.
func NewWAVWriter(w io.WriteSeeker, sampleRate, channels int) (*WAVWriter, error) {
	if sampleRate <= 0 || channels <= 0 {
		return nil, errors.New("audio: bad WAV parameters")
	}
	hdr := make([]byte, 44)
	copy(hdr[0:4], "RIFF")
	// Sizes are patched on Close.
	copy(hdr[8:12], "WAVE")
	copy(hdr[12:16], "fmt ")
	binary.LittleEndian.PutUint32(hdr[16:20], 16)
	binary.LittleEndian.PutUint16(hdr[20:22], 1)
	binary.LittleEndian.PutUint16(hdr[22:24], uint16(channels))
	binary.LittleEndian.PutUint32(hdr[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(hdr[28:32], uint32(sampleRate*channels*2))
	binary.LittleEndian.PutUint16(hdr[32:34], uint16(channels*2))
	binary.LittleEndian.PutUint16(hdr[34:36], 16)
	copy(hdr[36:40], "data")
	if _, err := w.Write(hdr); err != nil {
		return nil, err
	}
	return &WAVWriter{w: w, sampleRate: sampleRate, channels: channels}, nil
}

// Write appends PCM bytes to the data chunk.
func (ww *WAVWriter) Write(pcm []byte) (int, error) {
	if ww.closed {
		return 0, errors.New("audio: WAVWriter is closed")
	}
	if len(pcm) == 0 {
		return 0, nil
	}
	if uint64(ww.dataSize)+uint64(len(pcm)) > uint64(^uint32(0)) {
		return 0, errors.New("audio: WAV data exceeds 4 GiB")
	}
	n, err := ww.w.Write(pcm)
	ww.dataSize += uint32(n)
	if err != nil {
		return n, err
	}
	// Patch the header after every chunk so a crash leaves a readable WAV
	// with all completed chunks, not a zero-sized header.
	if err := ww.patchHeader(); err != nil {
		return n, err
	}
	return n, nil
}

func (ww *WAVWriter) patchHeader() error {
	var fields [4]byte
	binary.LittleEndian.PutUint32(fields[:], 36+ww.dataSize)
	if _, err := ww.w.Seek(4, io.SeekStart); err != nil {
		return err
	}
	if _, err := ww.w.Write(fields[:]); err != nil {
		return err
	}
	binary.LittleEndian.PutUint32(fields[:], ww.dataSize)
	if _, err := ww.w.Seek(40, io.SeekStart); err != nil {
		return err
	}
	if _, err := ww.w.Write(fields[:]); err != nil {
		return err
	}
	_, err := ww.w.Seek(0, io.SeekEnd)
	return err
}

// Close patches the RIFF and data chunk sizes. It is safe to call twice.
func (ww *WAVWriter) Close() error {
	if ww.closed {
		return nil
	}
	ww.closed = true
	return ww.patchHeader()
}

// DataSize returns how many PCM bytes have been written so far.
func (ww *WAVWriter) DataSize() int { return int(ww.dataSize) }
