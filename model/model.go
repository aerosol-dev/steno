// Package model locates, resolves and downloads steno's speech model files.
//
// Models are not checked into git. A packaged build (Flatpak) can ship one
// read-only under /app/share/steno/models, while a dev/source install lets
// the app download the model on demand into the per-OS data dir.
package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"steno/config"
)

// Artifact is one downloadable model file with its expected hash.
type Artifact struct {
	Filename string // base name on disk
	URL      string
	SHA256   string
}

// Parakeet is the dictation model used by the resident bar.
var Parakeet = Artifact{
	Filename: "ggml-parakeet-tdt-0.6b-v3-q8_0.bin",
	URL: "https://huggingface.co/ggml-org/parakeet-GGUF/resolve/main/" +
		"ggml-parakeet-tdt-0.6b-v3-q8_0.bin",
	SHA256: "4d64e9e96c2792186d072fde0034df0ad670cf680a2f53069052ead827fd600e",
}

// ModelAuto asks the app to pick a catalog model from the configured
// language: English uses Parakeet Unified English, other languages use
// Parakeet v3.
const ModelAuto = "auto"

// Catalog IDs accepted in config asr.model.
const (
	UnifiedEnglishID = "parakeet-unified-en-0.6b"
	ParakeetV3ID     = "parakeet-tdt-0.6b-v3"
)

// CatalogEntry is one downloadable speech model. The catalog is intentionally
// small: two Parakeet entries cover English speed and multilingual breadth.
type CatalogEntry struct {
	ID          string
	Name        string
	Description string
	Filename    string
	URL         string
	SHA256      string
	SizeBytes   int64
	Languages   []string
	Streaming   bool
}

// Catalog lists the models the Settings > Dictation picker offers.
var Catalog = []CatalogEntry{
	{
		ID:          "moonshine-streaming-tiny",
		Name:        "Moonshine Streaming Tiny",
		Description: "English only, 50 MB, fastest live preview, lower accuracy",
		Filename:    "moonshine-streaming-tiny-Q8_0.gguf",
		URL:         "https://huggingface.co/handy-computer/moonshine-streaming-tiny-gguf/resolve/main/moonshine-streaming-tiny-Q8_0.gguf",
		SHA256:      "930e4622ad3a24158b91406c30c977fa6a26b34cb32d6ac3e57cfb23383a869e",
		SizeBytes:   50462816,
		Languages:   []string{"en"},
		Streaming:   true,
	},
	{
		ID:          "moonshine-streaming-small",
		Name:        "Moonshine Streaming Small",
		Description: "English only, 199 MB, sweet spot between tiny and Unified",
		Filename:    "moonshine-streaming-small-Q8_0.gguf",
		URL:         "https://huggingface.co/handy-computer/moonshine-streaming-small-gguf/resolve/main/moonshine-streaming-small-Q8_0.gguf",
		SHA256:      "d03670f69629b649085d0f44a63d97668b4119117cc9611a4e4ad94341713dfc",
		SizeBytes:   198506848,
		Languages:   []string{"en"},
		Streaming:   true,
	},
	{
		ID:          "moonshine-streaming-medium",
		Name:        "Moonshine Streaming Medium",
		Description: "English only, 296 MB, close to Unified accuracy",
		Filename:    "moonshine-streaming-medium-Q8_0.gguf",
		URL:         "https://huggingface.co/handy-computer/moonshine-streaming-medium-gguf/resolve/main/moonshine-streaming-medium-Q8_0.gguf",
		SHA256:      "f7c9564249b508f6012927ec4f9e536087da53a7047f858ca9975bea5f75299e",
		SizeBytes:   295793568,
		Languages:   []string{"en"},
		Streaming:   true,
	},
	{
		ID:          UnifiedEnglishID,
		Name:        "Parakeet Unified English 0.6B",
		Description: "English only, fastest live text",
		Filename:    "parakeet-unified-en-0.6b-Q8_0.gguf",
		URL: "https://huggingface.co/handy-computer/parakeet-unified-en-0.6b-gguf/resolve/main/" +
			"parakeet-unified-en-0.6b-Q8_0.gguf",
		SHA256:    "4b50b6dd862bf6e346929aaf4f5eaacec003bfa3f56462d6c874b41ef2f38795",
		SizeBytes: 731357568,
		Languages: []string{"en"},
		Streaming: true,
	},
	{
		ID:          ParakeetV3ID,
		Name:        "Parakeet v3 0.6B",
		Description: "25 languages, automatic language detection",
		Filename:    "parakeet-tdt-0.6b-v3-Q8_0.gguf",
		URL: "https://huggingface.co/handy-computer/parakeet-tdt-0.6b-v3-gguf/resolve/main/" +
			"parakeet-tdt-0.6b-v3-Q8_0.gguf",
		SHA256:    "5859f77944efcd8eafa23a6350731960b2b55b2203df51f319665c807d802cc7",
		SizeBytes: 739508576,
		Languages: []string{
			"bg", "hr", "cs", "da", "nl", "en", "et", "fi", "fr", "de", "el",
			"hu", "it", "lv", "lt", "mt", "pl", "pt", "ro", "ru", "sk", "sl",
			"es", "sv", "uk",
		},
		Streaming: false,
	},
}

