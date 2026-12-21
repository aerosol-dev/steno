package dictionary

import (
	"strings"
	"testing"
)

func TestNormalizeTrimsDeduplicatesAndRejectsConflicts(t *testing.T) {
	got, err := Normalize([]Entry{
		{Term: "  Steno  ", Variants: []string{" staying   out ", "Stay No", "staying out", ""}},
		{Term: "PostgreSQL", Variants: []string{"postgres sql"}},
		{Term: "  "},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Term != "Steno" || got[1].Term != "PostgreSQL" {
		t.Fatalf("normalized = %+v", got)
	}
	if len(got[0].Variants) != 2 || got[0].Variants[0] != "staying out" || got[0].Variants[1] != "Stay No" {
		t.Fatalf("variants = %+v", got[0].Variants)
	}
	if _, err := Normalize([]Entry{{Term: "Steno"}, {Term: "steno"}}); err == nil {
		t.Fatal("duplicate term accepted")
	}
	if _, err := Normalize([]Entry{{Term: "Steno", Variants: []string{"x"}}, {Term: "Other", Variants: []string{"X"}}}); err == nil {
		t.Fatal("conflicting variant accepted")
	}
}

func TestReplaceWholeWordsAndVariants(t *testing.T) {
	entries := []Entry{
		{Term: "Steno", Variants: []string{"staying out", "stay no"}},
		{Term: "PostgreSQL", Variants: []string{"postgres sequel"}},
	}
	in := "staying out is great, but concatenate stays out. STENO and postgres sequel."
	want := "Steno is great, but concatenate stays out. Steno and PostgreSQL."
	if got := Replace(in, entries); got != want {
		t.Fatalf("Replace = %q, want %q", got, want)
	}
	if got := Replace("already Steno here", entries); got != "already Steno here" {
		t.Fatalf("canonical text changed: %q", got)
	}
}

func TestPromptIsPlainAndStable(t *testing.T) {
	p := Prompt([]Entry{{Term: "Steno", Variants: []string{"staying out"}}, {Term: "Kubernetes"}})
	for _, want := range []string{"Personal dictionary", "use these exact spellings", "- Steno (misheard as: staying out)", "- Kubernetes"} {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt missing %q: %s", want, p)
		}
	}
	if strings.Contains(p, "\u2014") {
		t.Fatal("prompt contains em dash")
	}
	if Prompt(nil) != "" {
		t.Fatal("empty dictionary prompt not empty")
	}
}
