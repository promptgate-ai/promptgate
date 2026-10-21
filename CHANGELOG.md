# Changelog

All notable changes to PromptGate are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- **Web UI (foundation)** — the binary now serves a web UI, on by
  default on its own port, localhost only (`ui.listen`, default
  `127.0.0.1:7879`), or under a path of the gateway's port (`ui.mount`);
  `ui.enabled: false`, `PROMPTGATE_UI_LISTEN=off` or `start --ui off`
  turn it off. Page shell, navigation, light and dark theme and the v1
  components; fonts and assets embedded, no external requests, strict
  Content-Security-Policy. Pages follow during v0.6. See `docs/ui.md`.
- **Web UI sign-in** — users live in the request log's database (schema
  v11), passwords as PBKDF2-SHA256 hashes from Go's standard library.
  The first start creates `admin` with a random password, shows it once
  (and saves it in `ui-initial-password` until it is changed) and asks
  for a new one at the first sign-in. Sessions are cookies with only a
  hash stored (`ui.session_ttl`, 12h idle, a week at most;
  `ui.secure_cookies`), every form post needs the session's CSRF token
  and cross-site posts are refused; 5 failed sign-ins per user and 20
  per address in 15 minutes; sign-ins and changes go into an audit
  trail. `promptgate ui users [add|remove]` and `ui passwd` manage users
  with or without a running gateway. With `logging.store: off` the UI
  stays off.
- The Docker image serves the UI on port 7879.
- **Web UI dashboard** — today's requests (against yesterday by the same
  hour), error rate, p95/p50 latency and spend; requests per hour over
  24 hours (failed in red) and spend per day over 30 days as SVG charts
  drawn on the server; the busiest models and keys; the budgets closest
  to their limit (the numbers of `promptgate budgets`); endpoint
  anomalies of the last hour; gateway facts. Refreshes itself every 30
  seconds while visible.
- **Web UI logs** — every request, filtered by time, status, model,
  provider, key, end user (hashed ids match plain input), endpoint and
  session, 100 per page; a live view adds new requests as they are
  logged (server-sent events reading the log once a second, never the
  request path; 32 at most); each request's page shows all it logged,
  links to related requests and, with `logging.bodies`, the bodies.
- **Web UI cost** — spend over 7, 30 or 90 days, this or last month,
  against the period before; a bar per day; a table by model, provider,
  key, endpoint or end user with shares and cost per request; unpriced
  requests pointed out; every budget's use. **Export CSV** gives one row
  per day and group, with formula-like names defused.
- **Web UI config editor** — edit `promptgate.yaml` in the browser with
  highlighting and line numbers; check and preview the changes; saving
  validates like `promptgate validate`, refuses a file changed since it
  was opened, keeps the previous version in `.promptgate-backups/` (last
  20), writes atomically with the file's permissions and reloads the
  gateway once, reporting the outcome. Audited.
- **Web UI endpoints** — list with today's numbers; each endpoint's
  page with variables, call snippets, a prompt preview from sample
  values (no provider call), versions with diff and restore, its
  definition as written, disable/enable/delete. A form creates and edits
  endpoints — fields, a variables table, the rest as YAML — writing only
  what changed (new endpoints as their own file in the endpoints
  directory) through the checked write path.
- **Web UI playground** — run an endpoint, a model or a raw request
  (also a logged one: **Replay**) through the running gateway and watch
  the answer stream in, with status, latency, tokens, cost, route, cache,
  fallback and guardrail findings. Requests count as `ui:<user>`: same
  guardrails, limits and budgets, logged and charged like any other.
- **Web UI evals** — an endpoint's Evals tab runs `evals/<endpoint>.yaml`
  through the running gateway and shows each case's result.
- **Web UI keys** — list with providers, endpoints, end-user policy,
  last use, today's requests and spend; create a key (shown once),
  change what it may use, rotate, disable, enable, delete — written to
  the keys file through the checked write path. Keys in the config file
  are read-only.
- **Web UI policies** — rate limits and budgets as tables per scope
  (`*` included), budget time zone and gateway-wide caps; guardrails per
  level (global, alias, endpoint, key) as checked YAML; providers and
  model aliases as forms, keeping settings without a field and never
  showing a plain-text API key; and **What applies**: the cascade for a
  key, endpoint, model and end user — limits and budgets with their
  source entry and use, merged guardrails with the level of each.
