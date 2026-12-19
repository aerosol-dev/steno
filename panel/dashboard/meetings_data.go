package main

import (
	"context"
	"os"
	"strings"
	"time"

	"steno/audio"
	"steno/config"
	"steno/internal/engines"
	"steno/meetings"
	"steno/store"
)

func (a *App) openStore() (*store.Store, error) {
	a.dbMu.Lock()
	defer a.dbMu.Unlock()
	if a.db != nil {
		return a.db, nil
	}
	path, err := store.DefaultPath()
	if err != nil {
		return nil, err
	}
	st, err := store.Open(path)
	if err != nil {
		return nil, err
	}
	a.db = st
	return st, nil
}

func (a *App) closeStore() {
	a.dbMu.Lock()
	defer a.dbMu.Unlock()
	if a.db != nil {
		_ = a.db.Close()
		a.db = nil
	}
}

// meetingDeviceLabels returns concise human labels for the capture card:
// defaults stay simple, selected devices resolve to their pactl
// descriptions instead of raw source ids.
func meetingDeviceLabels(ctx context.Context, micDevice, systemDevice string) (string, string) {
	micLabel := "Default microphone"
	if strings.TrimSpace(micDevice) != "" {
		micLabel = "Selected microphone"
		mctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		mics, err := audio.MicrophoneSources(mctx)
		cancel()
		if err == nil {
			for _, m := range mics {
				if m.ID == micDevice {
					micLabel = m.Label
					break
				}
			}
		}
	}
	sysLabel := "Default system audio"
	if strings.TrimSpace(systemDevice) != "" {
		sysLabel = "Selected system audio"
		sctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		srcs, err := audio.SystemSources(sctx)
		cancel()
		if err == nil {
			for _, src := range srcs {
				if src.ID == systemDevice {
					sysLabel = src.Label
					break
				}
			}
		}
	}
	return micLabel, sysLabel
}

// recoverInterruptedMeetings marks leftover recording sessions failed on
// startup. Streaming WAV headers are patched per chunk, so partial audio
// from a crash stays readable and can be retried from the Meetings page.
func (a *App) recoverInterruptedMeetings() {
	st, err := a.openStore()
	if err != nil {
		return
	}
	ctx := context.Background()
	sessions, err := st.ListSessionsByKind(ctx, store.KindMeeting, 500)
	if err != nil {
		return
	}
	for _, sess := range sessions {
		if sess.Status == store.StatusRecording {
			_ = st.EndSession(ctx, sess.ID, wavDurationMS(sess.AudioMic, sess.AudioSystem), store.StatusFailed)
			continue
		}
		// Completed meetings from older builds may still have WAVs on disk;
		// retryable failed sessions keep theirs until transcription succeeds.
		if sess.Status == store.StatusCompleted && (sess.AudioMic != "" || sess.AudioSystem != "") {
			_ = meetings.RemoveSessionAudio(ctx, st, sess.ID)
		}
	}
}

func wavDurationMS(paths ...string) int64 {
	var data int64
	for _, p := range paths {
		if strings.TrimSpace(p) == "" {
			continue
		}
		info, err := os.Stat(p)
		if err != nil || info.Size() <= 44 {
			continue
		}
		if n := info.Size() - 44; n > data {
			data = n
		}
	}
	if data <= 0 {
		return 0
	}
	// 16 kHz mono s16le = 32000 bytes per second.
	return data * 1000 / 32000
}

// MeetingsListResult is the saved-meetings list payload.
type MeetingsListResult struct {
	Meetings []store.Session `json:"meetings"`
	Error    string          `json:"error,omitempty"`
}

// ListMeetings returns recent saved meetings (newest first), without
// segments.
func (a *App) ListMeetings(limit int) MeetingsListResult {
	st, err := a.openStore()
	if err != nil {
		return MeetingsListResult{Error: err.Error()}
	}
	list, err := st.ListSessionsByKind(context.Background(), store.KindMeeting, limit)
	if err != nil {
		return MeetingsListResult{Error: err.Error()}
	}
	if list == nil {
		list = []store.Session{}
	}
	return MeetingsListResult{Meetings: list}
}

// MeetingDetailResult is one saved meeting with segments.
type MeetingDetailResult struct {
	Detail *store.SessionDetail `json:"detail,omitempty"`
	Error  string               `json:"error,omitempty"`
}

// GetMeeting returns one saved meeting and its transcript segments.
func (a *App) GetMeeting(id string) MeetingDetailResult {
	id = strings.TrimSpace(id)
	if id == "" {
		return MeetingDetailResult{Error: "meeting id required"}
	}
	st, err := a.openStore()
	if err != nil {
		return MeetingDetailResult{Error: err.Error()}
	}
	detail, err := st.GetSession(context.Background(), id)
	if err != nil {
		return MeetingDetailResult{Error: err.Error()}
	}
	if detail.Kind != store.KindMeeting {
		return MeetingDetailResult{Error: "session is not a meeting"}
	}
	return MeetingDetailResult{Detail: &detail}
}

