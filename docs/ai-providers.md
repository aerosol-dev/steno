# AI providers and presets

Cleanup, meeting cleanup and meeting notes share an OpenAI-compatible chat
completions client. A profile stores a base URL ending in `/v1`, a model ID,
an optional API key reference (`key_env` or the OS keyring) and optional
headers such as `cf-aig-gateway-id`.

## Settings presets

Settings > Cleanup > Provider type fills the base URL and model hint. Every
field remains editable, and `Fetch` uses provider-aware model discovery.

| Preset | Base URL | Model example | Discovery | Notes |
| --- | --- | --- | --- | --- |
| OpenAI | `https://api.openai.com/v1` | `gpt-4.1-mini` | `GET /models` | Standard bearer key |
| Cloudflare AI Gateway | `https://api.cloudflare.com/client/v4/accounts/<account_id>/ai/v1` | `@cf/meta/llama-3.1-8b-instruct` or `openai/gpt-4.1-mini` | `GET /accounts/{account_id}/ai/models/search`, paginated | Token needs Workers AI Read or AI Gateway Run. Unified Billing bills usage through Cloudflare. Optional Gateway ID sets `cf-aig-gateway-id`. |
| OpenRouter | `https://openrouter.ai/api/v1` | `openai/gpt-4.1-mini` | `GET /models` | Model IDs use `provider/model` |
| Groq | `https://api.groq.com/openai/v1` | `llama-3.3-70b-versatile` | `GET /models` | Bearer key |
| Mistral | `https://api.mistral.ai/v1` | `mistral-small-latest` | `GET /models` | Bearer key |
| Ollama | `http://localhost:11434/v1` | `llama3.2` | `GET /models` | Local, key optional |
| LM Studio | `http://localhost:1234/v1` | `local-model` | `GET /models` | Local, key optional |
| Custom OpenAI-compatible | any `/v1` URL | any model ID | `GET /models` | Manual fallback when discovery is unavailable |

Cloudflare REST chat completions still use the normal
`{baseURL}/chat/completions` path. The model catalog is fetched from the
separate Cloudflare model search route and both `@cf/...` and
`provider/model` IDs are collected.

## Provider matrix and native protocol gaps

Presets only cover endpoints that implement the OpenAI chat completions and
models shapes.

| Provider | OpenAI-compatible path | Status |
| --- | --- | --- |
| OpenAI, OpenRouter, Groq, Mistral, Ollama, LM Studio | Yes | Preset |
| Cloudflare REST AI | Chat completions yes, model list separate | Preset with provider-aware discovery and gateway header |
| Gemini | OpenAI compatibility endpoint exists (`/v1beta/openai/`) | Use Custom with that URL. Native Gemini API needs an adapter. |
| Azure OpenAI | Requires deployment path, `api-version` query and `api-key` header | Needs a dedicated adapter, not just a preset |
| Anthropic | Native Messages API is not OpenAI-compatible | Needs an adapter unless using an OpenAI-compatible gateway |
| AWS Bedrock | SigV4 request signing | Needs an adapter |

Profile `headers` are sent on chat completions, model fetch and Cloudflare
search requests. `Authorization` remains controlled by the keyring/API key
field so a header cannot silently override credential resolution.
