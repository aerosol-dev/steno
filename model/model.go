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
