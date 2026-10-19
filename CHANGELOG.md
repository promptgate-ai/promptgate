# Changelog

All notable changes to PromptGate are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- **Guardrails** — `guardrails:` inspects every request before a provider
  sees it, in any API format: messages, system prompts, tool calls and
  results, Responses and embeddings input. Actions `block` (422 in the
  SDK's error shape), `mask` (`[KEYWORD]`) and `log`; per-guard `roles`
  (user, assistant, system, tool); overrides per model alias and `pg_`
  key, field by field. Findings (never the matched text) appear in the
  console, the request log (`guard`, schema v3) and the
  `promptgate_guardrail_findings_total` metric. First guards: `keywords`
  (whole words, case-insensitive) and `length`. 4 µs for a 2 KB request.
- **Attachments are inspected** — text, docx, xlsx, pptx and PDFs with a
  text layer in requests (Anthropic documents, OpenAI file parts,
  Responses input files) are read in-process and checked by every
  content guard; text files can be masked. `guardrails.attachments`
  sets `action: block` to refuse all attachments, `unreadable: block` to
  refuse images, scans, remote URLs and file ids, and `max_bytes`.
  Formats are recognised by content; extraction is bounded against
  decompression bombs and isolated against malformed PDFs. New
  dependency: `github.com/ledongthuc/pdf` (BSD-3-Clause, pure Go).

- **Secret scanner** — `guardrails.secrets` finds API keys, tokens,
  private keys and passwords in connection strings in messages, tool
  results and attachments: PromptGate's curated rules (incl. current
  OpenAI `sk-proj-` keys, LLM providers and `pg_` keys) plus 221
  gitleaks formats with their entropy thresholds and allowlists. Block
  (default), mask (`[AWS_ACCESS_KEY]`) or log; `kinds`, `exclude`,
  `custom` patterns. Rules run only around literals every match must
  contain: 14 µs per 2 KB request, 2.5 ms per 200 KB of code; adversarial
  input is cut off and refused rather than scanned unbounded. pgfuzz
  recall 100%, no false positives on 1.4 MB of real code.
