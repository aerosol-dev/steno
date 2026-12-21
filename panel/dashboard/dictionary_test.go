package main

import (
	"os"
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
