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
	"net/url"
	"sort"
	"strconv"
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

// HTTPError is a non-2xx response from an OpenAI-compatible or Cloudflare
// endpoint. The detail is truncated and never contains the API key.
type HTTPError struct {
	StatusCode int
	Status     string
	Detail     string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("llm: %s: %s", e.Status, e.Detail)
}

func httpStatusError(resp *http.Response, raw []byte) error {
	return &HTTPError{
		StatusCode: resp.StatusCode,
		Status:     resp.Status,
		Detail:     truncate(strings.TrimSpace(string(raw)), 200),
	}
}

// DescribeError turns provider, network and context failures into a short
// message suitable for a notification or settings status. Full details stay
// in the caller's log.
func DescribeError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timed out"
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	var httpErr *HTTPError
	if errors.As(err, &httpErr) {
		switch httpErr.StatusCode {
		case 400, 422:
			return fmt.Sprintf("bad request (%d)", httpErr.StatusCode)
		case 401:
			return "API key rejected (401)"
		case 403:
			return "access denied (403)"
		case 404:
			return "endpoint or model not found (404)"
		case 408, 504:
			return fmt.Sprintf("provider timed out (%d)", httpErr.StatusCode)
		case 429:
			return "rate limited (429)"
		default:
			if httpErr.StatusCode >= 500 {
				return fmt.Sprintf("provider error (%d)", httpErr.StatusCode)
			}
			return fmt.Sprintf("request failed (%d)", httpErr.StatusCode)
		}
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		if urlErr.Timeout() {
			return "network timeout"
		}
		return "network error"
	}
	msg := strings.TrimSpace(strings.TrimPrefix(err.Error(), "llm:"))
	if msg == "" {
		return "unknown error"
	}
	return msg
}

func applyExtraHeaders(req *http.Request, headers map[string]string) {
	for key, val := range headers {
		k := strings.TrimSpace(key)
		v := strings.TrimSpace(val)
		if k == "" || v == "" || strings.EqualFold(k, "Authorization") {
			continue
		}
		req.Header.Set(k, v)
	}
}

// Complete sends a system/user prompt pair to an OpenAI-compatible
// chat-completions endpoint (baseURL ends in /v1) and returns the text
// response. Thinking blocks are stripped; errors never include the API key.
func Complete(ctx context.Context, baseURL, model, apiKey, systemPrompt, userPrompt string) (string, error) {
	return CompleteWithHeaders(ctx, baseURL, model, apiKey, nil, systemPrompt, userPrompt)
}

// CompleteWithHeaders is Complete with optional per-profile request headers
// such as cf-aig-gateway-id.
func CompleteWithHeaders(ctx context.Context, baseURL, model, apiKey string, headers map[string]string, systemPrompt, userPrompt string) (string, error) {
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
	applyExtraHeaders(req, headers)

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
		return "", httpStatusError(resp, raw)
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
	return CleanWithStyleHeaders(ctx, baseURL, model, apiKey, nil, style, text)
}

// CleanWithStyleHeaders is CleanWithStyle with optional request headers.
func CleanWithStyleHeaders(ctx context.Context, baseURL, model, apiKey string, headers map[string]string, style, text string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return text, nil
	}
	return CompleteWithHeaders(ctx, baseURL, model, apiKey, headers, cleanupPrompt(style), text)
}

// CleanBullets runs the lossy bullet-point summary pass. Callers should
// deliver the raw transcript when it fails.
func CleanBullets(ctx context.Context, baseURL, model, apiKey, text string) (string, error) {
	return CleanBulletsHeaders(ctx, baseURL, model, apiKey, nil, text)
}

// CleanOptions selects the provider, style and optional dictionary block
// for one cleanup or bullet-summary pass.
type CleanOptions struct {
	BaseURL          string
	Model            string
	APIKey           string
	Headers          map[string]string
	Style            string
	SummarizeBullets bool
	DictionaryPrompt string
}

// CleanWithOptions runs cleanup or bullet summary with the full option set.
func CleanWithOptions(ctx context.Context, opts CleanOptions, text string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return text, nil
	}
	prompt := cleanupPrompt(opts.Style)
	if opts.SummarizeBullets {
		prompt = bulletSummaryPrompt
	}
	if dp := strings.TrimSpace(opts.DictionaryPrompt); dp != "" {
		prompt += "\n\n" + dp
	}
	return CompleteWithHeaders(ctx, opts.BaseURL, opts.Model, opts.APIKey, opts.Headers, prompt, text)
}

