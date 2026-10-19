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
  pii: {}                     # mask personal data
  prompt_injection: {}        # block takeover attempts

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

Roles come from the request itself: a message's `role` (wherever it
stands in the message, also after `content`), the top-level
`system` / `instructions` (system), and tool results — `role: tool`
messages, `tool_result` blocks, `function_call_output` items (tool).
Embeddings and completions input count as user. Guards that look for
things users type (keywords, prompt injection) read `user` only by
default, so the developer's own system prompt and earlier answers don't
trip them; guards that look for leaks (secrets, PII) read everything,
including tool results — where a `.env` file an agent just read ends up.

Ids, model names and tool definitions are never read; attachments are
read as described under [`attachments`](#attachments).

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

### Content detectors

| guard | finds | default | |
|---|---|---|---|
| `prompt_injection` | "ignore previous instructions", role assumption, system-prompt leaks, chat-template tokens — English and German | `block`, user content | [details](guard-injection.md) |
| `secrets` | API keys, tokens, private keys, connection-string passwords (PromptGate rules + 221 gitleaks formats) | `block`, all roles | [details](guard-secrets.md) |
| `pii` | e-mail, phone, IBAN, credit card, SSN, IP address — with checksums | `mask`, all roles | [details](guard-pii.md) |

### `attachments`

Files in requests — Anthropic `document` and `image` blocks, OpenAI
`file` and `image_url` parts, Responses `input_file` / `input_image`,
audio — are read like any other content: their text goes through every
content guard. No setting is needed for that; this rule changes it.

| format | read as |
|---|---|
| plain text (txt, md, csv, json, html, code) | text — can be masked; the file is re-encoded |
| docx, xlsx, pptx | text of the document, sheets, slides and notes |
| pdf with a text layer | text of every page |
| images, scanned or encrypted PDFs, audio, unknown formats, `http(s)` URLs, file ids | unreadable — see `unreadable` |

Formats are recognised by their content, not by the media type the
client claims.

| field | default | |
|---|---|---|
| `action` | `log` | `log` reads attachments; `block` refuses **every** request with an attachment (422 `Request blocked: attachments are not allowed.`) |
| `unreadable` | `allow` | `block` refuses attachments PromptGate can't read; `allow` passes them and logs `attachments: logged unreadable_image` |
| `max_bytes` | `20MB` | larger files count as unreadable (`too_large`) |
| `roles` | all | whose attachments the rule covers |
| `enabled` | `true` | `false` passes attachments unread |

```yaml
guardrails:
  keywords: { words: ["Project Falcon"] }
  attachments: { action: block }            # no files at all…
  keys:
    legal: { attachments: { action: log, unreadable: block } }   # …except for legal, read strictly
```

Findings in attachments name the format: `keywords: blocked keyword
[pdf]`, and the client reads `keyword detected in a pdf attachment`.
Office documents and PDFs can't be rewritten safely, so where a guard
would mask something in one, the request is refused instead
(`unmaskable_pdf`).

Reading runs in-process with limits: archives may unpack to 64 MB,
text is capped at 4 MB, PDFs at 2,000 pages and 5 s, and PDF parsing
runs isolated so a malformed file can't take the gateway down. A
10-page PDF takes about 0.7 ms, a 10-page docx 0.2 ms. Images are not
OCR'd; a vision-model check may follow.

Files uploaded beforehand through a provider's Files API arrive as a
`file_id` only — their content never passes PromptGate, so they are
unreadable.

More guards — reversible redaction, token saver, IP allowlist and time
windows — follow in v0.3.

## Performance

Requests are walked once, without decoding them into objects; content
is matched in lowercased copies with literal search instead of
case-insensitive regular expressions. With `keywords` and `length` on:
**4 µs** for a 2 KB chat request, **0.34 ms** for a 200 KB agent
context (≈ 590 MB/s, Apple M3 Pro). Without guardrails the stage costs
nothing.
