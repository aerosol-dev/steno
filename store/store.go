// Package store is steno's local SQLite session store.
//
// Local-first: the database is the source of truth for recordings and
// transcripts on this device. Auto-school Ingest v2 is an outbound client
// layered on top later (with per-user auth from the OS keyring/env), so
// capturing and transcribing a meeting never requires a network or login.
//
// The schema starts meetings-first: a session has a kind ("meeting" or
// "dictation"), channel-labelled segments ("me" for the mic, "other" for
// system audio) and optional audio file paths. Dictation rows can reuse
// the same tables later as single-channel sessions.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"steno/config"
)

// Kind distinguishes a meeting session from a later dictation row.
type Kind string

const (
	KindMeeting   Kind = "meeting"
	KindDictation Kind = "dictation"
)

// Status is a session's lifecycle state.
type Status string

const (
	StatusRecording Status = "recording"
	StatusCompleted Status = "completed"
	StatusFailed    Status = "failed"
)

// Channel is a channel-based speaker label: the mic is "me", the system
// loopback (other participants) is "other".
type Channel string

const (
	ChannelMe    Channel = "me"
	ChannelOther Channel = "other"
)

// SyncState marks a local dictation row that fell back from cloud saving and
// should be retried by a future cloud sync client. Empty means local-only.
type SyncState string

const (
	SyncNone    SyncState = ""
	SyncPending SyncState = "pending"
)

// ErrNotFound is returned when a session id does not exist.
var ErrNotFound = errors.New("store: not found")

// Session is one recording/transcription session.
type Session struct {
	ID           string     `json:"id"`
	Kind         Kind       `json:"kind"`
	Title        string     `json:"title"`
	StartedAt    time.Time  `json:"startedAt"`
	EndedAt      *time.Time `json:"endedAt,omitempty"`
	DurationMS   int64      `json:"durationMs"`
	Status       Status     `json:"status"`
	MicDevice    string     `json:"micDevice,omitempty"`
	SystemDevice string     `json:"systemDevice,omitempty"`
	AudioMic     string     `json:"audioMic,omitempty"`
	AudioSystem  string     `json:"audioSystem,omitempty"`
	Notes        string     `json:"notes,omitempty"`
	SyncState    SyncState  `json:"syncState,omitempty"`
}

