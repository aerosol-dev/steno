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
	binary.LittleEndian.PutUint32(hdr[16:20], 16)                    // fmt chunk size
	binary.LittleEndian.PutUint16(hdr[20:22], 1)                     // PCM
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