// DeleteMeeting removes a saved meeting row (segments cascade) and its
// audio directory under <data dir>/meetings/<id>.
func (a *App) DeleteMeeting(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return "meeting id required"
	}
	st, err := a.openStore()
	if err != nil {
		return err.Error()
	}
	ctx := context.Background()
	detail, err := st.GetSession(ctx, id)
	if err != nil {
		return err.Error()
	}
	if detail.Kind != store.KindMeeting {
		return "session is not a meeting"
	}
	if err := st.DeleteSession(ctx, id); err != nil {
		return err.Error()
	}
	dataDir, err := config.DefaultDataDir()
	if err != nil {
		return "meeting deleted, audio cleanup failed: " + err.Error()
	}
	if err := os.RemoveAll(meetings.SessionDir(dataDir, id)); err != nil {
		return "meeting deleted, audio cleanup failed: " + err.Error()
	}
	return ""
}

// RetryMeetingTranscribe reruns the final-pass transcript over a saved
// meeting's WAV files and marks it completed on success.
func (a *App) RetryMeetingTranscribe(id string) MeetingSaveResult {
	id = strings.TrimSpace(id)
	if id == "" {
		return MeetingSaveResult{Error: "meeting id required"}
	}
	st, err := a.openStore()
	if err != nil {
		return MeetingSaveResult{SessionID: id, Error: err.Error()}
	}
	ctx := context.Background()
	detail, err := st.GetSession(ctx, id)
	if err != nil {
		return MeetingSaveResult{SessionID: id, Error: err.Error()}
	}
	if detail.Kind != store.KindMeeting {
		return MeetingSaveResult{SessionID: id, Error: "session is not a meeting"}
	}
	if detail.Status == store.StatusRecording {
		return MeetingSaveResult{SessionID: id, Error: "meeting is still recording", Detail: &detail}
	}
	if strings.TrimSpace(detail.AudioMic) == "" && strings.TrimSpace(detail.AudioSystem) == "" {
		return MeetingSaveResult{SessionID: id, Error: "no saved audio for this meeting", Detail: &detail}
	}
	cfg, err := config.Load("")
	if err != nil {
		return MeetingSaveResult{SessionID: id, Error: err.Error(), Detail: &detail}
	}
	eng, err := engines.BuildMeetings(cfg)
	if err != nil {
		return MeetingSaveResult{SessionID: id, Error: err.Error(), Detail: &detail}
	}
	loadCtx, loadCancel := context.WithTimeout(context.Background(), 120*time.Second)
	tx, err := eng.Load(loadCtx)
	loadCancel()
	if err != nil {
		_ = eng.Unload()
		_ = st.SetSessionStatus(ctx, id, store.StatusFailed)
		return MeetingSaveResult{SessionID: id, Error: "engine load: " + err.Error(), Detail: detailPointer(st, ctx, id)}
	}
	defer func() { _ = eng.Unload() }()

	txCtx, txCancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer txCancel()
	opts := meetings.TranscribeOptions{
		MaxChunk:       10 * time.Second,
		Overlap:        time.Second,
		VadSensitivity: cfg.Asr.VadSensitivity,
		Model:          eng.Name(),
	}
	a.emitMeetingProgress("transcribing")
	segs, err := meetings.TranscribeSession(txCtx, st, tx, id, opts)
	if err != nil {
		_ = st.SetSessionStatus(ctx, id, store.StatusFailed)
		res := MeetingSaveResult{SessionID: id, Error: "transcription failed: " + err.Error()}
		res.Detail = detailPointer(st, ctx, id)
		return res
	}
	if err := st.SetSessionStatus(ctx, id, store.StatusCompleted); err != nil {
		res := MeetingSaveResult{SessionID: id, Error: "transcript saved but status update failed: " + err.Error()}
		res.Detail = detailPointer(st, ctx, id)
		return res
	}
	a.emitMeetingProgress("cleanup")
	cleanupErr := meetings.RemoveSessionAudio(ctx, st, id)
	detailPtr := detailPointer(st, ctx, id)
	res := MeetingSaveResult{SessionID: id, Segments: len(segs), Detail: detailPtr}
	if cleanupErr != nil {
		res.Error = "transcript saved, audio cleanup failed: " + cleanupErr.Error()
	}
	if detailPtr != nil {
		res.MicText = sessionChannelText(*detailPtr, store.ChannelMe)
		res.SystemText = sessionChannelText(*detailPtr, store.ChannelOther)
	}
	return res
}

func sessionChannelText(detail store.SessionDetail, ch store.Channel) string {
	parts := make([]string, 0, len(detail.Segments))
	for _, seg := range detail.Segments {
		if seg.Channel != ch {
			continue
		}
		if t := strings.TrimSpace(seg.Text); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " ")
}