// CleanBulletsHeaders is CleanBullets with optional request headers.
func CleanBulletsHeaders(ctx context.Context, baseURL, model, apiKey string, headers map[string]string, text string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return text, nil
	}
	return CompleteWithHeaders(ctx, baseURL, model, apiKey, headers, bulletSummaryPrompt, text)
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
// endpoint (GET {baseURL}/models), or the Cloudflare model search route
// when baseURL is a Cloudflare REST AI base.
func ListModels(ctx context.Context, baseURL, apiKey string) ([]string, error) {
	return ListModelsWithHeaders(ctx, baseURL, apiKey, nil)
}

// ListModelsWithHeaders is ListModels with optional per-profile headers
// (for example cf-aig-gateway-id).
func ListModelsWithHeaders(ctx context.Context, baseURL, apiKey string, headers map[string]string) ([]string, error) {
	if endpoint, ok := cloudflareModelSearchBase(baseURL); ok {
		return listCloudflareModels(ctx, endpoint, apiKey, headers)
	}
	return listOpenAIModels(ctx, baseURL, apiKey, headers)
}

func listOpenAIModels(ctx context.Context, baseURL, apiKey string, headers map[string]string) ([]string, error) {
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
	applyExtraHeaders(req, headers)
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
		return nil, httpStatusError(resp, raw)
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

// cloudflareModelSearchBase recognizes a Cloudflare REST AI base URL of the
// form https://api.cloudflare.com/client/v4/accounts/<id>/ai/v1 and returns
// the corresponding .../accounts/<id>/ai/models/search endpoint.
func cloudflareModelSearchBase(baseURL string) (string, bool) {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", false
	}
	path := strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(path, "/ai/v1") {
		return "", false
	}
	prefix := strings.TrimSuffix(path, "/v1")
	parts := strings.Split(strings.Trim(prefix, "/"), "/")
	account := ""
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] == "accounts" {
			account = parts[i+1]
			break
		}
	}
	if account == "" || !strings.HasSuffix(prefix, "/accounts/"+account+"/ai") {
		return "", false
	}
	search := *u
	search.Path = prefix + "/models/search"
	search.RawQuery = ""
	search.Fragment = ""
	return search.String(), true
}

func cloudflareModelID(item map[string]any) string {
	fallback := ""
	for _, key := range []string{"id", "name", "model", "model_id", "slug"} {
		raw, ok := item[key].(string)
		if !ok {
			continue
		}
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		if strings.HasPrefix(v, "@cf/") || strings.Contains(v, "/") {
			return v
		}
		if fallback == "" {
			fallback = v
		}
	}
	return fallback
}

type cloudflareModelsPage struct {
	Success    *bool            `json:"success"`
	Errors     []any            `json:"errors"`
	Result     []map[string]any `json:"result"`
	Data       []map[string]any `json:"data"`
	ResultInfo *struct {
		Page       int `json:"page"`
		PerPage    int `json:"per_page"`
		TotalPages int `json:"total_pages"`
		TotalCount int `json:"total_count"`
	} `json:"result_info"`
}

func listCloudflareModels(ctx context.Context, searchBase, apiKey string, headers map[string]string) ([]string, error) {
	client := &http.Client{Timeout: 10 * time.Second}
	seen := map[string]bool{}
	const perPage = 100
	const maxPages = 50
	page := 1
	for page <= maxPages {
		u, err := url.Parse(searchBase)
		if err != nil {
			return nil, fmt.Errorf("llm: %w", err)
		}
		q := u.Query()
		q.Set("page", strconv.Itoa(page))
		q.Set("per_page", strconv.Itoa(perPage))
		u.RawQuery = q.Encode()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		if apiKey != "" {
			req.Header.Set("Authorization", "Bearer "+apiKey)
		}
		req.Header.Set("x-opencode-session", "steno-settings")
		applyExtraHeaders(req, headers)
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("llm: %w", err)
		}
		raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		_ = resp.Body.Close()
		if rerr != nil {
			return nil, fmt.Errorf("llm: read cloudflare models response: %w", rerr)
		}
		if resp.StatusCode/100 != 2 {
			return nil, httpStatusError(resp, raw)
		}
		var out cloudflareModelsPage
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, fmt.Errorf("llm: bad cloudflare models json: %w", err)
		}
		if out.Success != nil && !*out.Success {
			return nil, fmt.Errorf("llm: cloudflare model search failed: %s", truncate(strings.TrimSpace(string(raw)), 200))
		}
		items := out.Result
		if len(items) == 0 && len(out.Data) > 0 {
			items = out.Data
		}
		added := 0
		for _, item := range items {
			id := cloudflareModelID(item)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			added++
		}
		totalPages := 0
		if out.ResultInfo != nil {
			totalPages = out.ResultInfo.TotalPages
		}
		if totalPages > 0 {
			if page >= totalPages {
				break
			}
		} else if len(items) < perPage || added == 0 {
			break
		}
		page++
	}
	ids := make([]string, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if len(ids) == 0 {
		return nil, errors.New("llm: endpoint returned no models")
	}
	return ids, nil
}
