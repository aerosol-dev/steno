package dictionary

import (
	"sort"
	"strings"
	"unicode"
)

// Pair is one raw transcript and the cleaned text saved beside it.
type Pair struct {
	Raw     string
	Cleaned string
}

// Suggestion is a proposed dictionary entry derived from a correction.
// Nothing is saved until the user adds it.
type Suggestion struct {
	Term     string   `json:"term"`
	Variants []string `json:"variants,omitempty"`
	Count    int      `json:"count"`
}

type wordToken struct {
	text string
	norm string
}

type changeBlock struct {
	raw     string
	cleaned string
}

// commonWords keeps ordinary grammar and filler corrections out of the
// suggestions. Cleanup changes plenty of normal words, but only names,
// acronyms and jargon belong in the dictionary.
var commonWords = map[string]bool{
	"a": true, "an": true, "and": true, "are": true, "as": true, "at": true,
	"be": true, "been": true, "but": true, "by": true, "can": true,
	"could": true, "did": true, "do": true, "does": true, "for": true,
	"from": true, "gonna": true, "had": true, "has": true, "have": true,
	"he": true, "her": true, "here": true, "him": true, "his": true,
	"how": true, "i": true, "if": true, "in": true, "into": true,
	"is": true, "it": true, "its": true, "just": true, "like": true,
	"me": true, "more": true, "most": true, "my": true, "no": true,
	"not": true, "now": true, "of": true, "ok": true, "okay": true,
	"on": true, "one": true, "only": true, "or": true, "other": true,
	"our": true, "out": true, "over": true, "said": true, "same": true,
	"she": true, "should": true, "so": true, "some": true, "than": true,
	"that": true, "the": true, "their": true, "them": true, "then": true,
	"there": true, "these": true, "they": true, "this": true,
	"those": true, "through": true, "to": true, "too": true, "uh": true,
	"um": true, "up": true, "use": true, "very": true, "wanna": true,
	"want": true, "was": true, "we": true, "were": true, "what": true,
	"when": true, "where": true, "which": true, "while": true, "who": true,
	"why": true, "will": true, "with": true, "would": true, "yeah": true,
	"yes": true, "you": true, "your": true,
}

func normalizeToken(s string) string {
	s = strings.TrimFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\''
	})
	return strings.ToLower(s)
}

func tokenizeWords(s string) []wordToken {
	fields := strings.Fields(s)
	out := make([]wordToken, 0, len(fields))
	for _, field := range fields {
		norm := normalizeToken(field)
		if norm == "" {
			continue
		}
		out = append(out, wordToken{text: field, norm: norm})
	}
	return out
}

// maxDiffCells bounds the LCS table. Longer transcripts are skipped rather
// than spending unbounded memory on a suggestion.
const maxDiffCells = 250000

// diffBlocks returns runs where raw and cleaned text disagree. It uses a
// word-level longest common subsequence so a substitution stays one block.
func diffBlocks(raw, cleaned []wordToken) []changeBlock {
	n, m := len(raw), len(cleaned)
	if n == 0 || m == 0 || n*m > maxDiffCells {
		return nil
	}
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := 1; i <= n; i++ {
		for j := 1; j <= m; j++ {
			switch {
			case raw[i-1].norm == cleaned[j-1].norm:
				dp[i][j] = dp[i-1][j-1] + 1
			case dp[i-1][j] >= dp[i][j-1]:
				dp[i][j] = dp[i-1][j]
			default:
				dp[i][j] = dp[i][j-1]
			}
		}
	}

	var blocks []changeBlock
	var rawRun, cleanRun []string
	flush := func() {
		if len(rawRun) == 0 && len(cleanRun) == 0 {
			return
		}
		reverseStrings(rawRun)
		reverseStrings(cleanRun)
		blocks = append(blocks, changeBlock{
			raw:     strings.Join(rawRun, " "),
			cleaned: strings.Join(cleanRun, " "),
		})
		rawRun, cleanRun = nil, nil
	}
	i, j := n, m
	for i > 0 || j > 0 {
		switch {
		case i > 0 && j > 0 && raw[i-1].norm == cleaned[j-1].norm:
			flush()
			i--
			j--
		case j > 0 && (i == 0 || dp[i][j-1] >= dp[i-1][j]):
			cleanRun = append(cleanRun, cleaned[j-1].text)
			j--
		case i > 0:
			rawRun = append(rawRun, raw[i-1].text)
			i--
		}
	}
	flush()
	reverseBlocks(blocks)
	return blocks
}

