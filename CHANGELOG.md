# Changelog

All notable changes to PromptGate are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- **AI Gateway endpoints (definition)** — named prompts under
  `endpoints:` or as one `endpoints/<name>.yaml` each: model, parameters,
  system prompt and a `{{ variable }}` template, compiled at load (unknown
  placeholders and unused variables are errors). Typed variables
  (`string`, `text`, `int`, `float`, `bool`, `date`, `enum`) with
  defaults, length, range and pattern checks; every problem of a request
  is reported at once. Each endpoint has a version derived from its
  definition. `promptgate endpoints list|show`, keys restricted with
  `keys create --endpoint`. See `docs/endpoints.md`.
- **AI Gateway** — endpoints answer on `/gw/<name>` (`{"variables": …}`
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

### Fixed

- `logging.bodies: true` had no effect. It now keeps each request as the
  provider got it (after guardrails) and its answer, up to 1 MB each.

## [0.4.0] - 2026-10-19

The end-user release: one key can now serve many people. Each request
names the end user it is for — in the `X-PromptGate-User` header or in
the provider's own field the app already sends — and PromptGate logs it,
reports usage per user, limits and budgets every user on their own, and
can tell OpenAI and Anthropic who it is, hashed. Each key decides
whether user ids are optional, required or ignored.

### Added

- **End users** — a request can name the end user it is for: the
  `X-PromptGate-User` header, or the provider's own body field (OpenAI
  `safety_identifier` / `user`, Anthropic `metadata.user_id`), in a
  configurable order (`users.sources`). The id shows in the console as
  `user=…`. Each key decides with `users: optional | required | ignore`
  (`promptgate keys create --users required`), so a backend key must name
  a user and a key held by end users can't claim one. An invalid header
  gets 400 in the client's error format; the header is never forwarded.
  `users.log: hashed` keeps only a keyed hash. See `docs/users.md`.
- **Usage per end user** — the request log stores the user
  (schema v4, migrated on start), `promptgate logs --user <id>` filters by
  it, and `promptgate stats --by user [--key k] [--top n]` lists requests,
  tokens and cost per user from new daily per-user totals, which stay
  fast with many users and keep for `logging.stats_retention`.
  `metrics.user_label: true` adds a `user` label to the request, token
  and cost counters (off by default: every user is a series). `stats`
  also gains `--top n`.
- **Rate limits per end user** — `limits.users` with `"*"` for every user
  and named ids for exceptions, counted per key and user, checked after
  the key's own limit. About 0.1 µs per check and ≈ 130 bytes per active
  user at 100,000 users. The 429 names no id, so hashed logs stay free of
  ids.
- **Budgets per end user** — `budgets.users` caps each user per day and
  month (USD and/or tokens), counted per key and user; 402 until the
  period resets. Spend is restored after a restart from the daily
  per-user totals. `promptgate budgets` lists the users closest to their
  limits (`--top n`), and with `metrics.user_label` the spend gauges
  include users.
- **User passed on to the provider** — `users.forward: hashed | plain`
  sets OpenAI's `safety_identifier` (Embeddings, Completions: `user`) or
  Anthropic's `metadata.user_id`, so the provider's abuse detection can
  act on one user instead of the whole API key; also after translation.
  A value the client set is kept; OpenAI-compatible providers get
  nothing.
- **Quality gate for end users** — the pgfuzz gate runs three new stages
  against every build: users are isolated by their per-user limits, a
  `required` key rejects requests without an id, and an `ignore` key's ids
  are never limited.

### Changed

- **Faster request parsing** — reading `model` and `stream` from a request
  body now skips long strings 8 bytes at a time: 2.6 GB/s instead of
  0.36 GB/s, so a 26 KB agent request spends about 10 µs instead of
  70 µs before it is forwarded.

### Fixed

- The rate limiter's cleanup of idle counters no longer rescans a full
  shard on every new counter when none of them is idle — with very many
  active callers, every new one paid a scan of thousands of entries.

### Performance

Every v0.3 feature plus every user feature on at once — a user per
request, per-user limits and budgets, hashed log and forwarding
(`bench/results/2026-10-19-go-v0.4.0-release.md`). Measured on a busy
machine, so v0.3.0 was run alongside:

- Throughput and latency equal to v0.3.0 at 1 client; at 16 clients
  within 2–8 %, inside the spread of two v0.3.0 runs.
- The user id costs ≈ 30 ns from the header; a per-user rate check
  ≈ 0.1 µs with 100,000 active users.
- Reading `model` from long requests is ≈ 7× faster (2.6 GB/s).
- 16.6 MB binary (6.6 MB gzip), ready in 70–90 ms, ≈ 53 MB RAM at idle.

## Earlier releases

- [0.3.x](docs/changelog/0.3.md)
- [0.2.x](docs/changelog/0.2.md)
- [0.1.x](docs/changelog/0.1.md)

[Unreleased]: https://github.com/promptgate-ai/promptgate/compare/v0.4.0...HEAD
[0.4.0]: https://github.com/promptgate-ai/promptgate/compare/v0.3.0...v0.4.0
