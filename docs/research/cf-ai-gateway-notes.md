# Cloudflare AI Gateway — integration notes (verified Dec 2026)

Researched for steno's AI routing decision. Full source conversation in
session archives; distilled facts:

## Endpoints (three generations, all live)

- **REST API (recommended, new)**:
  `https://api.cloudflare.com/client/v4/accounts/{account_id}/ai/v1/chat/completions`
  — OpenAI-compatible; models named `{provider}/{model}`
  (`openai/gpt-4.1-mini`). Also `/ai/v1/responses`, `/ai/v1/messages`
  (Anthropic), `/ai/run` (universal; all modalities incl. ASR).
- **Provider-native (deprecated tier)**:
  `https://gateway.ai.cloudflare.com/v1/{account_id}/{gateway_id}/{provider}`
  — swap-in for `api.openai.com/v1`.
- **Legacy unified** `/compat/chat/completions`: deprecated for single-model
  calls; still needed for dynamic routes (`model: "dynamic/{route}"`).

## Auth (mandatory since Nov 2025)

- REST API: `Authorization: Bearer {CF_API_TOKEN}`. Token gotcha: needs
  **Account › Workers AI › Read** or you get 401 err 10000.
- Provider-native: `cf-aig-authorization: Bearer {CF_token}` + provider key in
  the normal `Authorization` header. BYOK: store provider keys on the gateway
  (Secrets Store); client sends only the CF token. Token perms are
  account-wide — isolate managed vs personal on separate accounts.

## Caching / rate limits / retries

- Caching **off by default, exact-match only** (SHA-256 of
  provider+path+model+auth+body); semantic caching still "planned". Headers:
  `cf-aig-cache-ttl` (60s–1mo), `cf-aig-skip-cache`, `cf-aig-cache-key`;
  response `cf-aig-cache-status: HIT|MISS`. Text/image only, 25 MB max.
  → useless for dictation cleanup (every prompt unique).
- Gateway-level rate limits (429 on breach), off by default. Retries up to 5:
  `cf-aig-max-attempts` / `cf-aig-retry-delay` / `cf-aig-backoff`
  (constant|linear|exponential). Unified Billing accounts share
  200 req/60s (BYOK exempt).
- Fallbacks = dynamic routes or model aliases.

## Logging / privacy

Logs **on by default**: prompt, response, provider, tokens, cost, duration.
`cf-aig-collect-log-payload: false` drops bodies; `cf-aig-collect-log: false`
skips the entry. **Unified-Billing requests are always logged (metadata)**.
Post-Sept 2026 accounts use Workers Logs pricing/retention.

## Pricing

Gateway core **free** (analytics, caching, rate limiting, DLP). Inference
billed normally; **Unified Billing adds 5% on credit purchases**; Logpush
billed separately.

## Go pattern (no official SDK)

Use `sashabaranov/go-openai`:

```go
cfg := openai.DefaultConfig(cfToken)
cfg.BaseURL = fmt.Sprintf("https://api.cloudflare.com/client/v4/accounts/%s/ai/v1", acctID)
cfg.AddHeader("cf-aig-gateway-id", "steno")
cfg.AddHeader("cf-aig-collect-log-payload", "false")
cfg.AddHeader("cf-aig-skip-cache", "true")
// model: "openai/gpt-4.1-mini"
```

## STT

`/ai/run` supports Workers-AI whisper and `@cf/deepgram/nova-3`; Deepgram is
proxied natively (incl. live WebSockets). OpenAI `/audio/transcriptions` is
NOT in the documented provider-native surface. **Decision: steno's STT never
routes through the gateway** — local engines or direct providers.

## When the gateway is worth it (steno-specific)

- **Managed flow (roadmap persona)**: admin-configured AI for auto-school
  clients, metered against client platform credits — Unified Billing + spend
  guardrails + fallbacks is exactly this case.
- Multi-provider fallback/resilience, cross-app spend dashboards.
- NOT worth it: short, unique, latency-sensitive dictation cleanup — direct
  provider calls win (extra hop, exact-match cache can't hit, logs persist).
