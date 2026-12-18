package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
