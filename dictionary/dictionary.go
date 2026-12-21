// Package dictionary stores user-defined names, acronyms and domain terms.
// Entries guide cleanup prompts and apply deterministic whole-word
// replacements for known misheard variants.
package dictionary

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Entry is one personal dictionary term and optional misheard variants.
type Entry struct {
	Term     string   `json:"term"`
	Variants []string `json:"variants,omitempty"`
}

func normalizeSpace(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

// Normalize trims and collapses whitespace, removes empty entries, rejects
// case-insensitive duplicate terms and deduplicates variants. It returns a
// new slice and never mutates the input entries.
func Normalize(entries []Entry) ([]Entry, error) {
	out := make([]Entry, 0, len(entries))
	terms := map[string]string{}
	variantOwner := map[string]string{}
	for _, raw := range entries {
		term := normalizeSpace(raw.Term)
		if term == "" {
			continue
		}
		key := strings.ToLower(term)
		if prev, exists := terms[key]; exists {
			return nil, fmt.Errorf("dictionary: duplicate term %q (already %q)", term, prev)
		}
		terms[key] = term
		entry := Entry{Term: term}
		seen := map[string]bool{key: true}
		for _, rawVar := range raw.Variants {
			v := normalizeSpace(rawVar)
			if v == "" {
				continue
			}
			vk := strings.ToLower(v)
			if seen[vk] {
				continue
			}
			if owner, exists := variantOwner[vk]; exists {
				return nil, fmt.Errorf("dictionary: variant %q already maps to %q", v, owner)
			}
			seen[vk] = true
			variantOwner[vk] = term
			entry.Variants = append(entry.Variants, v)
		}
		out = append(out, entry)
	}
	return out, nil
}

// Prompt renders dictionary entries as an instruction block for cleanup
// prompts. Empty input returns an empty string.
func Prompt(entries []Entry) string {
	if len(entries) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Personal dictionary (use these exact spellings when the speaker says them or a listed misheard variant):\n")
	for _, e := range entries {
		term := normalizeSpace(e.Term)
		if term == "" {
			continue
		}
		b.WriteString("- ")
		b.WriteString(term)
		if len(e.Variants) > 0 {
			b.WriteString(" (misheard as: ")
			b.WriteString(strings.Join(e.Variants, ", "))
			b.WriteString(")")
		}
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}

type replacement struct {
	from string
	to   string
}

// Replace applies deterministic whole-word, case-insensitive dictionary
// corrections. Known variants and non-canonical casing of the term become
// the canonical term.
func Replace(text string, entries []Entry) string {
	if text == "" || len(entries) == 0 {
		return text
	}
	var pairs []replacement
	seen := map[string]bool{}
	for _, e := range entries {
		term := normalizeSpace(e.Term)
		if term == "" {
			continue
		}
		add := func(from string) {
			from = normalizeSpace(from)
			if from == "" {
				return
			}
			key := strings.ToLower(from)
			if seen[key] {
				return
			}
			seen[key] = true
			pairs = append(pairs, replacement{from: from, to: term})
		}
		add(term)
		for _, v := range e.Variants {
			add(v)
		}
	}
	if len(pairs) == 0 {
		return text
	}
	sort.SliceStable(pairs, func(i, j int) bool {
		return len(pairs[i].from) > len(pairs[j].from)
	})

	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); {
		matched := false
		for _, p := range pairs {
			if len(p.from) > len(text)-i {
				continue
			}
			if !strings.EqualFold(text[i:i+len(p.from)], p.from) {
				continue
			}
			end := i + len(p.from)
			if !wordBoundary(text, i, end) {
				continue
			}
			b.WriteString(p.to)
			i = end
			matched = true
			break
		}
		if matched {
			continue
		}
		_, size := utf8.DecodeRuneInString(text[i:])
		if size <= 0 {
			size = 1
		}
		b.WriteString(text[i : i+size])
		i += size
	}
	return b.String()
}

func wordBoundary(text string, start, end int) bool {
	if start > 0 {
		r, _ := utf8.DecodeLastRuneInString(text[:start])
		if isWordRune(r) {
			return false
		}
	}
	if end < len(text) {
		r, _ := utf8.DecodeRuneInString(text[end:])
		if isWordRune(r) {
			return false
		}
	}
	return true
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}