- **PII filter** — `guardrails.pii` masks e-mail addresses, phone
  numbers (international, US, national with trunk 0), IBANs, credit
  card numbers, US SSNs and IP addresses as `[EMAIL]`, `[PHONE]`, …;
  `block` and `log` too. Checksums and ranges (mod-97, Luhn, SSA
  ranges, issuer lengths) are on by default (`validate`); loopback and
  `0.0.0.0` are skipped; `allow` exempts values or whole domains;
  `custom` adds patterns (RE2 or v1's `/re/flags`). Hand-written
  scanners instead of regular expressions: 2.6 µs per 2 KB request.
  pgfuzz recall 100% over 5,000 values, no false positives on 2.6 MB of
  real code and docs.
- **Prompt-injection detection** — `guardrails.prompt_injection` blocks
  attempts to take over the model in English and German: ignoring or
  forgetting previous instructions, overriding rules, role assumption
  ("you are now …"), system-prompt leaks, jailbreak modes and smuggled
  chat-template tokens (`[INST]`, `<|im_start|>`, …). Phrases match word
  by word with gaps, so single words never trigger; zero-width
  characters, soft hyphens and odd spaces are stripped first. `kinds`,
  `languages`, `custom` phrases in a small syntax or regular
  expressions; user content by default, `mask`/`log` for tool results.
  pgfuzz recall 100% over 4,200 payloads incl. zero-width obfuscation;
  only real injection text found in 3.4 MB of code and docs. ≈ 6 µs for
  a 2 KB user message.
- **Reversible redaction** — `action: redact` on any guard that can
  mask replaces findings with numbered tokens (`[[EMAIL_001]]`, the
  same token for the same value) and puts the originals back into the
  answer: buffered JSON and event streams, every API format, after
  translation, in text and tool-call arguments. Tokens split across
  stream events are reassembled — an event ending in a token start
  waits for the next piece; text that isn't a token passes unchanged.
  The mapping lives only for the request. ≈ 0.5 µs per streamed event.
- **Token saver** — `guardrails.token_saver` trims tool results before
  any provider sees them: terminal escape codes and progress-bar
  redraws, trailing whitespace and blank-line runs, repeated outputs
  (the first copy stays, so prompt caches keep hitting) and, with
  `truncate_bytes`, oversized output (head and tail kept, cut at line
  ends). `action: log` is a dry run. Savings appear in the request log
  (`token_saver: trimmed duplicate×2 (41.7 KB)`) and in
  `promptgate_token_saver_bytes_total{key,mode}`. Transformers are a
  new guard kind: they run before every detector, which then scans the
  trimmed text.
- **Access rules** — `guardrails.ip_allowlist` (`allow` / `deny` with
  IPs and CIDRs) and `guardrails.time_window` (weekly windows with
  `days`, `from`, `to`, `timezone`; windows past midnight belong to the
  day they start) refuse with 403, globally, per alias or per key.
  `server.trusted_proxies` names reverse proxies whose
  `X-Forwarded-For` is read, from the right, so clients can't claim an
  address themselves. Guards may now set their block status.
- **Contextual PII** — `guardrails.pii_contextual` finds names, postal
  addresses, dates of birth and kinds you describe (`custom`) by asking
  a model through any configured provider. The model only lists what
  it found; PromptGate locates those strings as whole words and masks,
  redacts, blocks or logs them, so the model never rewrites a request
  and can't invent what gets changed. One call per new text, in
  parallel; answers cached by text, so a resent conversation costs a
  call for its new messages only. `on_error: allow|block`. Guards can
  now prepare per request (see `guard.Preparer`) and call providers
  with their server-side keys; the provider is checked when the config
  loads.
- **Guardrail quality gate** — `scripts/pgfuzz-gate.sh` runs pgfuzz
  against the built binary: recall of secrets, PII and prompt
  injection (≥ 99%) and, new, the false-positive rate on a negative
  corpus of benign look-alikes (100% must pass). CI runs it on every
  push once the pgfuzz deploy key is set.
- **`promptgate licenses`** and `THIRD_PARTY_NOTICES.md` — licenses of
  all third-party modules and data in the binary, generated by
  `tools/gennotices` and checked in CI; deb/rpm/apk packages install
  them under `/usr/share/doc/promptgate`.

### Changed

- The secret scanner's own rules ignore placeholders in docs and
  examples — `sk-xxxxxxxx…`, `ghp_YOUR_TOKEN_HERE…`, long runs of one
  character — as the gitleaks rules already did. Found by the new
  negative corpus.

- The keyword index of the secret scanner is a byte-class DFA with
  premultiplied states: ≈ 10% faster.
- Guardrails decode escaped JSON strings themselves instead of through
  `encoding/json`: 200 KB of source code is scanned 20–40% faster by
  every guard (PII 1.2 → 0.7 ms).

### Fixed

- `THIRD_PARTY_NOTICES.md` covers the modules of every release target
  (it missed `mousetrap`, linked into Windows builds only).
- Guardrails read a message's role even when `content` comes before
  `role` (clients that sort keys), and a content block's type even when
  it comes last; such messages and `tool_result` blocks were treated as
  user content, so `roles` settings didn't apply to them.
- `promptgate logs -f` no longer exits with "context canceled" when
  stopped while it reads the log.

## [0.2.0] - 2026-10-18

The teams release: one gateway that routes by name, limits and budgets
traffic per key, falls back when a provider fails, translates between
API formats, and exports Prometheus metrics. Every feature is configured
in `promptgate.yaml` and reloads without a restart, except the metrics
listener and the budget time zone.

### Added

- **Model aliases** — `models:` in YAML maps a name (`fast`, or explicitly
  `promptgate:fast`) to provider + model, an optional system prompt and
  default parameters. The system prompt goes into each API's slot
  (Chat `system` message, Responses `instructions`, Anthropic `system`)
  and only when the client sent none; client parameters always win.
  Unknown explicit aliases return 400.
- **Rate limits** — `limits:` caps requests per `pg_` key, model alias and
  provider (`60/m`, `{requests: 600/m, burst: 50}`, `"*"` for every name in
  a scope). Over the limit: 429 with `Retry-After`, in the SDK's error
  shape, logged like any request. In-memory token buckets (85 ns per check,
  no allocations); reloads keep counters, refused requests are not charged
  to earlier buckets.
- **Budgets** — `budgets:` caps spend per calendar day and month in USD
  and/or tokens for all traffic (`total`), per `pg_` key and per provider
  (`"*"` for every name), with `budgets.timezone`. A used-up budget answers
  402 (`insufficient_quota` / `billing_error`) before the request reaches a
  provider. Counters live in memory and are restored from the request log
  on start; checking costs nothing measurable.
- **Fallbacks** — an alias lists `fallbacks` (other aliases or
  `provider:model`) tried in order when its provider answers with a status
  in `fallback_on` (default `429`, `5xx`, `unreachable`) before any byte
  reached the client, or is at its rate limit or out of budget
  (spillover). Passthrough keys never travel to another provider. Failed
  attempts are logged (`after anthropic 529`; `fallback` in
  `logs --json`); the request log schema moves to v2 automatically.
- **Format translation** — chat requests reach every provider in either
  format: Anthropic clients (Claude Code) run on OpenAI, every
  OpenAI-compatible provider, Gemini and Cohere; OpenAI clients on Gemini
  and Cohere natively. Requests, answers, streams, tool calls, images,
  JSON output, usage and errors are translated through a canonical
  message model; content a format can't express is refused with 400.
  Same-format traffic stays byte for byte. Fallback chains may mix
  formats.
- **Native Gemini and Cohere adapters** — provider types `gemini`
  (`generateContent`, `x-goog-api-key`) and `cohere` (v2 Chat), presets
  `gemini-native` and `cohere` (`CO_API_KEY`); Cohere prices in the
  price table. Presets can name their price table entry (`prices`).
- **Guided `setup`** — in a terminal, setup asks for the default provider
  (keys found in the environment are marked), its API key (from the
  environment, or typed hidden and stored in the config), the listen
  address and a first `pg_` key with its name; it confirms before
  overwriting. `--yes` and non-terminal runs ask nothing, as before.
- **Logo and version** on `start`, `info`, `setup`, `update`, `install`
  and `version` — only in a terminal, never in `--json`, pipes or services;
  `NO_COLOR` respected.
- **Prometheus metrics** — `metrics.listen` (or `start --metrics`,
  `PROMPTGATE_METRICS_LISTEN`) serves `/metrics` on a separate port:
  requests by route, provider, model, key and status; latency and
  time-to-first-byte histograms; tokens and estimated cost; fallback
  requests and failed attempts by reason; in-flight requests; budget spend
  per day and month. Optional bearer `token`, `max_series` against
  client-driven label growth, configurable `buckets`. No dependencies,
  no allocations and no measurable overhead per request.
- **`promptgate budgets`** — spend against each budget, with % used; `--json`.
- **`logging.stats_retention`** (default `90d`) — the per-minute aggregates
  behind `stats` and budget history are kept separately from request rows.

### Changed

- Anthropic paths no longer refuse non-Anthropic providers; they
  translate. `count_tokens` and the non-chat OpenAI paths still need a
  provider of their own format (400 otherwise).
- Translated requests don't forward the client SDK's vendor headers
  (`anthropic-*`, `openai-*`, `x-stainless-*`).
- Rate-limit and budget refusals use the SDK error types
  (`rate_limit_error`, `insufficient_quota` / `billing_error`) instead of a
  generic gateway error.
- Per-minute aggregates are no longer deleted with `logging.retention`; they
  follow `logging.stats_retention`.
- The agent proxy handler is now a pipeline of stages (authenticate,
  read body, resolve, admit, budget, rate limit, forward). Provider rate
  limits and budgets are checked per candidate, so a fallback can take
  over.

### Known limitations

- The native Gemini and Cohere adapters are tested against their
  documented request, response and stream shapes, not yet against the
  live APIs. The OpenAI-compatible `gemini` preset is unchanged.
- Translation covers chat routes only; embeddings, completions, the
  Responses API and `count_tokens` need a provider of their own format.
- Rate-limit and budget counters live in one process; shared counters
  for several nodes are planned.

### Performance

Every v0.2 feature on at once — alias with fallback chain, rate limits,
budgets, request log, metrics scraped every second — measured with the
v0.1 matrix (`bench/results/2026-10-18-go-v0.2.0-release.md`):

- Gateway overhead at p50: **0.15 ms** buffered, **0.13 ms** streamed
  (v0.1.0: 0.14 / 0.12 ms).
- Throughput with 16 concurrent clients: **≈ 33,000 req/s**, 0 errors.
- Rate-limit check 85 ns, metrics recording 160 ns, both without
  allocations; budget checks and fallbacks cost nothing measurable while
  providers are healthy.
- Translating a streamed event between formats: ≈ 1 µs.
- 15.4 MB binary (6.2 MB gzip), ready in ≈ 60 ms, ≈ 32 MB RAM at idle.

## Earlier releases

- [0.1.x](docs/changelog/0.1.md)

[Unreleased]: https://github.com/promptgate-ai/promptgate/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/promptgate-ai/promptgate/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/promptgate-ai/promptgate/releases/tag/v0.1.0
