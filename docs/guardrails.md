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

### `secrets`

API keys, tokens, private keys and passwords in connection strings —
before they leave the network. An engineer pastes a snippet with a key,
an agent reads a `.env` file: the request is refused, or the secret is
masked and the model sees `[AWS_ACCESS_KEY]`.

Two rule sets, used together:

- **PromptGate's own** — AWS, Google, GitHub (all token types), GitLab,
  Slack, OpenAI (incl. `sk-proj-` / `sk-svcacct-` keys), Anthropic,
  OpenRouter, Groq, xAI, Hugging Face, Stripe, JWTs, private keys, npm,
  PyPI, Twilio, SendGrid, PromptGate's own `pg_` keys, and
  `scheme://user:password@host` (only the password is the secret).
  These win where both sets find the same key.
- **gitleaks** — 221 formats from the [gitleaks](https://github.com/gitleaks/gitleaks)
  rule set (MIT), with its entropy thresholds and allowlists, so
  placeholders such as `sk-xxxx…` or `${API_KEY}` don't count.

| field | default | |
|---|---|---|
| `kinds` | all | detect only these kinds, e.g. `[aws_access_key, github_pat]` |
| `exclude` | `[generic_api_key, hashicorp_tf_password, kubernetes_secret_yaml]` | kinds to skip; the defaults are generic `key = "…"` patterns that fire on sample code. `exclude: []` turns them on |
| `gitleaks` | `true` | `false` uses PromptGate's rules only |
| `custom` | — | your own formats: `{kind, pattern, keywords}`; RE2 syntax, or `/pattern/flags` as in v1 |

Actions `block` (default), `mask`, `log`; roles all — tool results are
where secrets usually appear. Attachments are scanned like messages, so
a key in an uploaded `.env` or spreadsheet is found too.

```yaml
guardrails:
  secrets:
    action: mask
    custom:
      - { kind: internal_token, pattern: 'itk_[a-z0-9]{32}', keywords: [itk_] }
```

Speed: each rule's regular expression only runs where its keyword
occurs, and only in a window as long as a match can be — keywords are
the literals every match must contain, derived from the expressions
(see `tools/gensecrets`). A 2 KB chat request takes 14 µs, 200 KB of
source code 2.5 ms. Text crafted to wake every rule is cut off after
50 ms + 0.25 ms per KB and reported as `incomplete_scan`: with `block`
the request is refused, never passed unchecked.

Measured with [pgfuzz](https://github.com/promptgate-ai/pgfuzz)
(1,400 synthetic secrets of seven kinds in code snippets): 100% caught.
Run over 1.4 MB of real source code and docs: no false positives.

The gitleaks set is updated with
`go run ./tools/gensecrets -in gitleaks.toml` (the file from the gitleaks
repository). Legacy Vault tokens (`s.…`, before Vault 1.10) are not
detected; `hvs.` tokens are.

### `pii`

Personal data — e-mail addresses, phone numbers, IBANs, credit card
numbers, US social security numbers and IP addresses — masked before a
provider sees it. The model reads `Mail [EMAIL] or call [PHONE]` and
can still answer.

| kind | finds | checked with |
|---|---|---|
| `email` | `ana.b+tag@firma.de` | a domain with a top-level domain; `scheme://user:pw@host` is left to `secrets` |
| `phone` | `+49 30 1234567`, `0049 …`, `(555) 123-4567`, `555-123-4567`, `1-555-123-4567`, `030 1234567`, `0171/1234567` | international numbers need `+` or `00`; national ones a trunk `0` or the US layout. Bare digit runs never match |
| `iban` | `DE89 3704 0044 0532 0130 00`, with or without spaces | the country's exact length and the mod-97 check digits |
| `credit_card` | 12–19 digits, bare or grouped by spaces or dashes | issuer prefix and length, Luhn check |
| `ssn` | `123-45-6789`, `123 45 6789`; nine bare digits only with "SSN" or "social" close by | the ranges the SSA issues (no `000`, `666`, `9xx`) |
| `ip_address` | IPv4 (also with port or CIDR) and IPv6 | loopback, `0.0.0.0` and `::` are skipped — they fill configs and say nothing about anyone |

| field | default | |
|---|---|---|
| `kinds` | all | detect only these kinds, e.g. `[email, iban]` |
| `validate` | `true` | `false` drops the checksum and range checks — more matches, more false positives |
| `allow` | — | values never reported, e.g. `support@acme.com`; `@acme.com` allows a whole domain |
| `custom` | — | your own formats: `{kind, pattern}`; RE2 syntax, or `/pattern/flags` as in v1 |

Actions `mask` (default), `block`, `log`; roles all — customer records
arrive in tool results as often as in prompts.

```yaml
guardrails:
  pii:
    allow: ["@acme.com"]
    custom:
      - { kind: employee_id, pattern: 'EMP-\d{6}' }   # masked as [EMPLOYEE_ID]
  keys:
    support-bot: { pii: { action: block, kinds: [credit_card, iban] } }
```

The built-in kinds are hand-written scanners rather than regular
expressions: one pass jumps from digit to digit, and checksums weed out
look-alikes such as order numbers, dates, versions and timestamps. A
2 KB chat request takes 2.6 µs including the walk, 200 KB of prose
0.16 ms. Measured with [pgfuzz](https://github.com/promptgate-ai/pgfuzz)
(5,000 synthetic values of five kinds, inline and in Markdown or code
blocks): 100% caught. Over 2.6 MB of real source code and docs, every
finding was real data — author addresses, test card numbers,
documentation examples — and none a false positive. Spelled-out
addresses (`ana at firma dot de`) are not detected; names and street
addresses need the contextual check planned for v0.3.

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

More guards — prompt injection, reversible redaction, token saver,
IP allowlist and time windows — follow in v0.3.

## Performance

Requests are walked once, without decoding them into objects; content
is matched in lowercased copies with literal search instead of
case-insensitive regular expressions. With `keywords` and `length` on:
**4 µs** for a 2 KB chat request, **0.34 ms** for a 200 KB agent
context (≈ 590 MB/s, Apple M3 Pro). Without guardrails the stage costs
nothing.
