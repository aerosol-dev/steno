package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClean(t *testing.T) {
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("bad request: %v", err)
		}
		if len(req.Messages) != 2 || req.Messages[0].Role != "system" || req.Messages[1].Content != "um so like hello" {
			t.Errorf("unexpected messages: %+v", req.Messages)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"\u003cthink\u003ehmm\u003c/think\u003eSo, hello."}}]}`))
	}))
	defer srv.Close()

	out, err := Clean(context.Background(), srv.URL+"/v1", "test-model", "sk-test", "um so like hello")
	if err != nil {
		t.Fatal(err)
	}
	if out != "So, hello." {
		t.Fatalf("got %q", out)
	}
	if gotPath != "/v1/chat/completions" {
		t.Fatalf("path %q", gotPath)
	}
	if gotAuth != "Bearer sk-test" {
		t.Fatalf("auth %q", gotAuth)
	}
}

func TestCleanErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
	}))
	defer srv.Close()
	if _, err := Clean(context.Background(), srv.URL+"/v1", "m", "k", "hi"); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("want 401 error, got %v", err)
	}
}

func TestListModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer k1" {
			t.Errorf("auth = %q", r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"b-model"},{"id":"a-model"}]}`))
	}))
	defer srv.Close()
	ids, err := ListModels(context.Background(), srv.URL+"/v1", "k1")
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || ids[0] != "a-model" || ids[1] != "b-model" {
		t.Fatalf("ids = %v", ids)
	}
}

func TestListModelsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusUnauthorized)
	}))
	defer srv.Close()
	if _, err := ListModels(context.Background(), srv.URL+"/v1", "bad"); err == nil {
		t.Fatal("want error")
	}
}

func TestCompleteCustomPrompt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		if len(req.Messages) != 2 || req.Messages[0].Content != "sys prompt" || req.Messages[1].Content != "user prompt" {
			t.Fatalf("messages = %+v", req.Messages)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"custom answer"}}]}`))
	}))
	defer srv.Close()
	got, err := Complete(context.Background(), srv.URL+"/v1", "m", "k", "sys prompt", "user prompt")
	if err != nil || got != "custom answer" {
		t.Fatalf("complete = %q err=%v", got, err)
	}
}

func TestCompleteRespectsContextTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"late"}}]}`))
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	_, err := Complete(ctx, srv.URL+"/v1", "m", "k", "sys", "hello")
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want context deadline exceeded, got %v", err)
	}
}

