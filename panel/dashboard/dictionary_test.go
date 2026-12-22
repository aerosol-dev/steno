package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"steno/config"
	"steno/dictionary"
)

func TestSaveDictionaryNormalizesAndRejectsDuplicates(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	a := &App{}
	res := a.SaveDictionary(DictionaryInput{Entries: []dictionary.Entry{
		{Term: "  Steno ", Variants: []string{"staying out", "staying out"}},
	}})
	if res.Error != "" {
		t.Fatal(res.Error)
	}
	if len(res.Entries) != 1 || res.Entries[0].Term != "Steno" || len(res.Entries[0].Variants) != 1 {
		t.Fatalf("entries = %+v", res.Entries)
	}
	res = a.SaveDictionary(DictionaryInput{Entries: []dictionary.Entry{{Term: "Steno"}, {Term: "steno"}}})
	if res.Error == "" || !strings.Contains(res.Error, "duplicate term") {
		t.Fatalf("duplicate error = %q", res.Error)
	}
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Dictionary) != 1 || cfg.Dictionary[0].Term != "Steno" {
		t.Fatalf("saved dictionary changed by failed save: %+v", cfg.Dictionary)
	}
}

func TestDictionaryUIStatic(t *testing.T) {
	html, err := os.ReadFile("frontend/dist/index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`id="sec-dictionary"`, `id="dictionaryList"`, `id="dictTerm"`, `id="dictVariants"`, `id="saveDictionaryEntry"`, `id="dictionaryStatus"`} {
		if !strings.Contains(string(html), want) {
			t.Fatalf("dictionary UI missing %q", want)
		}
	}
	js, err := os.ReadFile("frontend/dist/main.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"SaveDictionary", "renderDictionary", "editDictionaryEntry", "removeDictionaryEntry"} {
		if !strings.Contains(string(js), want) {
			t.Fatalf("dictionary script missing %q", want)
		}
	}
}

func TestModelCatalogUIStatic(t *testing.T) {
	html, err := os.ReadFile("frontend/dist/index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`id="dictModelSelect"`, `id="dictModelDescription"`, `id="downloadModel"`, `id="deleteModel"`} {
		if !strings.Contains(string(html), want) {
			t.Fatalf("model catalog UI missing %q", want)
		}
	}
	js, err := os.ReadFile("frontend/dist/main.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"parakeet-unified-en-0.6b", "parakeet-tdt-0.6b-v3", "DownloadModel(", "DeleteModel(", "updateModelStatus"} {
		if !strings.Contains(string(js), want) {
			t.Fatalf("model catalog script missing %q", want)
		}
	}
}

func TestSaveDictationModelSelection(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dataDir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dataDir)
	a := &App{}
	// Nothing installed: auto cannot save.
	if got := a.SaveDictation(DictationInput{Language: "en", Model: "auto", Device: "auto"}); !strings.Contains(got, "model not downloaded") {
		t.Fatalf("missing model save = %q", got)
	}
	// Legacy .bin fallback keeps auto usable on an existing install.
	legacy := filepath.Join(dataDir, "steno", "models", "ggml-parakeet-tdt-0.6b-v3-q8_0.bin")
	if err := os.MkdirAll(filepath.Dir(legacy), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("legacy"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := a.SaveDictation(DictationInput{Language: "en", Model: "auto", Device: "gpu"}); got != "" {
		t.Fatalf("auto save with legacy fallback = %q", got)
	}
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Asr.Model != "auto" || cfg.Language != "en" || cfg.Asr.DictationDevice != "gpu" {
		t.Fatalf("saved config = model %q lang %q device %q", cfg.Asr.Model, cfg.Language, cfg.Asr.DictationDevice)
	}
	// Explicit catalog id without its file is rejected, and an unknown id is rejected.
	if got := a.SaveDictation(DictationInput{Language: "en", Model: "parakeet-unified-en-0.6b", Device: "auto"}); !strings.Contains(got, "model not downloaded") {
		t.Fatalf("explicit missing save = %q", got)
	}
	if got := a.SaveDictation(DictationInput{Language: "en", Model: "bogus", Device: "auto"}); !strings.Contains(got, "unknown model") {
		t.Fatalf("bogus model save = %q", got)
	}
}

func TestLoadSettingsListsCatalog(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	a := &App{}
	mode := a.LoadSettings().Dictation
	if mode.Model != "auto" || len(mode.Models) != 2 {
		t.Fatalf("dictation settings = model %q models %d", mode.Model, len(mode.Models))
	}
	ids := map[string]bool{}
	for _, m := range mode.Models {
		ids[m.ID] = true
	}
	if !ids["parakeet-unified-en-0.6b"] || !ids["parakeet-tdt-0.6b-v3"] {
		t.Fatalf("catalog ids = %+v", ids)
	}
}