- **Web UI settings** — gateway facts and file paths, licenses, the UI's
  users (add with a one-time password, reset, remove), the audit trail
  filtered by user and action, and prices: the table searchable, your
  overrides marked, the models answered without a price in 30 days, and
  overrides set or removed in `pricing:`.
- **`internal/configedit`** — the write path for every UI change, and a
  YAML editor by path that keeps comments, blank lines and the layout
  of unchanged lines (fuzzed), for the forms that follow.
- **Per-day totals in the request log** (schema v12) — per provider,
  model, key and endpoint in `budgets.timezone`, kept by the writer and
  filled from the existing per-minute stats (by UTC day) on upgrade.
  Charts over days read a few rows per day: 30 days take milliseconds
  instead of ≈ 1 s with 20 active combinations per minute.

### Fixed

- Answers served from an endpoint's answer cache counted as requests
  without a price ("unpriced") instead of costing $0.

### Changed

- `promptgate licenses` also lists the embedded fonts (SIL Open Font
  License).
- Eval cases and checks, answer extraction and replay requests move to
  `internal/evals`, shared by `promptgate eval`/`replay` and the UI.
- The pipeline accepts requests from inside its own process with an
  identity carried in the request context (`pipeline.WithCaller`) —
  never settable over the network.
- `config.Options.Files` lets a check see the config file, the keys
  file and endpoint files (also new or removed ones) as they are about
  to be.
- A reload asked for by the web UI is not repeated when the file
  watcher then notices the same change.

## [0.5.0] - 2026-10-20

The AI Gateway release: prompts become named, versioned endpoints. You
own the system prompt, template, model and parameters in YAML; apps send
typed variables to `/gw/<name>` or call `model: "endpoint:<name>"` from
any SDK. Endpoints check inputs and answers against JSON Schema, route
by rules, keep conversations in sessions, cache answers, and can be
tested with evals before a change ships — all through the same pipeline
as every other request, so guardrails, limits, budgets, end users and
the request log apply unchanged.

### Added

- **AI Gateway endpoints** — named prompts under
  `endpoints:` or as one `endpoints/<name>.yaml` each: model, parameters,
  system prompt and a `{{ variable }}` template, compiled at load (unknown
  placeholders and unused variables are errors). Typed variables
  (`string`, `text`, `int`, `float`, `bool`, `date`, `enum`) with
  defaults, length, range and pattern checks; every problem of a request
  is reported at once. Each endpoint has a version derived from its
  definition. `promptgate endpoints list|show`, keys restricted with
  `keys create --endpoint`. See `docs/endpoints.md`.
- **Calling endpoints** — endpoints answer on `/gw/<name>` (`{"variables": …}`
  or `{"messages": …}`, OpenAI Chat Completions response, streaming) and
  as `model: "endpoint:<name>"` on the agent proxy's chat routes, in
  OpenAI and Anthropic format. The endpoint's model, params and prompts
  replace the client's (`client_params` lets clients override chosen
  params); without variables, `{{ input }}` wraps each user message and
  the endpoint's system prompt goes before the client's. Requests run
  through the same pipeline as all others. The response header
  `X-PromptGate-Endpoint-Version` names the version that answered;
  `surfaces.ai_gateway.mount` moves `/gw`.
- **Per-endpoint controls** — `limits.endpoints`, `budgets.endpoints`
  (restored after restarts) and `guardrails.endpoints` (between alias and
  key in the cascade); a key's `endpoints:` list allows only those
  endpoints (403 otherwise).
- **Schemas for endpoints** — `output_schema` checks every answer before
  the client sees it (OpenAI-format requests also ask for it with
  `response_format`), with `output_retries` and a 502 listing every
  problem otherwise; each attempt is logged. `input_schema` checks
  nested variables instead of `variables`. Schemas inline or as files.
  PromptGate's own JSON Schema validator (draft 2020-12 keywords for
  structured output, unsupported keywords rejected at load), checked
  against the official test suite in CI — no new dependency.