// Segment is one transcript row on a session channel.
type Segment struct {
	ID        int64     `json:"id"`
	SessionID string    `json:"sessionId"`
	Channel   Channel   `json:"channel"`
	T0MS      int64     `json:"t0Ms"`
	T1MS      int64     `json:"t1Ms"`
	Text      string    `json:"text"`
	RawText   string    `json:"rawText,omitempty"`
	Model     string    `json:"model,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// Summary is one saved on-demand meeting summary. RangeStartMS and
// RangeEndMS are elapsed meeting milliseconds included in the snapshot.
type Summary struct {
	ID           int64     `json:"id"`
	SessionID    string    `json:"sessionId"`
	CreatedAt    time.Time `json:"createdAt"`
	RangeStartMS int64     `json:"rangeStartMs"`
	RangeEndMS   int64     `json:"rangeEndMs"`
	Text         string    `json:"text"`
}

// SessionDetail is a session with its ordered segments and saved summaries.
type SessionDetail struct {
	Session
	Segments  []Segment `json:"segments"`
	Summaries []Summary `json:"summaries,omitempty"`
}

// DictationInput is one completed final dictation to persist.
type DictationInput struct {
	StartedAt  time.Time
	DurationMS int64
	Title      string
	Text       string
	RawText    string
	Model      string
	SyncState  SyncState
}

// DictationListItem is a History list row (newest-first query result).
type DictationListItem struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	StartedAt  time.Time `json:"startedAt"`
	DurationMS int64     `json:"durationMs"`
	Text       string    `json:"text"`
	RawText    string    `json:"rawText,omitempty"`
	SyncState  SyncState `json:"syncState,omitempty"`
}

// Store owns a SQLite database handle.
type Store struct {
	db   *sql.DB
	path string
}

// DefaultPath returns the per-OS data-dir database path.
func DefaultPath() (string, error) {
	dir, err := config.DefaultDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "steno.db"), nil
}

// Open opens (creating parent dirs and schema if needed) the database at
// path. Use ":memory:" for tests.
func Open(path string) (*Store, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, fmt.Errorf("store: mkdir: %w", err)
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("store: open: %w", err)
	}
	// One connection keeps PRAGMAs (foreign_keys, busy_timeout, WAL)
	// consistently applied for this single-user local store.
	db.SetMaxOpenConns(1)
	for _, pragma := range []string{
		"PRAGMA foreign_keys = ON",
		"PRAGMA busy_timeout = 5000",
		"PRAGMA journal_mode = WAL",
	} {
		if _, err := db.Exec(pragma); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("store: %s: %w", pragma, err)
		}
	}
	s := &Store{db: db, path: path}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

// migrate applies the embedded schema. v1 is idempotent; later schema
// changes add numbered steps keyed on PRAGMA user_version.
func (s *Store) migrate() error {
	const schema = `
CREATE TABLE IF NOT EXISTS sessions (
	id TEXT PRIMARY KEY,
	kind TEXT NOT NULL CHECK (kind IN ('meeting','dictation')),
	title TEXT NOT NULL DEFAULT '',
	started_at INTEGER NOT NULL,
	ended_at INTEGER,
	duration_ms INTEGER NOT NULL DEFAULT 0,
	status TEXT NOT NULL CHECK (status IN ('recording','completed','failed')),
	mic_device TEXT NOT NULL DEFAULT '',
	system_device TEXT NOT NULL DEFAULT '',
	audio_mic TEXT NOT NULL DEFAULT '',
	audio_system TEXT NOT NULL DEFAULT '',
	notes TEXT NOT NULL DEFAULT '',
	sync_state TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS segments (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
	channel TEXT NOT NULL CHECK (channel IN ('me','other')),
	t0_ms INTEGER NOT NULL,
	t1_ms INTEGER NOT NULL,
	text TEXT NOT NULL,
	raw_text TEXT NOT NULL DEFAULT '',
	model TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_segments_session ON segments(session_id, t0_ms, id);
CREATE TABLE IF NOT EXISTS summaries (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
	created_at INTEGER NOT NULL,
	range_start_ms INTEGER NOT NULL DEFAULT 0,
	range_end_ms INTEGER NOT NULL DEFAULT 0,
	text TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_summaries_session ON summaries(session_id, created_at, id);
CREATE INDEX IF NOT EXISTS idx_sessions_started ON sessions(started_at DESC);
`
	if _, err := s.db.Exec(schema); err != nil {
		return fmt.Errorf("store: migrate: %w", err)
	}
	if err := s.ensureSessionColumn("sync_state", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	return nil
}

// ensureSessionColumn adds columns introduced after the original schema so
// existing local databases upgrade in place.
func (s *Store) ensureSessionColumn(name, ddl string) error {
	rows, err := s.db.Query(`PRAGMA table_info(sessions)`)
	if err != nil {
		return fmt.Errorf("store: sessions columns: %w", err)
	}
	found := false
	for rows.Next() {
		var cid, notNull, pk int
		var colName, colType string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &colName, &colType, &notNull, &dflt, &pk); err != nil {
			_ = rows.Close()
			return fmt.Errorf("store: scan sessions columns: %w", err)
		}
		if colName == name {
			found = true
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("store: sessions columns: %w", err)
	}
	_ = rows.Close()
	if found {
		return nil
	}
	if _, err := s.db.Exec(`ALTER TABLE sessions ADD COLUMN ` + name + ` ` + ddl); err != nil {
		return fmt.Errorf("store: add sessions.%s: %w", name, err)
	}
	return nil
}

func newID(now time.Time) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s-%s", now.UTC().Format("20060102T150405Z"), hex.EncodeToString(b[:]))
}

// CreateSession inserts a new session. Empty ID/StartedAt/Kind/Status are
// filled with a generated ID, now, meeting, recording.
func (s *Store) CreateSession(ctx context.Context, in Session) (Session, error) {
	if in.ID == "" {
		in.ID = newID(time.Now())
	}
	if in.StartedAt.IsZero() {
		in.StartedAt = time.Now()
	}
	if in.Kind == "" {
		in.Kind = KindMeeting
	}
	if in.Kind != KindMeeting && in.Kind != KindDictation {
		return Session{}, fmt.Errorf("store: invalid session kind %q", in.Kind)
	}
	if in.Status == "" {
		in.Status = StatusRecording
	}
	if in.Status != StatusRecording && in.Status != StatusCompleted && in.Status != StatusFailed {
		return Session{}, fmt.Errorf("store: invalid session status %q", in.Status)
	}
	if in.SyncState != SyncNone && in.SyncState != SyncPending {
		return Session{}, fmt.Errorf("store: invalid sync state %q", in.SyncState)
	}
	// Store timestamps in Unix milliseconds to keep SQLite rows compact
	// and comparable across languages (the auto-school web app speaks ms).
	_, err := s.db.ExecContext(ctx, `
INSERT INTO sessions (id, kind, title, started_at, ended_at, duration_ms, status,
	mic_device, system_device, audio_mic, audio_system, notes, sync_state)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.ID, string(in.Kind), in.Title, in.StartedAt.UnixMilli(), nullTimeMillis(in.EndedAt),
		in.DurationMS, string(in.Status), in.MicDevice, in.SystemDevice,
		in.AudioMic, in.AudioSystem, in.Notes, string(in.SyncState))
	if err != nil {
		return Session{}, fmt.Errorf("store: create session: %w", err)
	}
	return in, nil
}

// EndSession marks a session finished and records duration/status.
func (s *Store) EndSession(ctx context.Context, id string, durationMS int64, status Status) error {
	if status == "" {
		status = StatusCompleted
	}
	if status != StatusCompleted && status != StatusFailed {
		return fmt.Errorf("store: invalid end status %q", status)
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE sessions SET ended_at = ?, duration_ms = ?, status = ? WHERE id = ?`,
		time.Now().UnixMilli(), durationMS, string(status), id)
	if err != nil {
		return fmt.Errorf("store: end session: %w", err)
	}
	return requireAffected(res)
}

// SetSessionStatus changes a session's status without touching ended_at or
// duration (used when retrying final transcription).
func (s *Store) SetSessionStatus(ctx context.Context, id string, status Status) error {
	if status != StatusCompleted && status != StatusFailed {
		return fmt.Errorf("store: invalid status %q", status)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE sessions SET status = ? WHERE id = ?`, string(status), id)
	if err != nil {
		return fmt.Errorf("store: set status: %w", err)
	}
	return requireAffected(res)
}

// SetSessionAudio records the saved mic/system WAV paths and devices.
func (s *Store) SetSessionAudio(ctx context.Context, id, micDevice, systemDevice, micPath, systemPath string) error {
	res, err := s.db.ExecContext(ctx, `
UPDATE sessions SET mic_device = ?, system_device = ?, audio_mic = ?, audio_system = ? WHERE id = ?`,
		micDevice, systemDevice, micPath, systemPath, id)
	if err != nil {
		return fmt.Errorf("store: set audio: %w", err)
	}
	return requireAffected(res)
}

// AppendSegment adds one transcript segment and fills ID/CreatedAt.
func (s *Store) AppendSegment(ctx context.Context, seg Segment) (Segment, error) {
	if seg.SessionID == "" {
		return Segment{}, errors.New("store: segment needs session id")
	}
	if seg.Channel != ChannelMe && seg.Channel != ChannelOther {
		return Segment{}, fmt.Errorf("store: invalid channel %q", seg.Channel)
	}
	if seg.T0MS < 0 || seg.T1MS < seg.T0MS {
		return Segment{}, fmt.Errorf("store: invalid segment times %d..%d", seg.T0MS, seg.T1MS)
	}
	if seg.CreatedAt.IsZero() {
		seg.CreatedAt = time.Now()
	}
	res, err := s.db.ExecContext(ctx, `
INSERT INTO segments (session_id, channel, t0_ms, t1_ms, text, raw_text, model, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		seg.SessionID, string(seg.Channel), seg.T0MS, seg.T1MS, seg.Text, seg.RawText, seg.Model, seg.CreatedAt.UnixMilli())
	if err != nil {
		return Segment{}, fmt.Errorf("store: append segment: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Segment{}, fmt.Errorf("store: segment id: %w", err)
	}
	seg.ID = id
	return seg, nil
}

// GetSession returns a session with segments in time order.
func (s *Store) GetSession(ctx context.Context, id string) (SessionDetail, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT id, kind, title, started_at, ended_at, duration_ms, status,
	mic_device, system_device, audio_mic, audio_system, notes, sync_state
FROM sessions WHERE id = ?`, id)
	sess, err := scanSession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionDetail{}, ErrNotFound
	}
	if err != nil {
		return SessionDetail{}, fmt.Errorf("store: get session: %w", err)
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, session_id, channel, t0_ms, t1_ms, text, raw_text, model, created_at
FROM segments WHERE session_id = ? ORDER BY t0_ms, id`, id)
	if err != nil {
		return SessionDetail{}, fmt.Errorf("store: load segments: %w", err)
	}
	defer func() { _ = rows.Close() }()
	detail := SessionDetail{Session: sess}
	for rows.Next() {
		var seg Segment
		var channel string
		var createdMS int64
		if err := rows.Scan(&seg.ID, &seg.SessionID, &channel, &seg.T0MS, &seg.T1MS,
			&seg.Text, &seg.RawText, &seg.Model, &createdMS); err != nil {
			return SessionDetail{}, fmt.Errorf("store: scan segment: %w", err)
		}
		seg.Channel = Channel(channel)
		seg.CreatedAt = time.UnixMilli(createdMS)
		detail.Segments = append(detail.Segments, seg)
	}
	if err := rows.Err(); err != nil {
		return SessionDetail{}, fmt.Errorf("store: segments: %w", err)
	}
	summaries, err := s.ListSummaries(ctx, id)
	if err != nil {
		return SessionDetail{}, err
	}
	detail.Summaries = summaries
	return detail, nil
}

// ListSessions returns recent sessions (newest first) without segments.
func (s *Store) ListSessions(ctx context.Context, limit int) ([]Session, error) {
	return s.listSessions(ctx, "", limit)
}

// ListSessionsByKind returns recent sessions of one kind (for example
// KindMeeting for the Meetings module).
func (s *Store) ListSessionsByKind(ctx context.Context, kind Kind, limit int) ([]Session, error) {
	if kind != KindMeeting && kind != KindDictation {
		return nil, fmt.Errorf("store: invalid session kind %q", kind)
	}
	return s.listSessions(ctx, string(kind), limit)
}

func (s *Store) listSessions(ctx context.Context, kind string, limit int) ([]Session, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	query := `
SELECT id, kind, title, started_at, ended_at, duration_ms, status,
	mic_device, system_device, audio_mic, audio_system, notes, sync_state
FROM sessions`
	args := []any{}
	if kind != "" {
		query += ` WHERE kind = ?`
		args = append(args, kind)
	}
	query += ` ORDER BY started_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list sessions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Session
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan session: %w", err)
		}
		out = append(out, sess)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list sessions: %w", err)
	}
	return out, nil
}

