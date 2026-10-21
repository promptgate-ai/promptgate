# Changelog

All notable changes to PromptGate are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- MCP protocol core (`internal/mcp`, groundwork for the MCP gateway):
  JSON-RPC 2.0 messages decoded strictly (case-sensitive members,
  duplicate names and broken UTF-8 refused, so a message can't mean one
  thing to PromptGate and another to the server behind it), both
  protocol eras — 2026-07-28 with per-request `_meta` and the
  `Mcp-Method`/`Mcp-Name` headers, and the legacy `initialize` versions
  2025-11-25, 2025-06-18 and 2025-03-26 — header encoding and
  validation, and detection of an upstream server's era. Fuzzed; no new
  dependency (`encoding/json/v2` from the standard library).
- MCP client for upstream servers over Streamable HTTP (groundwork for the
  MCP gateway): probes each server once with `server/discover` and falls
  back to an `initialize` session for legacy servers, as the spec's
  detection rules prescribe (the status code alone never decides — a
  stateless legacy server answers 200 with "method not found"); sends
  PromptGate's own per-request metadata to modern servers and none to
  legacy ones, so a client's identity and capabilities never reach the
  server; reads JSON and SSE answers with per-message size limits,
  relays progress notifications, answers a legacy server's `ping`,
  refuses sampling and elicitation, tells legacy servers about cancelled
  calls, sets a forgotten session up again once and ends sessions with
  `DELETE`. Tool parameters marked `x-mcp-header` are mirrored into
  `Mcp-Param-*` headers; tools with invalid annotations are detected.
- MCP servers as child processes (stdio, groundwork for the MCP
  gateway): started on first use, probed once (a silent server counts as
  legacy after 30 s; the era holds for restarts), restarted after a
  crash with backoff (1 s doubling to 1 min, reset after 30 s of uptime),
  stopped when idle if configured. Each server runs in its own process
  group (Unix) or job object (Windows), so stopping it — stdin closed,
  then SIGTERM, then SIGKILL — also ends what it started (`npx` → `node`);
  on Linux and Windows the children die with PromptGate even if it
  crashes. A server inherits only `PATH`, `HOME` and similar basics from
  PromptGate's environment — provider keys stay out — plus its own `env`.
  Clients' progress tokens are swapped per call so clients sharing a
  process never see each other's progress; cancelled calls are
  cancelled at the server; pretty-printed JSON is compacted to one line;
  stderr and stray stdout lines go to the log, rate-limited.
- MCP configuration: `mcp.servers` (remote `url` + `headers`, or a local
  `command` with `args`, `env`, `dir`, `start: lazy|eager`, `idle_stop`;
  `timeout`, `tools.allow`/`deny` with patterns, `disabled`),
  `mcp.separator`, `mcp.list_ttl`, `mcp.max_result_bytes`,
  `surfaces.mcp_gateway.mount` (`/mcp`), `keys[].mcp` (servers or single
  tools), `limits.mcp` (per server or `server/tool`) and
  `guardrails.mcp` (per server); every reference is checked on load. A
  reload reopens only servers whose settings changed — an unchanged local
  program keeps running. See `docs/mcp.md`.
- `promptgate mcp servers` connects to every MCP server and shows
  transport, target, status, protocol version and tool count (exit 1 if
  one fails); `promptgate mcp tools [server]` lists the tools agents see.
  Both work without a running gateway.
