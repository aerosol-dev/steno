package meetings

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"steno/audio"
	"steno/store"
)

// SessionDir is where a meeting's audio files live under the per-OS data
// directory: <data dir>/meetings/<session-id>.
func SessionDir(dataDir, sessionID string) string {
	return filepath.Join(dataDir, "meetings", sessionID)
}

// DefaultTitle returns the auto-generated meeting title used when the user
// does not type one.
func DefaultTitle(now time.Time) string {
	return "Meeting " + now.Format("2006-01-02 15:04")
}

// SessionAudio streams both channels into mic.wav and system.wav while a
// meeting records. Close patches the WAV headers; Discard closes and
// removes the session directory (for failed starts).
type SessionAudio struct {
	Dir        string
	MicPath    string
	SystemPath string

	micFile, sysFile *os.File
	micW, sysW       *audio.WAVWriter
	closed           bool
}

// OpenSessionAudio creates <dataDir>/meetings/<sessionID> and opens
// streaming WAV writers for mic.wav and system.wav.
func OpenSessionAudio(dataDir, sessionID string, sampleRate, channels int) (*SessionAudio, error) {
	if dataDir == "" {
		return nil, errors.New("meetings: empty data dir")
	}
	if sessionID == "" {
		return nil, errors.New("meetings: empty session id")
	}
	dir := SessionDir(dataDir, sessionID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("meetings: create audio dir: %w", err)
	}
	a := &SessionAudio{
		Dir:        dir,
		MicPath:    filepath.Join(dir, "mic.wav"),
		SystemPath: filepath.Join(dir, "system.wav"),
	}
	var err error
	a.micFile, err = os.OpenFile(a.MicPath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("meetings: create mic.wav: %w", err)
	}
	a.sysFile, err = os.OpenFile(a.SystemPath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
	if err != nil {
		_ = a.micFile.Close()
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("meetings: create system.wav: %w", err)
	}
	a.micW, err = audio.NewWAVWriter(a.micFile, sampleRate, channels)
	if err != nil {
		_ = a.micFile.Close()
		_ = a.sysFile.Close()
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("meetings: mic.wav header: %w", err)
	}
	a.sysW, err = audio.NewWAVWriter(a.sysFile, sampleRate, channels)
	if err != nil {
		_ = a.micFile.Close()
		_ = a.sysFile.Close()
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("meetings: system.wav header: %w", err)
	}
	return a, nil
}

// WriteMic appends mic PCM to mic.wav.
func (a *SessionAudio) WriteMic(pcm []byte) error {
	if a == nil || a.micW == nil {
		return errors.New("meetings: mic audio not open")
	}
	n, err := a.micW.Write(pcm)
	if err != nil {
		return err
	}
	if n != len(pcm) {
		return io.ErrShortWrite
	}
	return nil
}

// WriteSystem appends system-loopback PCM to system.wav.
func (a *SessionAudio) WriteSystem(pcm []byte) error {
	if a == nil || a.sysW == nil {
		return errors.New("meetings: system audio not open")
	}
	n, err := a.sysW.Write(pcm)
	if err != nil {
		return err
	}
	if n != len(pcm) {
		return io.ErrShortWrite
	}
	return nil
}

// MicBytes and SystemBytes report how much PCM has been written so far.
func (a *SessionAudio) MicBytes() int {
	if a == nil || a.micW == nil {
		return 0
	}
	return a.micW.DataSize()
}

func (a *SessionAudio) SystemBytes() int {
	if a == nil || a.sysW == nil {
		return 0
	}
	return a.sysW.DataSize()
}

// Close finalizes both WAV headers and closes the files.
func (a *SessionAudio) Close() error {
	if a == nil || a.closed {
		return nil
	}
	a.closed = true
	var errs []error
	if a.micW != nil {
		errs = append(errs, a.micW.Close())
	}
	if a.sysW != nil {
		errs = append(errs, a.sysW.Close())
	}
	if a.micFile != nil {
		errs = append(errs, a.micFile.Close())
	}
	if a.sysFile != nil {
		errs = append(errs, a.sysFile.Close())
	}
	return errors.Join(errs...)
}

// Discard closes and removes the whole session audio directory.
func (a *SessionAudio) Discard() error {
	if a == nil {
		return nil
	}
	cerr := a.Close()
	rerr := os.RemoveAll(a.Dir)
	return errors.Join(cerr, rerr)
}

// RemoveSessionAudio deletes a session's saved WAV files after final
// transcription succeeds and clears the audio paths on the session row.
// Device names stay recorded for metadata. Missing files are ignored.
func RemoveSessionAudio(ctx context.Context, st *store.Store, sessionID string) error {
	if st == nil {
		return errors.New("meetings: nil store")
	}
	detail, err := st.GetSession(ctx, sessionID)
	if err != nil {
		return err
	}
	var errs []error
	for _, p := range []string{detail.AudioMic, detail.AudioSystem} {
		if strings.TrimSpace(p) == "" {
			continue
		}
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			errs = append(errs, err)
			continue
		}
		// Remove the per-session directory if it is now empty; ignore
		// failures for custom out-dirs that contain other files.
		_ = os.Remove(filepath.Dir(p))
	}
	if err := st.SetSessionAudio(ctx, sessionID, detail.MicDevice, detail.SystemDevice, "", ""); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
