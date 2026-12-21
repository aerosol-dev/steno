# Personal dictionary

The personal dictionary stores names, acronyms and domain jargon that ASR or
cleanup often misspells. Entries live in the local `config.json` and require
no network access.

Each entry has a canonical `term` and optional `variants` describing common
mishearings.

```json
{
  "dictionary": [
    { "term": "Steno", "variants": ["staying out", "stay no"] },
    { "term": "PostgreSQL", "variants": ["postgres sequel"] }
  ]
}
```

## Behavior

- Settings > Dictionary adds, edits and removes entries.
- Terms and variants are trimmed, internal spaces collapsed and deduplicated.
  Duplicate terms (case-insensitive) and conflicting variants are rejected.
- Cleanup prompts receive the terms and variants as preferred spellings.
- Final dictation text receives deterministic whole-word, case-insensitive
  replacements for variants and canonical casing (for example `STENO` becomes
  `Steno`). The raw transcript saved in History remains the untouched ASR
  output, while the cleaned field and delivered text include dictionary
  corrections.
- Dictionary corrections also apply when AI cleanup is disabled or fails.
- Parakeet's current C API has no prompt or hotword hook. Prompt support is
  limited to the cleanup layer and any engine that exposes a text prompt
  (whisper.cpp). A future ASR hotword path can reuse the same entries.

## Not yet implemented

- Automatic suggestion of entries from user corrections without silently
  saving them.
