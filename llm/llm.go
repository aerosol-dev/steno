// Package llm is steno's BYOK OpenAI-compatible chat-completions client
// (DESIGN.md AI layer: named profiles assigned per feature; CF AI Gateway
// is just another profile - see docs/research/cf-ai-gateway-notes.md for
// when it wins: managed flow / resilience, not latency).
//
// Used for the optional dictation cleanup pass: the final transcript from
// the ASR engine goes through a small model that removes filler words
// ("um", "uh", …), stutters and false starts, fixes punctuation and
// homophones with sentence context. The raw text is always the fallback,
// any error returns the original transcript to the caller.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

const cleanupCommonRules = `- Remove filler words and verbal tics (um, uh, uh-huh, hmm, er, erm, like/you know when used as filler), repeated or stuttered words (e.g. "I I would"), and false starts.
- Fix punctuation and capitalization. Break into sensible sentences.
- Fix obvious homophone or mis-transcription mistakes using the surrounding context, but never invent content.
- Keep the speaker's meaning, language, names, numbers, technical terms and intent. Do NOT answer questions, summarize, or add anything.
- Never use em dashes (the U+2014 character). Use commas, colons, parentheses or a plain hyphen instead.
- Output ONLY the cleaned transcript text, no quotes, no commentary, no markdown.`

func cleanupPrompt(style string) string {
	switch style {
	case "natural":
		return `You lightly clean up raw speech-to-text dictation transcripts.

Rules:
` + cleanupCommonRules + `
- Keep the speaker's wording, contractions and informal phrasing. Do not paraphrase or formalize.`
	case "super_casual":
		return `You clean up raw speech-to-text dictation transcripts into very casual, relaxed conversational text.

Rules:
- Remove filler words and verbal tics (um, uh, uh-huh, hmm, er, erm, like/you know when used as filler), repeated or stuttered words (e.g. "I I would"), and false starts.
- Fix punctuation lightly and keep natural conversational sentences.
- Use lowercase for sentence starts and most wording. Keep proper nouns, acronyms and the pronoun "I" capitalized when needed for clarity.
- Keep casual contractions and informal phrasing the speaker used. Do not add slang or emojis that were not spoken.
- Fix obvious homophone or mis-transcription mistakes using the surrounding context, but never invent content.
- Keep the speaker's meaning, language, names, numbers, technical terms and intent. Do NOT answer questions, summarize, or add anything.
- Never use em dashes (the U+2014 character). Use commas, colons, parentheses or a plain hyphen instead.
- Output ONLY the cleaned transcript text, no quotes, no commentary, no markdown.`
	default:
		return `You clean up raw speech-to-text dictation transcripts into clear, professional written text.

Rules:
` + cleanupCommonRules + `
- Polish informal spoken contractions and slang into standard written equivalents when natural (for example "gonna" to "going to"), and smooth minor grammatical slips while preserving the speaker's meaning.`
	}
}

