package main

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"steno/config"
	"steno/dictionary"
	"steno/store"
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
	for _, want := range []string{`id="sec-dictionary"`, `id="dictionaryList"`, `id="dictTerm"`, `id="dictVariants"`, `id="saveDictionaryEntry"`, `id="dictionaryStatus"`, `id="dictionarySuggestions"`, `id="scanDictionarySuggestions"`, `id="dictionarySuggestionsStatus"`} {
		if !strings.Contains(string(html), want) {
			t.Fatalf("dictionary UI missing %q", want)
		}
	}
	js, err := os.ReadFile("frontend/dist/main.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"SaveDictionary", "renderDictionary", "editDictionaryEntry", "removeDictionaryEntry", "SuggestDictionaryTerms", "renderDictionarySuggestions", "scanDictionarySuggestions", "addDictionarySuggestion", "restoreDictionarySuggestion", "Previously dismissed"} {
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
	for _, want := range []string{`id="dictModelSelect"`, `id="dictModelDescription"`, `id="downloadModel"`, `id="deleteModel"`, `id="finalizeSelect"`, `id="holdToTalk"`, `id="languageSelect"`, `id="languageTrigger"`, `id="languageList"`, `id="languageWarning"`} {
		if !strings.Contains(string(html), want) {
			t.Fatalf("model catalog UI missing %q", want)
		}
	}
	js, err := os.ReadFile("frontend/dist/main.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"parakeet-unified-en-0.6b", "parakeet-tdt-0.6b-v3", "DownloadModel(", "DeleteModel(", "updateModelStatus", "renderLanguageOptions", "languageWarningText", "languageSelect.getValue()"} {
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
	// The English-only model rejects other languages, Auto covers them.
	if got := a.SaveDictation(DictationInput{Language: "nl", Model: "parakeet-unified-en-0.6b", Device: "auto"}); !strings.Contains(got, "does not support nl") {
		t.Fatalf("unified + nl save = %q", got)
	}
	if got := a.SaveDictation(DictationInput{Language: "nl", Model: "auto", Device: "auto"}); got != "" {
		t.Fatalf("auto + nl save = %q", got)
	}
	// Region subtags normalize to their base language.
	if got := a.SaveDictation(DictationInput{Language: "pt-BR", Model: "auto", Device: "auto"}); got != "" {
		t.Fatalf("auto + pt-BR save = %q", got)
	}
	cfg, err = config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Language != "pt-BR" {
		t.Fatalf("saved language = %q", cfg.Language)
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

func TestSuggestDictionaryTermsFromHistory(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	a := &App{}
	st, err := a.openStore()
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	for i, pair := range []struct{ raw, cleaned string }{
		{"i use staying out", "I use Steno"},
		{"staying out is great", "Steno is great"},
	} {
		if _, err := st.SaveDictation(context.Background(), store.DictationInput{
			StartedAt:  start.Add(time.Duration(i) * time.Minute),
			DurationMS: 1000,
			Text:       pair.cleaned,
			RawText:    pair.raw,
			Model:      "test",
		}); err != nil {
			t.Fatal(err)
		}
	}
	res := a.SuggestDictionaryTerms(10)
	if res.Error != "" {
		t.Fatal(res.Error)
	}
	if res.Scanned != 2 || len(res.Suggestions) != 1 {
		t.Fatalf("result = %+v", res)
	}
	if got := res.Suggestions[0]; got.Term != "Steno" || got.Count != 2 {
		t.Fatalf("suggestion = %+v", got)
	}
	if saved := a.SaveDictionary(DictionaryInput{Entries: []dictionary.Entry{{Term: "Steno"}}}); saved.Error != "" {
		t.Fatal(saved.Error)
	}
	if res := a.SuggestDictionaryTerms(10); len(res.Suggestions) != 0 {
		t.Fatalf("known term suggested again: %+v", res.Suggestions)
	}
}

// TestFrontendWiringRefs verifies every element id referenced from main.js
// exists in index.html. A stale reference throws during script evaluation
// and takes down all frontend bindings, so it must never ship.
func TestFrontendWiringRefs(t *testing.T) {
	html, err := os.ReadFile("frontend/dist/index.html")
	if err != nil {
		t.Fatal(err)
	}
	js, err := os.ReadFile("frontend/dist/main.js")
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, m := range idRe.FindAllStringSubmatch(string(html), -1) {
		ids[m[1]] = true
	}
	if len(ids) < 50 {
		t.Fatalf("suspiciously few ids in index.html: %d", len(ids))
	}
	missing := map[string]bool{}
	for _, m := range dollarRe.FindAllStringSubmatch(string(js), -1) {
		id := m[1]
		if !ids[id] && !dynamicIDs[id] {
			missing[id] = true
		}
	}
	for _, m := range getElementByIdRe.FindAllStringSubmatch(string(js), -1) {
		id := m[1]
		if !ids[id] && !dynamicIDs[id] {
			missing[id] = true
		}
	}
	for id := range missing {
		t.Errorf("main.js references missing id %q", id)
	}
}

var idRe = regexp.MustCompile(`id="([A-Za-z0-9_-]+)"`)

var dollarRe = regexp.MustCompile(`\$\('([A-Za-z0-9_-]+)'\)`)

// getElementByIdRe covers the other DOM lookup style used in main.js.
var getElementByIdRe = regexp.MustCompile(`getElementById\('([A-Za-z0-9_-]+)'\)`)

// dynamicIDs are created at runtime or belong to other documents.
var dynamicIDs = map[string]bool{
	"calendarDayTitle": true, "calendarDayMeta": true,
	"calendarDaySummary": true,
}