func reverseStrings(s []string) {
	for i, j := 0, len(s)-1; i < j; i, j = i+1, j-1 {
		s[i], s[j] = s[j], s[i]
	}
}

func reverseBlocks(b []changeBlock) {
	for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
		b[i], b[j] = b[j], b[i]
	}
}

// plausibleTerm rejects grammar fixes, filler changes and overly long phrases.
func plausibleTerm(phrase string) bool {
	words := strings.Fields(phrase)
	if len(words) == 0 || len(words) > 3 {
		return false
	}
	letters := 0
	for _, word := range words {
		norm := normalizeToken(word)
		if norm == "" || commonWords[norm] {
			return false
		}
		for _, r := range norm {
			if unicode.IsLetter(r) {
				letters++
			}
		}
	}
	return letters >= 2
}

func displayTerm(current, next string) string {
	if current == "" {
		return next
	}
	first, _ := firstRune(current)
	nextFirst, _ := firstRune(next)
	if unicode.IsUpper(nextFirst) && !unicode.IsUpper(first) {
		return next
	}
	return current
}

func firstRune(s string) (rune, int) {
	for _, r := range s {
		return r, len(string(r))
	}
	return 0, 0
}

type termAggregate struct {
	term     string
	variants map[string]*variantAggregate
	count    int
}

type variantAggregate struct {
	display string
	count   int
}

// Suggest mines raw versus cleaned pairs for terms that cleanup changed.
// Existing entries and their variants are excluded. Results are grouped by
// term and sorted by how often the correction appeared.
func Suggest(pairs []Pair, entries []Entry) []Suggestion {
	known := map[string]bool{}
	for _, entry := range entries {
		if term := normalizeToken(entry.Term); term != "" {
			known[term] = true
		}
		for _, variant := range entry.Variants {
			if v := normalizeToken(variant); v != "" {
				known[v] = true
			}
		}
	}

	byTerm := map[string]*termAggregate{}
	for _, pair := range pairs {
		for _, block := range diffBlocks(tokenizeWords(pair.Raw), tokenizeWords(pair.Cleaned)) {
			term := strings.TrimSpace(block.cleaned)
			variant := strings.TrimSpace(block.raw)
			if !plausibleTerm(term) || variant == "" || strings.EqualFold(term, variant) {
				continue
			}
			termKey := normalizeToken(term)
			variantKey := normalizeToken(variant)
			if termKey == "" || variantKey == "" || known[termKey] || known[variantKey] {
				continue
			}
			agg := byTerm[termKey]
			if agg == nil {
				agg = &termAggregate{term: term, variants: map[string]*variantAggregate{}}
				byTerm[termKey] = agg
			}
			agg.term = displayTerm(agg.term, term)
			va := agg.variants[variantKey]
			if va == nil {
				va = &variantAggregate{display: variant}
				agg.variants[variantKey] = va
			}
			va.count++
			agg.count++
		}
	}

	out := make([]Suggestion, 0, len(byTerm))
	for _, agg := range byTerm {
		variants := make([]*variantAggregate, 0, len(agg.variants))
		for _, va := range agg.variants {
			variants = append(variants, va)
		}
		sort.Slice(variants, func(i, j int) bool {
			if variants[i].count != variants[j].count {
				return variants[i].count > variants[j].count
			}
			return variants[i].display < variants[j].display
		})
		s := Suggestion{Term: agg.term, Count: agg.count}
		for _, va := range variants {
			s.Variants = append(s.Variants, va.display)
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return strings.ToLower(out[i].Term) < strings.ToLower(out[j].Term)
	})
	return out
}
