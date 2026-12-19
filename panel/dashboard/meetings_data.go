package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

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
		if sess.Status != store.StatusRecording {
			continue
		}
		_ = st.EndSession(ctx, sess.ID, wavDurationMS(sess.AudioMic, sess.AudioSystem), store.StatusFailed)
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
	detailPtr := detailPointer(st, ctx, id)
	res := MeetingSaveResult{SessionID: id, Segments: len(segs), Detail: detailPtr}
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

// audioMiddleware serves saved meeting WAVs to the webview for HTML audio
// playback. Only known meeting sessions and the mic/system files stored
// on their row are reachable.
func (a *App) audioMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/meeting-audio/") {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		rest := strings.TrimPrefix(r.URL.Path, "/meeting-audio/")
		parts := strings.Split(rest, "/")
		if len(parts) != 2 || parts[0] == "" || (parts[1] != "mic.wav" && parts[1] != "system.wav") {
			http.NotFound(w, r)
			return
		}
		path, err := a.meetingAudioPath(r.Context(), parts[0], parts[1])
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFile(w, r, path)
	})
}

func (a *App) meetingAudioPath(ctx context.Context, id, file string) (string, error) {
	st, err := a.openStore()
	if err != nil {
		return "", err
	}
	detail, err := st.GetSession(ctx, id)
	if err != nil {
		return "", err
	}
	if detail.Kind != store.KindMeeting {
		return "", errors.New("not a meeting")
	}
	path := detail.AudioMic
	if file == "system.wav" {
		path = detail.AudioSystem
	}
	if strings.TrimSpace(path) == "" {
		return "", errors.New("no audio file")
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() <= 44 {
		return "", errors.New("audio file unavailable")
	}
	return path, nil
}