const bulletSummaryPrompt = `You summarize a raw speech-to-text dictation transcript into short bullet points.

Rules:
- Remove filler words, verbal tics, stutters, false starts and repetition.
- Keep the key points, facts, requests, decisions and action items. Use the speaker's language.
- Do not invent details, names, dates, numbers or tasks. Do not answer questions.
- Write each point as one short line beginning with "- ". No heading, preamble, commentary, markdown fences or quotes.
- Never use em dashes (the U+2014 character). Use commas, colons, parentheses or a plain hyphen instead.
- If the transcript has no meaningful content, output nothing.`

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model       string        `json:"model"`
	Temperature float64       `json:"temperature"`
	Messages    []chatMessage `json:"messages"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// Complete sends a system/user prompt pair to an OpenAI-compatible
// chat-completions endpoint (baseURL ends in /v1) and returns the text
// response. Thinking blocks are stripped; errors never include the API key.
func Complete(ctx context.Context, baseURL, model, apiKey, systemPrompt, userPrompt string) (string, error) {
	if strings.TrimSpace(userPrompt) == "" {
		return "", errors.New("llm: empty prompt")
	}
	body, err := json.Marshal(chatRequest{
		Model:       model,
		Temperature: 0,
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userPrompt},
		},
	})
	if err != nil {
		return "", err
	}
	endpoint := strings.TrimRight(baseURL, "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	// The opencode gateway requires this header on chat completions;
	// other OpenAI-compatible endpoints ignore unknown headers.
	req.Header.Set("x-opencode-session", "steno-cleanup")

	// No client-side timeout: the caller's context governs (long notes can
	// take minutes to clean up; the dictation path allows 10 minutes).
	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("llm: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("llm: read response: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		return "", fmt.Errorf("llm: %s: %s", resp.Status, truncate(strings.TrimSpace(string(raw)), 200))
	}
	var out chatResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("llm: bad response json: %w", err)
	}
	if out.Error != nil && out.Error.Message != "" {
		return "", errors.New("llm: " + out.Error.Message)
	}
	if len(out.Choices) == 0 {
		return "", errors.New("llm: no choices in response")
	}
	cleaned := strings.TrimSpace(out.Choices[0].Message.Content)
	cleaned = stripThink(cleaned)
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return "", errors.New("llm: empty response")
	}
	return cleaned, nil
}

// Clean sends a transcript through the cleanup prompt at an
// OpenAI-compatible endpoint (baseURL ends in /v1) and returns the
// cleaned text. Never mutates the input; on error the caller should fall
// back to the raw transcript.
func Clean(ctx context.Context, baseURL, model, apiKey, text string) (string, error) {
	return CleanWithStyle(ctx, baseURL, model, apiKey, "professional", text)
}

// CleanWithStyle runs the cleanup pass with the selected style. Unknown or
// empty style falls back to the professional default.
func CleanWithStyle(ctx context.Context, baseURL, model, apiKey, style, text string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return text, nil
	}
	return Complete(ctx, baseURL, model, apiKey, cleanupPrompt(style), text)
}

// CleanBullets runs the lossy bullet-point summary pass. Callers should
// deliver the raw transcript when it fails.
func CleanBullets(ctx context.Context, baseURL, model, apiKey, text string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return text, nil
	}
	return Complete(ctx, baseURL, model, apiKey, bulletSummaryPrompt, text)
}

// stripThink removes inline think blocks that some DeepSeek-format models
// emit before the answer.
const (
	thinkOpen  = "\x3cthink\x3e"
	thinkClose = "\x3c/think\x3e"
)

func stripThink(s string) string {
	for {
		open := strings.Index(s, thinkOpen)
		if open < 0 {
			break
		}
		rest := s[open+len(thinkOpen):]
		ci := strings.Index(rest, thinkClose)
		if ci < 0 {
			return s[:open] // unterminated - drop from here
		}
		s = s[:open] + rest[ci+len(thinkClose):]
	}
	return s
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// ListModels fetches the model ids available at an OpenAI-compatible
// endpoint (GET {baseURL}/models) using the API key. Used by the settings
// UI to populate the model dropdown from the endpoint the user configured.
func ListModels(ctx context.Context, baseURL, apiKey string) ([]string, error) {
	endpoint := strings.TrimRight(baseURL, "/") + "/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	req.Header.Set("x-opencode-session", "steno-settings")
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("llm: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("llm: read models response: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("llm: %s: %s", resp.Status, truncate(strings.TrimSpace(string(raw)), 200))
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("llm: bad models json: %w", err)
	}
	ids := make([]string, 0, len(out.Data))
	for _, m := range out.Data {
		if m.ID != "" {
			ids = append(ids, m.ID)
		}
	}
	sort.Strings(ids)
	if len(ids) == 0 {
		return nil, errors.New("llm: endpoint returned no models")
	}
	return ids, nil
}