// ByID looks up a catalog entry by its config id.
func ByID(id string) (CatalogEntry, bool) {
	id = strings.TrimSpace(id)
	for _, e := range Catalog {
		if e.ID == id {
			return e, true
		}
	}
	return CatalogEntry{}, false
}

// NormalizeLanguage lowercases a language code and strips the region
// subtag, so en-US and en_GB both become en.
func NormalizeLanguage(language string) string {
	language = strings.ToLower(strings.TrimSpace(language))
	if i := strings.IndexAny(language, "-_"); i >= 0 {
		language = language[:i]
	}
	return language
}

// IsEnglishLanguage reports whether a configured language selects the
// English-only unified model. Values like en-US or en_GB count as English.
func IsEnglishLanguage(language string) bool {
	language = NormalizeLanguage(language)
	if language == "" {
		return true
	}
	return language == "en"
}

// SupportsLanguage reports whether the entry can transcribe a language.
// An entry without a language list supports anything.
func (e CatalogEntry) SupportsLanguage(language string) bool {
	if len(e.Languages) == 0 {
		return true
	}
	language = NormalizeLanguage(language)
	if language == "" {
		language = "en"
	}
	for _, l := range e.Languages {
		if l == language {
			return true
		}
	}
	return false
}

// CatalogLanguages returns the sorted union of languages across the
// catalog. The Settings language dropdown offers these.
func CatalogLanguages() []string {
	seen := map[string]bool{}
	var out []string
	for _, e := range Catalog {
		for _, l := range e.Languages {
			if !seen[l] {
				seen[l] = true
				out = append(out, l)
			}
		}
	}
	sort.Strings(out)
	return out
}

// EntryForLanguage picks the automatic catalog model for a language.
func EntryForLanguage(language string) CatalogEntry {
	id := ParakeetV3ID
	if IsEnglishLanguage(language) {
		id = UnifiedEnglishID
	}
	e, _ := ByID(id)
	return e
}

// EntryForSelection resolves an explicit catalog id or ModelAuto. Unknown
// ids return an error so config and UI cannot silently use a different model.
func EntryForSelection(selection, language string) (CatalogEntry, error) {
	selection = strings.TrimSpace(selection)
	if selection == "" || strings.EqualFold(selection, ModelAuto) {
		return EntryForLanguage(language), nil
	}
	if e, ok := ByID(selection); ok {
		return e, nil
	}
	return CatalogEntry{}, fmt.Errorf("model: unknown model %q", selection)
}

// Artifact converts a catalog entry into its downloadable artifact.
func (e CatalogEntry) Artifact() Artifact {
	return Artifact{Filename: e.Filename, URL: e.URL, SHA256: e.SHA256}
}

