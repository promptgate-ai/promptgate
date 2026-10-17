# Routing and keys

PromptGate serves the OpenAI and Anthropic API paths, so the whole
integration is one environment variable:

```bash
export OPENAI_BASE_URL=http://127.0.0.1:7878/v1      # OpenAI SDKs, Codex
export ANTHROPIC_BASE_URL=http://127.0.0.1:7878      # Anthropic SDKs, Claude Code
```

| path | format |
|---|---|
| `POST /v1/chat/completions`, `/v1/completions`, `/v1/embeddings`, `/v1/responses`, `GET /v1/models` | OpenAI |
| `POST /v1/messages`, `/v1/messages/count_tokens` | Anthropic |
| `GET /healthz` | status |

## Which provider serves a request

The first rule that applies wins:

1. **Model alias** — `"model": "fast"` or `"model": "promptgate:fast"` uses
   the alias from `models:` (see below). An unknown `promptgate:` name is
   an error; operator-defined aliases win over every other rule.
2. **Header** `X-PromptGate-Provider: groq`
3. **Model prefix** `"model": "groq:llama-3.3-70b"` — the prefix is removed
   before the request is forwarded. Only names of configured providers
   count, so Ollama tags like `llama3:8b` are left alone.
4. **Key prefix** — a passthrough key with a distinctive prefix routes
   itself: `sk-ant-…` → anthropic, `gsk_…` → groq, `sk-or-…` → openrouter,
   `xai-…` → xai, `AIza…` → gemini.
5. **Default provider** — `--provider` / `PROMPTGATE_PROVIDER` /
   `default_provider` (default `openai`). Anthropic paths fall back to
   `anthropic` when the default doesn't speak the Messages API.

OpenAI paths work with every provider; requests to an Anthropic provider
use Anthropic's OpenAI-compatible API. Anthropic paths need an Anthropic
provider until cross-format translation ships.

## Model aliases

```yaml
models:
  fast:
    provider: groq
    model: llama-3.3-70b-versatile
    system: Answer briefly.          # used only if the request has no system prompt
    params: { temperature: 0.2, max_tokens: 500 }   # set only where the request is silent
  smart:
    provider: anthropic
    model: claude-sonnet-4-5
```

Clients send `"model": "fast"` and never learn the real model or provider.
The system prompt lands where each API expects it — a leading system
message (OpenAI Chat), `instructions` (OpenAI Responses) or `system`
(Anthropic) — and is skipped when the request already has one. `params`
use the provider's own field names; `model`, `messages`, `input`,
`system` and `stream` can't be set by an alias.

## Keys

Send your own provider key (passthrough) or a `pg_` key. With a `pg_` key
PromptGate uses the server-side provider key from the config, and the key's
`providers` restriction applies. Requests without a key get 401 — server-side
keys are never used anonymously. See [configuration](configuration.md#auth-modes).

Manage `pg_` keys with `promptgate keys create <name> [--provider openai]`,
`list`, `revoke`, `enable` and `delete` — changes take effect within seconds,
no restart needed. Per-key request rates are set under
[`limits:`](limits.md).

Errors come back in the shape your SDK expects (OpenAI or Anthropic), and
every response carries `X-PromptGate-Provider` naming the upstream.