func TestHTTPErrorAndDescribeError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
	}))
	defer srv.Close()
	_, err := Clean(context.Background(), srv.URL+"/v1", "m", "k", "hi")
	if err == nil {
		t.Fatal("want error")
	}
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != 401 {
		t.Fatalf("error = %T %v, want HTTPError 401", err, err)
	}
	if got := DescribeError(err); got != "API key rejected (401)" {
		t.Fatalf("DescribeError = %q", got)
	}
	cases := []struct {
		err  error
		want string
	}{
		{&HTTPError{StatusCode: 403}, "access denied (403)"},
		{&HTTPError{StatusCode: 404}, "endpoint or model not found (404)"},
		{&HTTPError{StatusCode: 429}, "rate limited (429)"},
		{&HTTPError{StatusCode: 502}, "provider error (502)"},
		{context.DeadlineExceeded, "timed out"},
		{context.Canceled, "cancelled"},
		{errors.New("llm: empty response"), "empty response"},
	}
	for _, tc := range cases {
		if got := DescribeError(tc.err); got != tc.want {
			t.Errorf("DescribeError(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
	if got := DescribeError(nil); got != "" {
		t.Fatalf("DescribeError(nil) = %q", got)
	}
}

func TestCleanPromptStyles(t *testing.T) {
	prof := cleanupPrompt("professional")
	nat := cleanupPrompt("natural")
	superCasual := cleanupPrompt("super_casual")
	for _, want := range []string{"professional written text", "Never use em dashes", "U+2014", "gonna"} {
		if !strings.Contains(prof, want) {
			t.Fatalf("professional prompt missing %q", want)
		}
	}
	for _, want := range []string{"lightly clean up", "Keep the speaker's wording", "Never use em dashes"} {
		if !strings.Contains(nat, want) {
			t.Fatalf("natural prompt missing %q", want)
		}
	}
	for _, want := range []string{"very casual", "lowercase for sentence starts", "proper nouns", "Do not add slang", "Never use em dashes"} {
		if !strings.Contains(superCasual, want) {
			t.Fatalf("super casual prompt missing %q", want)
		}
	}
	for _, prompt := range []string{prof, nat, superCasual} {
		if strings.Contains(prompt, "\u2014") {
			t.Fatal("prompt contains an actual em dash character")
		}
	}
}

func TestBulletSummaryPrompt(t *testing.T) {
	for _, want := range []string{"short bullet points", `beginning with "- "`, "Do not invent", "Never use em dashes", "U+2014", "output nothing"} {
		if !strings.Contains(bulletSummaryPrompt, want) {
			t.Fatalf("bullet summary prompt missing %q", want)
		}
	}
	if strings.Contains(bulletSummaryPrompt, "\u2014") {
		t.Fatal("bullet summary prompt contains an actual em dash character")
	}
}

func TestCompleteWithHeadersSendsProfileHeader(t *testing.T) {
	var gotGateway, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotGateway = r.Header.Get("cf-aig-gateway-id")
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"clean"}}]}`))
	}))
	defer srv.Close()
	got, err := CompleteWithHeaders(context.Background(), srv.URL+"/v1", "m", "tok",
		map[string]string{"cf-aig-gateway-id": "steno"}, "sys", "user")
	if err != nil || got != "clean" {
		t.Fatalf("got=%q err=%v", got, err)
	}
	if gotGateway != "steno" || gotAuth != "Bearer tok" {
		t.Fatalf("gateway=%q auth=%q", gotGateway, gotAuth)
	}
}

func TestListModelsCloudflareSearchPaginationAndHeaders(t *testing.T) {
	var pages []string
	var gotGateway string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/client/v4/accounts/acct123/ai/models/search" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("auth = %q", r.Header.Get("Authorization"))
		}
		gotGateway = r.Header.Get("cf-aig-gateway-id")
		if r.URL.Query().Get("per_page") != "100" {
			t.Errorf("per_page = %q", r.URL.Query().Get("per_page"))
		}
		page := r.URL.Query().Get("page")
		pages = append(pages, page)
		switch page {
		case "1":
			_, _ = w.Write([]byte(`{"success":true,"result_info":{"page":1,"per_page":100,"total_pages":2},"result":[{"id":"@cf/meta/llama-3"},{"name":"openai/gpt-4.1-mini"}]}`))
		case "2":
			_, _ = w.Write([]byte(`{"success":true,"result_info":{"page":2,"per_page":100,"total_pages":2},"result":[{"id":"@cf/meta/llama-3"},{"name":"anthropic/claude-x"}]}`))
		default:
			t.Errorf("unexpected page %q", page)
		}
	}))
	defer srv.Close()
	base := srv.URL + "/client/v4/accounts/acct123/ai/v1"
	ids, err := ListModelsWithHeaders(context.Background(), base, "tok", map[string]string{"cf-aig-gateway-id": "steno"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"@cf/meta/llama-3", "anthropic/claude-x", "openai/gpt-4.1-mini"}
	if len(ids) != len(want) {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("ids = %v, want %v", ids, want)
		}
	}
	if len(pages) != 2 || pages[0] != "1" || pages[1] != "2" {
		t.Fatalf("pages = %v", pages)
	}
	if gotGateway != "steno" {
		t.Fatalf("gateway header = %q", gotGateway)
	}
}

func TestCloudflareModelSearchBase(t *testing.T) {
	got, ok := cloudflareModelSearchBase("https://api.cloudflare.com/client/v4/accounts/abc123/ai/v1")
	if !ok || got != "https://api.cloudflare.com/client/v4/accounts/abc123/ai/models/search" {
		t.Fatalf("base = %q ok=%v", got, ok)
	}
	if _, ok := cloudflareModelSearchBase("https://api.example.com/v1"); ok {
		t.Fatal("plain OpenAI-compatible URL matched Cloudflare")
	}
}