- **Routes for endpoints** — `routes:` send an endpoint's request to
  another model, or with other params, by prompt size, message count,
  the endpoint's monthly spend, streaming, time of day and weekday (in
  `budgets.timezone`), key, end user and variable values; first match
  wins, compiled at load. Limits, budgets and fallbacks follow the model
  the route picked; the route is logged (schema v6) and shown as
  `route=` in logs and the console.
- **Sessions for endpoints** — `sessions:` keeps the conversation: the
  response's `X-PromptGate-Session` id, sent back as header or
  `session_id`, puts the history before the new message; streamed
  answers join too. Scoped to endpoint, key, end user and format (404
  otherwise); the history holds the guarded text; `max_messages`,
  `max_tokens` and `ttl` are checked before the provider is called,
  with `overflow: trim` or `reject` (409). In memory, bounded by
  `sessions.max`. `promptgate logs --session` (schema v7).
- **Answer cache for endpoints** — `cache: { ttl, scope }` answers
  identical requests from memory (key, user or endpoint scope; never
  across provider credentials): no provider call, no cost, not charged
  to budgets. Answers are kept as the provider sent them, so redacted
  values are restored per request. Streams are replayed; errors and
  schema failures aren't cached. `X-PromptGate-Cache: hit|miss`,
  `cache=hit` in logs (schema v8); bounded by `cache.max_bytes`.
- **Versions, evals and replay** — the gateway records every endpoint
  version it loads; `promptgate endpoints history` and `diff` show what
  changed. `promptgate eval <endpoint>` runs `evals/<endpoint>.yaml`
  (contains, not_contains, matches, status, latency and token bounds)
  through the current config without a running gateway and exits 1
  below `--min-pass`, for CI. `promptgate replay <id>` sends a logged
  request again, optionally to another model.
- **Anomaly alerts** — every five minutes the gateway compares each
  endpoint's error rate, p95 latency and spend with its past week
  (median + MAD, with floors) and reports rises in its log, as
  `promptgate_anomaly{endpoint,signal}` and in `promptgate anomalies`
  (schema v10). `anomalies.sensitivity`, `min_requests`, `enabled`.
- **pgfuzz gate for endpoints** — four new stages run against every
  build: endpoint variables (invalid ones refused, valid boundaries
  pass), output schemas (a wrong answer never passes), session isolation
  (other users, keys, forged ids) and cache isolation between keys — all
  at 100 %.
- **Endpoints in logs and stats** — the request log stores endpoint and
  version (schema v5; per-minute stats gain the endpoint), `promptgate
  logs --endpoint`, `stats --by endpoint`, endpoint budgets in `promptgate
  budgets`, `endpoint=` in the console, `scope="endpoint"` spend gauges.

### Changed

- `promptgate logs` shows each request's id (first column, `id` in JSON).
- `promptgate validate` now also builds aliases, guardrails and endpoint
  templates, so it catches everything `start` would reject.
- The endpoints directory is watched and reloaded like the config.

- The config `promptgate setup` writes has a commented endpoint example.

### Fixed

- `logging.bodies: true` had no effect. It now keeps each request as the
  provider got it (after guardrails) and its answer, up to 1 MB each.

### Performance

Measured against v0.4.0 under the same load
([bench/results/2026-10-20-go-v0.5.0-release.md](bench/results/2026-10-20-go-v0.5.0-release.md)):

- The proxy path is as fast as in v0.4.0; requests that don't use an
  endpoint pay nothing for the new stages.
- An endpoint request costs ≈ 0.02 ms more than a plain proxy request
  (variables checked in ≈ 0.6 µs, prompt rendered in ≈ 1 µs); a cache
  hit answers in 0.13 ms (61,000 requests/s at 16 clients).
- 16.9 MB binary (6.8 MB gzip), ready in ≈ 0.1 s, ≈ 53 MB RAM at idle —
  the same as v0.4.0.


## Earlier releases

- [0.4.x](docs/changelog/0.4.md)
- [0.3.x](docs/changelog/0.3.md)
- [0.2.x](docs/changelog/0.2.md)
- [0.1.x](docs/changelog/0.1.md)

[Unreleased]: https://github.com/promptgate-ai/promptgate/compare/v0.5.0...HEAD
[0.5.0]: https://github.com/promptgate-ai/promptgate/compare/v0.4.0...v0.5.0
