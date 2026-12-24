package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func TestResolveConfiguredExists(t *testing.T) {
	dir := t.TempDir()
	configured := filepath.Join(dir, "custom.bin")
	if err := os.WriteFile(configured, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_DATA_HOME", dir)
	if got := Resolve(configured); got != configured {
		t.Fatalf("Resolve = %q, want %q", got, configured)
	}
}

func TestResolveFallsBackToDataDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	dataModel := filepath.Join(dir, "steno", "models", Parakeet.Filename)
	if err := os.MkdirAll(filepath.Dir(dataModel), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dataModel, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	configured := filepath.Join(t.TempDir(), Parakeet.Filename)
	if got := Resolve(configured); got != dataModel {
		t.Fatalf("Resolve = %q, want data dir path %q", got, dataModel)
	}
}

func TestResolveMissingReturnsDestination(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	missing := filepath.Join(t.TempDir(), "nowhere", "thing.bin")
	if got := Resolve(missing); got != missing {
		t.Fatalf("Resolve = %q, want configured %q", got, missing)
	}
	got := Resolve("")
	want := filepath.Join(dir, "steno", "models", Parakeet.Filename)
	if got != want {
		t.Fatalf("Resolve(\"\") = %q, want %q", got, want)
	}
}

func TestDownloadVerifiesAndRenames(t *testing.T) {
	payload := []byte("fake model bytes")
	sum := sha256.Sum256(payload)
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Length", "16")
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	a := Artifact{Filename: "m.bin", URL: srv.URL, SHA256: hex.EncodeToString(sum[:])}
	dest := filepath.Join(t.TempDir(), "models", "m.bin")
	var lastDone, lastTotal int64
	err := a.Download(context.Background(), dest, func(done, total int64) {
		lastDone, lastTotal = done, total
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("file = %q, err=%v", got, err)
	}
	if lastDone != int64(len(payload)) || lastTotal != int64(len(payload)) {
		t.Fatalf("progress = %d/%d", lastDone, lastTotal)
	}
	if _, err := os.Stat(dest + ".part"); !os.IsNotExist(err) {
		t.Fatal(".part file left behind")
	}
	// Second call sees the file exists and does not hit the server.
	if err := a.Download(context.Background(), dest, nil); err != nil {
		t.Fatal(err)
	}
	if hits != 1 {
		t.Fatalf("server hits = %d, want 1", hits)
	}
}

func TestDownloadBadHashRemovesPart(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("wrong bytes"))
	}))
	defer srv.Close()
	a := Artifact{Filename: "m.bin", URL: srv.URL, SHA256: "0000"}
	dest := filepath.Join(t.TempDir(), "m.bin")
	if err := a.Download(context.Background(), dest, nil); err == nil {
		t.Fatal("want hash error")
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("dest should not exist")
	}
	if _, err := os.Stat(dest + ".part"); !os.IsNotExist(err) {
		t.Fatal(".part should be cleaned up")
	}
}

func TestDownloadHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusNotFound)
	}))
	defer srv.Close()
	a := Artifact{Filename: "m.bin", URL: srv.URL, SHA256: "x"}
	if err := a.Download(context.Background(), filepath.Join(t.TempDir(), "m.bin"), nil); err == nil {
		t.Fatal("want error")
	}
}

func TestCatalogEntriesAndAutoSelection(t *testing.T) {
	if len(Catalog) != 2 {
		t.Fatalf("catalog entries = %d, want 2", len(Catalog))
	}
	u, ok := ByID(UnifiedEnglishID)
	if !ok || u.SHA256 != "4b50b6dd862bf6e346929aaf4f5eaacec003bfa3f56462d6c874b41ef2f38795" || !u.Streaming {
		t.Fatalf("unified entry = %+v ok=%v", u, ok)
	}
	v3, ok := ByID(ParakeetV3ID)
	if !ok || v3.SHA256 != "5859f77944efcd8eafa23a6350731960b2b55b2203df51f319665c807d802cc7" || v3.Streaming {
		t.Fatalf("v3 entry = %+v ok=%v", v3, ok)
	}
	if e, err := EntryForSelection("auto", "en"); err != nil || e.ID != UnifiedEnglishID {
		t.Fatalf("auto en = %+v err=%v", e, err)
	}
	if e, err := EntryForSelection("auto", "en-US"); err != nil || e.ID != UnifiedEnglishID {
		t.Fatalf("auto en-US = %+v err=%v", e, err)
	}
	if e, err := EntryForSelection("", "de"); err != nil || e.ID != ParakeetV3ID {
		t.Fatalf("auto de = %+v err=%v", e, err)
	}
	if _, err := EntryForSelection("missing", "en"); err == nil {
		t.Fatal("unknown model id accepted")
	}
}

func TestResolveModelAutoFallsBackToLegacyBin(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	legacy := filepath.Join(dir, "steno", "models", Parakeet.Filename)
	if err := os.MkdirAll(filepath.Dir(legacy), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("legacy"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := ResolveModel(ModelAuto, "en", legacy)
	if err != nil {
		t.Fatal(err)
	}
	if !r.LegacyFallback || r.Path != legacy || r.Entry.ID != UnifiedEnglishID {
		t.Fatalf("auto fallback = %+v", r)
	}
	// Explicit selection never uses the legacy file.
	r, err = ResolveModel(UnifiedEnglishID, "en", legacy)
	if err != nil {
		t.Fatal(err)
	}
	if r.LegacyFallback || r.Path == legacy {
		t.Fatalf("explicit resolved legacy = %+v", r)
	}
	// Downloading the catalog model wins over the legacy fallback.
	dest := ResolveEntry(r.Entry)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("gguf"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err = ResolveModel(ModelAuto, "en", legacy)
	if err != nil {
		t.Fatal(err)
	}
	if r.LegacyFallback || r.Path != dest {
		t.Fatalf("catalog model not preferred = %+v", r)
	}
}

func TestSupportsLanguageAndCatalogLanguages(t *testing.T) {
	en, _ := ByID(UnifiedEnglishID)
	if !en.SupportsLanguage("en") || !en.SupportsLanguage("en-US") || en.SupportsLanguage("nl") {
		t.Fatalf("unified language check wrong: en=%v en-US=%v nl=%v", en.SupportsLanguage("en"), en.SupportsLanguage("en-US"), en.SupportsLanguage("nl"))
	}
	v3, _ := ByID(ParakeetV3ID)
	if !v3.SupportsLanguage("pt-BR") || v3.SupportsLanguage("ja") {
		t.Fatalf("v3 language check wrong: pt-BR=%v ja=%v", v3.SupportsLanguage("pt-BR"), v3.SupportsLanguage("ja"))
	}
	langs := CatalogLanguages()
	if len(langs) != 25 || !sort.StringsAreSorted(langs) || langs[0] != "bg" || langs[24] != "uk" {
		t.Fatalf("CatalogLanguages = %v", langs)
	}
}