- MCP gateway on `/mcp`: agents reach every server under `mcp.servers`
  through one entry with a `pg_` key. Tools and prompts are named
  `<server>__<name>`, resources keep their URIs and are routed by the
  servers' lists and templates. Lists come from all servers in parallel,
  are cached (`mcp.list_ttl`, or a server's shorter `ttlMs`) and leave a
  failing server out instead of failing. `keys[].mcp` narrows what a key
  sees and calls — a tool outside it looks like one that doesn't exist.
  Both protocol eras on the agent side: modern requests are served
  statelessly with their headers checked, `initialize` opens an in-memory
  session bound to the key (batches for 2025-03-26). Progress is relayed
  live over SSE, cancelling a call cancels it at the server, `Mcp-Param-*`
  headers are set for modern servers. Config reloads restart only the
  servers that changed.
- `promptgate mcp call <server__tool> --args '{…}'` calls one tool through
  the gateway's routing and prints the result; progress goes to stderr.
- MCP requests in the request log, console and metrics: one row per
  request (surface `mcp`; method, server and tool as route, provider and
  model; cost 0; tool errors, unreachable servers, limits and cancelled
  calls told apart). Schema v13 adds `requests.surface` and separate
  per-minute MCP totals, so model stats, budgets, cost and anomalies
  never count tool calls. `promptgate logs --surface ai|mcp`,
  `promptgate stats --by server|tool` (or `--surface mcp`), metrics
  `promptgate_mcp_requests_total`, `promptgate_mcp_request_duration_seconds`
  and `promptgate_mcp_server_up`.
- `limits.mcp` is enforced: per server (`"*"` for every other one) and
  per `server/tool`, shared by all keys; a call over a limit gets
  JSON-RPC error `-32029` with `retryAfter` and never reaches the server.
- `promptgate replay` and the playground refuse MCP rows instead of
  sending them to a model.
- Guardrails on MCP traffic, both directions, with the existing guards:
  arguments count as role `assistant`, everything a server returns as
  role `tool`, so a guard covers MCP where it covers those roles in
  model traffic. `block` refuses arguments with JSON-RPC error `-32001`
  before the server is called and turns a blocked tool result into an
  `isError` result with the reason; `mask` and `redact` rewrite them,
  redacted arguments are restored in the result (and `Mcp-Param-*`
  headers carry only the token). Request rules (`ip_allowlist`,
  `time_window`, `length`) apply to MCP calls. Levels: global →
  `guardrails.mcp.<server>` → key. *What applies* in the web UI takes an
  MCP server.
- AI Gateway endpoints as MCP tools, `endpoint__<slug>`: variables (or
  the `input_schema`, or one `input` message) become the tool's input
  schema, an object `output_schema` its output schema with
  `structuredContent`. Calls run through the model pipeline as the agent
  — key, address, limits, budgets, guardrails, logging — and refusals
  come back as `isError` results. `mcp.endpoints: false` turns the
  bridge off, `mcp: false` on an endpoint hides it; `keys[].mcp` takes
  `endpoint` and `endpoint/<slug>`. `promptgate mcp tools` and
  `promptgate mcp call` include them.

- PromptGate as an MCP server, for keys with `control: read` or `write`
  (default none): tools `promptgate__stats`, `logs`, `budgets`,
  `anomalies`, `config` (no secrets), `endpoints` and `keys` (no
  hashes) read; `key_create`/`rotate`/`disable`/`enable`,
  `endpoint_disable`/`enable`/`update`, `limit_set`/`remove` and
  `budget_set` change. Changes take the web UI's checked path — validated
  before anything is written, backed up, reloaded — and land in the
  audit trail as `mcp:<key>`. `promptgate keys create` takes `--mcp` and
  `--control`; `keys list` shows both.

- Moving agents to the MCP gateway: `promptgate mcp import` takes over
  the MCP servers configured in Claude Code (incl. per-project servers in
  `~/.claude.json`), Claude Desktop, Cursor and VS Code — secrets in env,
  headers, URL parameters and flags become `${ENV}` references with the
  variables listed, HTTP+SSE servers and PromptGate itself are skipped;
  `--write` adds them through the checked path. `promptgate mcp setup
  claude-code|cursor|codex|claude-desktop` shows or writes (`--write`)
  the agent's entry for the gateway, keeping the rest of its config;
  `--create-key` makes the agent a key. `promptgate mcp connect` is a
  stdio shim to the running gateway for agents that only start programs:
  both protocol eras, sessions reopened after a gateway restart.

- Web UI for the MCP gateway: an **MCP servers** page with each server's
  state (connected/running, failing with the reason, disabled),
  protocol version and tool count — read without contacting a server —
  and per server its tools as agents call them, *Reconnect*, *Disable*,
  *Enable*, *Delete* and a checked YAML editor (also for new servers;
  literal secrets hidden on the detail page). The key form edits MCP
  servers, single tools and `control`; *Logs* filter model requests or
  MCP tool calls; *Rate limits* have an MCP scope (budgets don't).

- Tool definitions meet the guardrails: descriptions of tools, prompts
  and resources (and of their parameters) count as role `tool`, so
  instructions planted in them ("tool poisoning") are caught like those
  in tool results — a blocked definition is left out of the list, a
  masked one listed masked. Each list is prepared once per guard set and
  cached with it.
- A merged `tools/list` from the cache is written out directly: 10
  servers with 200 tools take about 0.3 ms with every content guard on
  (was 1.3 ms with the definitions inspected per request).
- `bench/cmd/mockmcp`, a deterministic MCP server for benchmarks; the MCP
  gateway's conformance test against the official reference server
  (`@modelcontextprotocol/server-everything`, as a local program, both
  protocol eras) runs in the platforms workflow; the pgfuzz gate probes
  the MCP gateway (access, allowlist bypass through names, headers and
  cursors, protocol, secrets in arguments, injections in results,
  oversized results).

### Fixed

- Web UI: saving a key kept only its hash and status of the fields the
  form doesn't show — an `mcp:` allowlist would have been dropped — and
  saving the global guardrails dropped override sections it didn't know
  (now `mcp` overrides are a scope of their own, like keys and endpoints).
- Web UI: the endpoint editor kept only the keys it knew, so an
  endpoint's `mcp` setting would have been dropped on save; it is now
  under *Other settings*.

## [0.6.0] - 2026-10-21

The web UI release: everything the YAML and the CLI do, in a browser,
built into the binary. It runs on its own port, localhost only, with
sign-in; every change it makes is written back to the YAML — checked
like `promptgate validate`, refused when the file changed meanwhile,
backed up, written atomically and reloaded once — so the files stay the
source of truth and hand edits and UI edits mix. No Node, no CDN, no
new dependency.

### Added

- **Web UI** — served on `ui.listen` (default `127.0.0.1:7879`), or on
  the gateway's port under `ui.mount`; `ui.enabled: false`,
  `PROMPTGATE_UI_LISTEN=off` or `start --ui off` turn it off. Pages,
  styles, scripts, icons and fonts are embedded; a strict
  Content-Security-Policy allows nothing else. Light and dark theme.
  See `docs/ui.md` and `docs/ui-pages.md`.
- **Sign-in** — users live in the request log's database, passwords as
  PBKDF2-SHA256 from Go's standard library. The first start creates
  `admin` with a random password, shown once and kept in
  `ui-initial-password` until admin picks their own. Sessions store only
  a hash of their token (`ui.session_ttl`, a week at most,
  `ui.secure_cookies`); every form needs the session's CSRF token and
  cross-site posts are refused; failed sign-ins are throttled per name
  and address; everything is audited. `promptgate ui users` and
  `ui passwd` manage users from the shell. With `logging.store: off` the
  UI stays off.
- **Dashboard** — today's requests, errors, latency and spend against
  yesterday, requests per hour and spend per day as server-drawn SVG
  charts, the busiest models and keys, the budgets nearest their limit,
  endpoint anomalies; refreshing itself while visible.
- **Logs** — filtered by time, status, model, provider, key, end user,
  endpoint and session; a live view over server-sent events that reads
  the log, never the request path, and jumps to the newest rows when
  more arrive than anyone can read; each request's details and bodies.
- **Cost** — spend over 7, 30 or 90 days or by month against the period
  before, per day and per model, provider, key, endpoint or end user,
  unpriced requests pointed out, every budget's use; CSV export.
- **Endpoints** — list with today's numbers, a prompt preview from
  sample values, versions with diff and restore, evals from
  `evals/<endpoint>.yaml`, and a form to create and edit them that
  writes only what changed.
- **Playground and replay** — run an endpoint, a model or a raw request
  — also a logged one — through the running gateway as the key
  `ui:<user>`: same guardrails, limits and budgets, logged and charged;
  the answer streams in with tokens, cost, route, cache and findings.
- **Keys** — create (shown once), restrict, rotate, disable, delete;
  last use and today's traffic.
- **Policies** — rate limits and budgets as tables per scope,
  guardrails per level as checked YAML, providers and model aliases as
  forms (a plain-text API key is never sent to the browser), and **What
  applies**: the cascade for a key, endpoint, model and end user.
- **Settings** — the gateway's facts and files, licenses, UI users,
  the audit trail, and prices: the table, your overrides, and the models
  answered without a price, priced in one step.
- **Config file editor** — `promptgate.yaml` with highlighting, a diff
  before saving, conflicts refused, the last 20 versions kept in
  `.promptgate-backups/`.
- **Per-day totals** in the request log (schema v12): per provider,
  model, key, endpoint and endpoint version, filled from the per-minute
  stats on upgrade. Charts over months and version counts read a few
  rows per day.
- **pgfuzz gate for the UI** — 232 attacks on every build: pages and
  actions without a session or with forged cookies, forms without a
  token or from another site, password guessing, name enumeration,
  session fixation, open redirects, cookie flags, security headers,
  path traversal and reflected markup — all must fail.
- The Docker image serves the UI on port 7879.

### Changed

- `promptgate endpoints history` counts each version's requests from the
  per-day totals: as far back as `logging.stats_retention`, without
  scanning the log.
- `promptgate licenses` also lists the embedded fonts (SIL Open Font
  License).
- A reload asked for by the web UI is not repeated when the file watcher
  then notices the same change.

### Fixed

- Answers served from an endpoint's answer cache counted as requests
  without a price ("unpriced") instead of costing $0.

### Performance

Measured against v0.5.0 under the same load
([bench/results/2026-10-21-go-v0.6.0-release.md](bench/results/2026-10-21-go-v0.6.0-release.md)):

- The proxy path is as fast as in v0.5.0 with the UI on (31,000
  requests/s at 16 clients either way).
- UI pages answer in 1–3 ms with two million logged requests; the
  charts, totals and version counts don't grow with the log.
- 18.1 MB binary (7.3 MB gzip, +1.1 MB for the UI), ready in ≈ 0.1 s,
  28 MB heap after start (+3 MB).


## Earlier releases

- [0.5.x](docs/changelog/0.5.md)
- [0.4.x](docs/changelog/0.4.md)
- [0.3.x](docs/changelog/0.3.md)
- [0.2.x](docs/changelog/0.2.md)
- [0.1.x](docs/changelog/0.1.md)

[Unreleased]: https://github.com/promptgate-ai/promptgate/compare/v0.6.0...HEAD
[0.6.0]: https://github.com/promptgate-ai/promptgate/compare/v0.5.0...v0.6.0
