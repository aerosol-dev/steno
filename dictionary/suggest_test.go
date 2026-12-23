package dictionary

import "testing"

func TestSuggestFindsProperNounCorrections(t *testing.T) {
	got := Suggest([]Pair{
		{Raw: "i use staying out every day", Cleaned: "I use Steno every day"},
		{Raw: "staying out is great", Cleaned: "Steno is great"},
	}, nil)
	if len(got) != 1 {
		t.Fatalf("suggestions = %+v, want one", got)
	}
	s := got[0]
	if s.Term != "Steno" || s.Count != 2 || len(s.Variants) != 1 || s.Variants[0] != "staying out" {
		t.Fatalf("suggestion = %+v", s)
	}
}

func TestSuggestPrefersCanonicalCasing(t *testing.T) {
	got := Suggest([]Pair{
		{Raw: "cloud code is open", Cleaned: "Claude Code is open"},
		{Raw: "cloud code again", Cleaned: "claude code again"},
	}, nil)
	if len(got) != 1 || got[0].Term != "Claude" || got[0].Count != 2 {
		t.Fatalf("suggestions = %+v", got)
	}
}

func TestSuggestSkipsCommonWordChanges(t *testing.T) {
	got := Suggest([]Pair{
		{Raw: "i am gonna go", Cleaned: "I am going to go"},
		{Raw: "it was really fast", Cleaned: "It was very fast"},
	}, nil)
	if len(got) != 0 {
		t.Fatalf("suggestions = %+v, want none", got)
	}
}

func TestSuggestSkipsKnownTermsAndVariants(t *testing.T) {
	pairs := []Pair{{Raw: "use staying out", Cleaned: "use Steno"}}
	if got := Suggest(pairs, []Entry{{Term: "Steno"}}); len(got) != 0 {
		t.Fatalf("known term suggestions = %+v", got)
	}
	if got := Suggest(pairs, []Entry{{Term: "Steno", Variants: []string{"staying out"}}}); len(got) != 0 {
		t.Fatalf("known variant suggestions = %+v", got)
	}
}

func TestSuggestIgnoresUnchangedText(t *testing.T) {
	if got := Suggest([]Pair{{Raw: "same words here", Cleaned: "same words here"}}, nil); len(got) != 0 {
		t.Fatalf("suggestions = %+v", got)
	}
}
