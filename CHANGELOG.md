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

### Fixed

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

## [0.1.0] - 2026-10-16

First release of the Go core: PromptGate as a single, self-contained
binary. It succeeds the Laravel implementation (v1.x, now archived as
[promptgate-laravel](https://github.com/promptgate-ai/promptgate-laravel));
the AI Gateway, API Gateway, MCP and guardrail surfaces of v1.x return in
later 0.x releases.

### Added

- **Agent proxy** — drop-in OpenAI and Anthropic API paths
  (`/v1/chat/completions`, `/v1/completions`, `/v1/embeddings`,
  `/v1/responses`, `/v1/models`, `/v1/messages`,
  `/v1/messages/count_tokens`). Pointing `OPENAI_BASE_URL` or
  `ANTHROPIC_BASE_URL` at PromptGate is the whole integration.
- **True streaming** — response bytes are forwarded as they arrive; no
  buffering between provider and client.
- **Provider catalogue** — built-in presets for openai, anthropic, gemini,
  groq, mistral, together, deepseek, openrouter, xai and ollama; any preset
  can be overridden and custom OpenAI-compatible upstreams added in YAML.
- **Routing** — provider chosen by `X-PromptGate-Provider` header, a
  `provider:model` prefix, the distinctive prefix of a passthrough key
  (`gsk_…` → groq) or the default provider (`--provider`, default openai).
  OpenAI-format requests can target Anthropic through its OpenAI-compatible
  API.
- **Keys** — callers either pass their own provider key through or use a
  `pg_` key that unlocks the server-side provider keys, optionally limited
  to specific providers. Requests without a key are rejected; server keys
  are never used anonymously.
- **`promptgate keys`** — create (shown once), list, revoke, enable,
  delete. Only SHA-256 hashes are stored (`keys.yaml`, 0600).
- **Request log** — every request, including rejected ones, with
  provider, model, status, TTFB, duration, token usage and cost, in a local
  SQLite database. Token usage is read from responses while they stream;
  costs come from an embedded price table (378 models, generated from
  LiteLLM) with YAML overrides. Retention is configurable.
- **`promptgate logs`** (filters, `--follow`, `--json`) and
  **`promptgate stats`** (requests, errors, p50/p95 latency, TTFB, tokens,
  cost; `--by provider|model|key`).
- **Live console** — `promptgate start` prints one line per request in a
  terminal and stays quiet as a service (`logging.console`, `--quiet`).
- **Configuration** — one YAML file in the OS config directory, strict
  validation (unknown keys are errors), `${ENV}` references, and the
  precedence flag → environment → file → default for every setting. Config
  and keys reload automatically on change (and on SIGHUP); an invalid
  change keeps the running config.
- **CLI** — `setup` (commented config + first `pg_` key), `start`, `info`,
  `validate`, `version`, `install` / `uninstall` / `service` (launchd,
  systemd, Windows service; per-user by default), `update`.
- **Distribution** — binaries for Linux, macOS and Windows on amd64 and
  arm64, `.deb`/`.rpm`/`.apk` packages and a distroless container image.
  `curl -fsSL https://install.promptgate.dev/install.sh | sh` and
  `irm https://install.promptgate.dev/install.ps1 | iex` install with
  checksum verification.

### Security

- Releases are signed: `checksums.txt` carries an Ed25519 signature;
  `promptgate update` installs only when the signature verifies against the
  key compiled into the binary and the download matches its checksum.
- Upstream redirects are never followed, so credentials can't leak to
  other hosts; client cookies and credentials are not forwarded upstream.
- The request scanner reads duplicate and escaped JSON keys exactly like
  the providers do, so crafted bodies can't bypass routing decisions.
- The gateway listens on `127.0.0.1` by default and warns when exposed
  beyond localhost.

### Performance

Measured against the Laravel v1.0.0 baseline on the same machine (see
`bench/results/`):

- Gateway overhead at p50: **0.14 ms** (Laravel: ≈ 24 ms).
- Throughput with 16 concurrent clients: **≈ 22,000 req/s** (Laravel: ≈ 83).
- Streaming time to first byte: **0.27 ms** (Laravel: only after the full
  response).
- Request logging adds no measurable latency; the log writer sustains
  ≈ 190,000 rows/s and `stats` answers in ≈ 70 ms over one million requests.
- 14 MB binary (5.6 MB download), ready in ≈ 50 ms, ≈ 24 MB RAM at idle.

[Unreleased]: https://github.com/promptgate-ai/promptgate/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/promptgate-ai/promptgate/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/promptgate-ai/promptgate/releases/tag/v0.1.0
