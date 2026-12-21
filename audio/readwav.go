// ReadWAV decodes canonical RIFF/WAVE 16-bit PCM WAV files (the format
// WriteWAV produces, and what meeting capture stores on disk).
package audio

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

// ErrInvalidWAV is returned for unsupported or malformed WAV input.
var ErrInvalidWAV = errors.New("audio: invalid or unsupported WAV")

// ReadWAV parses a 16-bit PCM WAV stream and returns raw s16le PCM plus
// sample rate and channel count. Unknown chunks are skipped (RIFF allows
// them, and audio tools add LIST/fact chunks).
func ReadWAV(r io.Reader) (pcm []byte, sampleRate, channels int, err error) {
	var head [12]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, 0, 0, fmt.Errorf("%w: header: %v", ErrInvalidWAV, err)
	}
	if string(head[0:4]) != "RIFF" || string(head[8:12]) != "WAVE" {
		return nil, 0, 0, fmt.Errorf("%w: not RIFF/WAVE", ErrInvalidWAV)
	}
	var bits int
	var data []byte
	var haveFmt, haveData bool
	for {
		var ch [8]byte
		if _, err := io.ReadFull(r, ch[:]); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, 0, 0, fmt.Errorf("%w: chunk header: %v", ErrInvalidWAV, err)
		}
		id := string(ch[0:4])
		size := int(binary.LittleEndian.Uint32(ch[4:8]))
		if size < 0 {
			return nil, 0, 0, fmt.Errorf("%w: negative chunk size", ErrInvalidWAV)
		}
		if id == "data" {
			data = make([]byte, size)
			if _, err := io.ReadFull(r, data); err != nil {
				return nil, 0, 0, fmt.Errorf("%w: data chunk: %v", ErrInvalidWAV, err)
			}
			haveData = true
		} else {
			body := make([]byte, size)
			if _, err := io.ReadFull(r, body); err != nil {
				return nil, 0, 0, fmt.Errorf("%w: %s chunk: %v", ErrInvalidWAV, id, err)
			}
			if id == "fmt " {
				if len(body) < 16 {
					return nil, 0, 0, fmt.Errorf("%w: short fmt chunk", ErrInvalidWAV)
				}
				format := binary.LittleEndian.Uint16(body[0:2])
				channels = int(binary.LittleEndian.Uint16(body[2:4]))
				sampleRate = int(binary.LittleEndian.Uint32(body[4:8]))
				bits = int(binary.LittleEndian.Uint16(body[14:16]))
				if format != 1 || bits != 16 || channels <= 0 || sampleRate <= 0 {
					return nil, 0, 0, fmt.Errorf("%w: format=%d bits=%d channels=%d rate=%d",
						ErrInvalidWAV, format, bits, channels, sampleRate)
				}
				haveFmt = true
			}
		}
		// RIFF chunks are word-aligned: an odd size has one pad byte.
		if size%2 == 1 {
			if _, err := io.ReadFull(r, make([]byte, 1)); err != nil && !errors.Is(err, io.EOF) {
				return nil, 0, 0, fmt.Errorf("%w: pad: %v", ErrInvalidWAV, err)
			}
		}
		if haveFmt && haveData {
			break // data is last in our files; avoid reading trailing metadata
		}
	}
	if !haveFmt || !haveData {
		return nil, 0, 0, fmt.Errorf("%w: missing fmt or data chunk", ErrInvalidWAV)
	}
	// A streaming WAV writer may close before any PCM arrives (for example
	// a Windows system-audio loopback channel with no playback). That is a
	// valid empty channel, not a malformed file.
	return data, sampleRate, channels, nil
}

// ReadWAVFile opens path and decodes it with ReadWAV.
func ReadWAVFile(path string) ([]byte, int, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, 0, err
	}
	defer func() { _ = f.Close() }()
	return ReadWAV(f)
}