// ResolveEntry returns the on-disk path for a catalog model: the per-OS data
// dir models folder first, then bundled read-only locations. When none exists
// it returns the data-dir download destination.
func ResolveEntry(e CatalogEntry) string {
	var cands []string
	dataDefault := ""
	if dir, err := config.DefaultDataDir(); err == nil {
		dataDefault = filepath.Join(dir, "models", e.Filename)
		cands = append(cands, dataDefault)
	}
	cands = append(cands, "/app/share/steno/models/"+e.Filename)
	if exe, err := os.Executable(); err == nil {
		cands = append(cands, filepath.Join(filepath.Dir(exe), "..", "share", "steno", "models", e.Filename))
	}
	cands = append(cands, "/usr/share/steno/models/"+e.Filename)
	for _, p := range cands {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	if dataDefault != "" {
		return dataDefault
	}
	return e.Filename
}

// Destination is the app-managed path to write a catalog model download to.
func Destination(e CatalogEntry) string {
	if dir, err := config.DefaultDataDir(); err == nil {
		return filepath.Join(dir, "models", e.Filename)
	}
	return e.Filename
}

// ResolvedModel is the result of resolving a config model selection.
type ResolvedModel struct {
	Path           string
	Entry          CatalogEntry
	Auto           bool
	LegacyFallback bool
}

// ResolveModel resolves asr.model + language. Auto selects the catalog entry;
// if the catalog file is not downloaded but the legacy .bin model exists, the
// old file is used so existing installs keep working until they download the
// new model. Explicit selections never fall back.
func ResolveModel(selection, language, legacyPath string) (ResolvedModel, error) {
	entry, err := EntryForSelection(selection, language)
	if err != nil {
		return ResolvedModel{}, err
	}
	auto := strings.TrimSpace(selection) == "" || strings.EqualFold(strings.TrimSpace(selection), ModelAuto)
	path := ResolveEntry(entry)
	if Exists(path) {
		return ResolvedModel{Path: path, Entry: entry, Auto: auto}, nil
	}
	if auto && strings.TrimSpace(legacyPath) != "" && Exists(legacyPath) {
		return ResolvedModel{Path: legacyPath, Entry: entry, Auto: true, LegacyFallback: true}, nil
	}
	return ResolvedModel{Path: path, Entry: entry, Auto: auto}, nil
}

// ResolveConfig resolves the configured asr.model + language, with the
// legacy .bin path as auto fallback.
func ResolveConfig(cfg *config.Config) (ResolvedModel, error) {
	if cfg == nil {
		return ResolvedModel{}, errors.New("model: nil config")
	}
	return ResolveModel(cfg.Asr.Model, cfg.Language, cfg.Asr.ParakeetModelPath)
}

// Resolve returns the model file to load. Order: the configured path when
// it exists, the app data dir models folder (XDG_DATA_HOME on Linux,
// Application Support on macOS, AppData on Windows), then bundled
// read-only locations (/app/share for Flatpak, ../share next to the
// executable, /usr/share). If none exists it returns the primary download
// destination (configured path or the per-OS data dir default).
func Resolve(configured string) string {
	name := Parakeet.Filename
	if configured != "" {
		name = filepath.Base(configured)
	}
	var cands []string
	if configured != "" {
		cands = append(cands, configured)
	}
	dataDefault := ""
	if dir, err := config.DefaultDataDir(); err == nil {
		dataDefault = filepath.Join(dir, "models", name)
		cands = append(cands, dataDefault)
	}
	cands = append(cands, "/app/share/steno/models/"+name)
	if exe, err := os.Executable(); err == nil {
		cands = append(cands, filepath.Join(filepath.Dir(exe), "..", "share", "steno", "models", name))
	}
	cands = append(cands, "/usr/share/steno/models/"+name)
	for _, p := range cands {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	if configured != "" {
		return configured
	}
	if dataDefault != "" {
		return dataDefault
	}
	return name
}

// Exists reports whether path is an existing regular file.
func Exists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

// Download fetches the artifact to dest, verifies its SHA-256 and renames
// it into place only on success. A temporary .part file is removed on any
// failure. progress is called periodically with bytes done and total
// (total is -1 if the server sent no Content-Length).
func (a Artifact) Download(ctx context.Context, dest string, progress func(done, total int64)) error {
	if strings.TrimSpace(dest) == "" {
		return errors.New("model: empty destination path")
	}
	if Exists(dest) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return fmt.Errorf("model: create dir: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return fmt.Errorf("model: request: %w", err)
	}
	req.Header.Set("User-Agent", "steno")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("model: download: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("model: download: %s", resp.Status)
	}
	total := resp.ContentLength
	tmp := dest + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return fmt.Errorf("model: temp file: %w", err)
	}
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmp)
	}
	h := sha256.New()
	pr := &progressReader{
		r:     resp.Body,
		total: total,
		cb:    progress,
	}
	if _, err := io.Copy(io.MultiWriter(f, h), pr); err != nil {
		cleanup()
		return fmt.Errorf("model: download body: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("model: close: %w", err)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, a.SHA256) {
		_ = os.Remove(tmp)
		return fmt.Errorf("model: sha256 mismatch: got %s want %s", got, a.SHA256)
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("model: rename into place: %w", err)
	}
	if progress != nil {
		progress(pr.done, total)
	}
	return nil
}

type progressReader struct {
	r     io.Reader
	done  int64
	total int64
	cb    func(done, total int64)
	last  time.Time
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.done += int64(n)
		if p.cb != nil && (p.last.IsZero() || time.Since(p.last) >= 250*time.Millisecond) {
			p.last = time.Now()
			p.cb(p.done, p.total)
		}
	}
	return n, err
}
