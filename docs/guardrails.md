# Guardrails

Guardrails inspect every request before a provider sees it. They read
the content of the request in any API format — chat messages, system
prompts, tool calls and tool results, Responses API input, embeddings
input — and can refuse the request, mask what they find, or just record
it.

```yaml
guardrails:
  keywords:
    words: ["Project Falcon", "confidential"]   # block by default
  length:
    max_chars: 400000

  models:                     # per model alias
    local:
      keywords: { enabled: false }
  keys:                       # per pg_ key — wins over alias and global
    ci:
      keywords: { action: log }
```

## Actions

| action | effect |
|---|---|
| `block` | refuse with **422** in the client SDK's error shape — `Request blocked by guardrail keywords: keyword detected.` Nothing reaches a provider; no rate-limit token or budget is used. |
| `mask` | replace each finding with its label (`[KEYWORD]`, `[EMAIL]`, …) and forward the request |
| `log` | forward unchanged and record the finding |

Each guard lists the actions it supports; the first is its default.
Findings — guard, action, kind and count, never the matched text — go to
the console line, the request log (`promptgate logs`, `guard` in
`--json`) and the `promptgate_guardrail_findings_total` metric. A block
shows as the request's error.

## Settings every guard has

| field | default | description |
|---|---|---|
| `enabled` | `true` | `false` turns the guard off in this scope |
| `action` | per guard | `block`, `mask` or `log`, where supported |
| `roles` | per guard | whose content the guard reads: `user`, `assistant`, `system`, `tool` |

Roles come from the request itself: a message's `role`, the top-level
`system` / `instructions` (system), and tool results — `role: tool`
messages, `tool_result` blocks, `function_call_output` items (tool).
Embeddings and completions input count as user. Guards that look for
things users type (keywords, prompt injection) read `user` only by
default, so the developer's own system prompt and earlier answers don't
trip them; guards that look for leaks (secrets, PII) read everything,
including tool results — where a `.env` file an agent just read ends up.

Ids, model names, tool definitions and base64 media are never read.

## Scopes

Rules apply in three layers, each overriding the one before **field by
field**:

1. `guardrails.<guard>` — every request
2. `guardrails.models.<alias>.<guard>` — requests for that model alias
3. `guardrails.keys.<key>.<guard>` — requests with that `pg_` key

A list such as `words` is replaced, not extended. A scope can switch a
guard off (`enabled: false`) or on with its own settings. Guardrails
apply before routing, so every provider and fallback receives the same
inspected request. Config changes reload without a restart; a broken
rule keeps the running config and names its path
(`guardrails.keys.ci.keywords: …`).

## Guards

### `keywords`

Words or phrases that must not be sent.

| field | default | |
|---|---|---|
| `words` | — | list of words or phrases (required) |
| `whole_words` | `true` | match only whole words, so `ass` doesn't hit `class` |
| `case_sensitive` | `false` | |

Actions `block` (default), `mask`, `log`; roles `user`. The client is
not told which word matched.

### `length`

Bounds the total characters of content in one request.

| field | |
|---|---|
| `max_chars` | refuse larger requests |
| `min_chars` | refuse smaller ones |

Actions `block` (default), `log`. Message: `Request blocked: input too
long (412000 characters, max 400000).`

More guards — secrets, PII, prompt injection, reversible redaction,
token saver, IP allowlist and time windows — follow in v0.3.

## Performance

Requests are walked once, without decoding them into objects; content
is matched in lowercased copies with literal search instead of
case-insensitive regular expressions. With `keywords` and `length` on:
**4 µs** for a 2 KB chat request, **0.34 ms** for a 200 KB agent
context (≈ 590 MB/s, Apple M3 Pro). Without guardrails the stage costs
nothing.