// ReplaceSegments atomically swaps all transcript segments for a session
// (used by the final ASR pass: live chunks are provisional, final replaces
// them). Validation happens before the transaction; any error leaves the
// previous segments untouched.
// SaveDictation atomically inserts a completed dictation session and its
// single mic segment. Empty text is rejected so failed/empty dictations never
// create History rows.
func (s *Store) SaveDictation(ctx context.Context, in DictationInput) (SessionDetail, error) {
	text := strings.TrimSpace(in.Text)
	if text == "" {
		return SessionDetail{}, errors.New("store: dictation needs text")
	}
	raw := strings.TrimSpace(in.RawText)
	if raw == "" {
		raw = text
	}
	if in.StartedAt.IsZero() {
		in.StartedAt = time.Now()
	}
	if in.DurationMS < 0 {
		return SessionDetail{}, fmt.Errorf("store: invalid dictation duration %d", in.DurationMS)
	}
	if in.SyncState != SyncNone && in.SyncState != SyncPending {
		return SessionDetail{}, fmt.Errorf("store: invalid sync state %q", in.SyncState)
	}
	if strings.TrimSpace(in.Title) == "" {
		in.Title = "Dictation " + in.StartedAt.Format("2006-01-02 15:04")
	}
	id := newID(in.StartedAt)
	now := time.Now()
	ended := in.StartedAt.Add(time.Duration(in.DurationMS) * time.Millisecond)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return SessionDetail{}, fmt.Errorf("store: save dictation: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
INSERT INTO sessions (id, kind, title, started_at, ended_at, duration_ms, status,
	mic_device, system_device, audio_mic, audio_system, notes, sync_state)
VALUES (?, ?, ?, ?, ?, ?, ?, '', '', '', '', '', ?)`,
		id, string(KindDictation), in.Title, in.StartedAt.UnixMilli(), ended.UnixMilli(),
		in.DurationMS, string(StatusCompleted), string(in.SyncState)); err != nil {
		return SessionDetail{}, fmt.Errorf("store: save dictation: session: %w", err)
	}
	res, err := tx.ExecContext(ctx, `
INSERT INTO segments (session_id, channel, t0_ms, t1_ms, text, raw_text, model, created_at)
VALUES (?, ?, 0, ?, ?, ?, ?, ?)`,
		id, string(ChannelMe), in.DurationMS, text, raw, in.Model, now.UnixMilli())
	if err != nil {
		return SessionDetail{}, fmt.Errorf("store: save dictation: segment: %w", err)
	}
	segID, err := res.LastInsertId()
	if err != nil {
		return SessionDetail{}, fmt.Errorf("store: save dictation: segment id: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return SessionDetail{}, fmt.Errorf("store: save dictation: commit: %w", err)
	}
	seg := Segment{
		ID:        segID,
		SessionID: id,
		Channel:   ChannelMe,
		T0MS:      0,
		T1MS:      in.DurationMS,
		Text:      text,
		RawText:   raw,
		Model:     in.Model,
		CreatedAt: now,
	}
	return SessionDetail{
		Session: Session{
			ID:         id,
			Kind:       KindDictation,
			Title:      in.Title,
			StartedAt:  in.StartedAt,
			EndedAt:    &ended,
			DurationMS: in.DurationMS,
			Status:     StatusCompleted,
			SyncState:  in.SyncState,
		},
		Segments: []Segment{seg},
	}, nil
}

// ListDictations returns completed dictations newest first with an optional
// case-insensitive substring search over title, cleaned text and raw text.
func (s *Store) ListDictations(ctx context.Context, query string, limit int) ([]DictationListItem, error) {
	query = strings.TrimSpace(query)
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT s.id, s.title, s.started_at, s.duration_ms, s.sync_state, seg.text, seg.raw_text
FROM sessions s
JOIN segments seg ON seg.id = (
	SELECT id FROM segments WHERE session_id = s.id ORDER BY t0_ms, id LIMIT 1
)
WHERE s.kind = 'dictation' AND s.status = 'completed'
	AND (? = '' OR instr(lower(s.title || ' ' || seg.text || ' ' || seg.raw_text), lower(?)) > 0)
ORDER BY s.started_at DESC, s.id DESC
LIMIT ?`, query, query, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list dictations: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []DictationListItem
	for rows.Next() {
		var item DictationListItem
		var startedMS int64
		var sync string
		if err := rows.Scan(&item.ID, &item.Title, &startedMS, &item.DurationMS, &sync, &item.Text, &item.RawText); err != nil {
			return nil, fmt.Errorf("store: scan dictation: %w", err)
		}
		item.StartedAt = time.UnixMilli(startedMS)
		item.SyncState = SyncState(sync)
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list dictations: %w", err)
	}
	return out, nil
}

func (s *Store) ReplaceSegments(ctx context.Context, sessionID string, segs []Segment) error {
	for i := range segs {
		seg := &segs[i]
		seg.SessionID = sessionID
		if seg.Channel != ChannelMe && seg.Channel != ChannelOther {
			return fmt.Errorf("store: invalid channel %q", seg.Channel)
		}
		if seg.T0MS < 0 || seg.T1MS < seg.T0MS {
			return fmt.Errorf("store: invalid segment times %d..%d", seg.T0MS, seg.T1MS)
		}
		if seg.CreatedAt.IsZero() {
			seg.CreatedAt = time.Now()
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: replace segments: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM sessions WHERE id = ?`, sessionID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("store: replace segments: session: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM segments WHERE session_id = ?`, sessionID); err != nil {
		return fmt.Errorf("store: replace segments: delete: %w", err)
	}
	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO segments (session_id, channel, t0_ms, t1_ms, text, raw_text, model, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("store: replace segments: prepare: %w", err)
	}
	defer func() { _ = stmt.Close() }()
	for _, seg := range segs {
		if _, err := stmt.ExecContext(ctx, sessionID, string(seg.Channel), seg.T0MS, seg.T1MS,
			seg.Text, seg.RawText, seg.Model, seg.CreatedAt.UnixMilli()); err != nil {
			return fmt.Errorf("store: replace segments: insert: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: replace segments: commit: %w", err)
	}
	return nil
}

// AppendSummary saves one on-demand summary snapshot for a session and
// fills ID/CreatedAt.
func (s *Store) AppendSummary(ctx context.Context, sum Summary) (Summary, error) {
	if sum.SessionID == "" {
		return Summary{}, errors.New("store: summary needs session id")
	}
	if sum.RangeStartMS < 0 || sum.RangeEndMS < sum.RangeStartMS {
		return Summary{}, fmt.Errorf("store: invalid summary range %d..%d", sum.RangeStartMS, sum.RangeEndMS)
	}
	sum.Text = strings.TrimSpace(sum.Text)
	if sum.Text == "" {
		return Summary{}, errors.New("store: empty summary")
	}
	if sum.CreatedAt.IsZero() {
		sum.CreatedAt = time.Now()
	}
	res, err := s.db.ExecContext(ctx, `
INSERT INTO summaries (session_id, created_at, range_start_ms, range_end_ms, text)
VALUES (?, ?, ?, ?, ?)`,
		sum.SessionID, sum.CreatedAt.UnixMilli(), sum.RangeStartMS, sum.RangeEndMS, sum.Text)
	if err != nil {
		return Summary{}, fmt.Errorf("store: append summary: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Summary{}, fmt.Errorf("store: summary id: %w", err)
	}
	sum.ID = id
	return sum, nil
}

// ListSummaries returns a session's summaries in chronological order.
func (s *Store) ListSummaries(ctx context.Context, sessionID string) ([]Summary, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, session_id, created_at, range_start_ms, range_end_ms, text
FROM summaries WHERE session_id = ? ORDER BY created_at, id`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("store: list summaries: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Summary
	for rows.Next() {
		var sum Summary
		var createdMS int64
		if err := rows.Scan(&sum.ID, &sum.SessionID, &createdMS, &sum.RangeStartMS, &sum.RangeEndMS, &sum.Text); err != nil {
			return nil, fmt.Errorf("store: scan summary: %w", err)
		}
		sum.CreatedAt = time.UnixMilli(createdMS)
		out = append(out, sum)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: summaries: %w", err)
	}
	return out, nil
}

// SetSessionNotes updates a session's notes text without touching other
// fields.
func (s *Store) SetSessionNotes(ctx context.Context, id, notes string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE sessions SET notes = ? WHERE id = ?`, notes, id)
	if err != nil {
		return fmt.Errorf("store: set notes: %w", err)
	}
	return requireAffected(res)
}

// DeleteSession removes a session and its segments (ON DELETE CASCADE).
func (s *Store) DeleteSession(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete session: %w", err)
	}
	return requireAffected(res)
}

func requireAffected(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanSession(sc scanner) (Session, error) {
	var sess Session
	var kind, status, sync string
	var startedMS int64
	var endedMS sql.NullInt64
	if err := sc.Scan(&sess.ID, &kind, &sess.Title, &startedMS, &endedMS,
		&sess.DurationMS, &status, &sess.MicDevice, &sess.SystemDevice,
		&sess.AudioMic, &sess.AudioSystem, &sess.Notes, &sync); err != nil {
		return Session{}, err
	}
	sess.Kind = Kind(kind)
	sess.Status = Status(status)
	sess.SyncState = SyncState(sync)
	sess.StartedAt = time.UnixMilli(startedMS)
	if endedMS.Valid {
		t := time.UnixMilli(endedMS.Int64)
		sess.EndedAt = &t
	}
	return sess, nil
}

func nullTimeMillis(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UnixMilli()
}
