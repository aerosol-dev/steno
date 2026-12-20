# Dictation History

Completed dictations are saved locally in the shared SQLite store
(`<data dir>/steno.db`) as `kind='dictation'` sessions with one `me`
segment. History has no WAV retention: only text, timestamps, duration,
raw versus cleaned transcript and a sync marker are stored.

## When a dictation is saved

`panel/bar/session.go` finishes a session through `finalText`:

1. Trim the final transcript. Empty, cancelled or failed sessions return
   before saving.
2. Keep `rawText` from Parakeet, run optional AI cleanup, and keep the
   cleaned text as `text` with raw fallback on cleanup failure.
3. Save through `history.SaveDictation` **after cleanup and before
   clipboard and paste delivery**. A later paste failure still keeps the
   History row.
4. Record `startedAt` at capture-ready and `duration` at the finish signal,
   excluding final decode, cleanup and delivery time.
5. Store title `Dictation YYYY-MM-DD HH:MM`, segment `t0=0`, `t1=duration`,
   `text` (cleaned or raw), `raw_text`, and the configured dictation model.

Save failures are logged to `$XDG_RUNTIME_DIR/steno/live.log` and never
block delivery. The resident opens the store for the save and closes it,
so the dashboard can read concurrently through WAL and `busy_timeout=5000`.

## Raw versus cleaned

The detail card shows one transcript by default. When cleanup changed the
text, a `Cleaned` / `Raw` toggle appears. If cleanup was off, failed, or
returned identical text, the toggle is hidden. The list card shows the
cleaned/final text snippet.

## Settings and cloud stub

`history.mode` in config.json:

- `off`: discard completed dictations, make no History row
- `local` (default): save locally in SQLite
- `cloud`: call the cloud history sink first

Settings > History saves this setting. `history/` owns the cloud seam
`CloudSaver`; `StubCloudSaver` returns `history.ErrCloudNotConfigured`
until real cloud sync lands. In `cloud` mode:

- Cloud success creates no local row.
- Any cloud error or unavailable state falls back to a local row with
  `sync_state='pending'` so future cloud sync can retry it without data
  loss.
- Pending rows show a `Pending cloud` badge in History list and detail.

`history.mode` is read per completed dictation, so changing it does not
restart the resident bar.

## History UI and bindings

Sidebar **History** page:

- Search box filters title, cleaned text and raw text case-insensitively
  (SQLite `instr(lower(...))`, no wildcard escaping issues)
- Newest-first list with snippet, start time, duration and pending badge
- Detail card with timestamp, duration, text, `Cleaned` / `Raw` toggle,
  Copy and two-click Delete
- Refresh and Copy last quick actions
- Deleting removes the session and cascades its segment, rejects meeting
  ids and never touches meeting audio

Dashboard bindings in `panel/dashboard/history_data.go`:

- `ListHistory(query, limit)`: default 100, maximum 500
- `GetHistory(id)`: rejects non-dictation sessions
- `DeleteHistory(id)`: rejects non-dictation sessions

`history.GetDictation` and `history.DeleteDictation` validate kind before
store access. `store.ListDictations` joins the first segment per session,
filters `kind='dictation' AND status='completed'`, orders by
`started_at DESC, id DESC` and supports `limit`.

## Schema

Added to `sessions`:

- `sync_state TEXT NOT NULL DEFAULT ''` (`''` or `pending`)

Existing local databases get the column during `store.Open` migration.
`store.SaveDictation` inserts the session and segment in one transaction.
`DictationInput` and `DictationListItem` carry raw, cleaned and sync fields.

## Tests and checks

- `store/store_test.go`: save transaction, raw/cleaned split, newest-first,
  search cleaned/raw/title/special chars, limit, meeting isolation, delete,
  second read handle, old-database `sync_state` migration
- `history/history_test.go`: off/local/cloud modes, cloud success creates no
  local row, cloud failure stores pending fallback, title, list/detail/
  search/delete and meeting rejection
- `panel/dashboard/history_data_test.go`: actual Wails bindings for list,
  detail, search, delete and Settings `SaveHistory`
- `make test` runs root tests plus the dashboard binding test with Wails tags
- `node --check panel/dashboard/frontend/dist/main.js`
- Headless History page renders for list, detail with toggle and pending row
