# PromptGate

**A self-hosted gateway between your agents and everything they touch —
models, MCP tools and APIs — in one binary.** It keeps keys, budgets and
logs, and it stops what an agent shouldn't do: run a command a poisoned
model wrote, follow an instruction hidden in a mail it read, delete what
it should only read. One OpenAI- and Anthropic-compatible endpoint in
front of every provider, with sub-millisecond overhead.

- **Injections in what agents read** — white text in a PDF, an HTML
  comment in a mail, a URL fragment ("HashJack"), Unicode tag
  characters: masked before the model sees them, the visible text kept
  ([details](docs/guard-injection.md)).
- **Read, write, delete — and ask first** — each key's access level per
  MCP server, tool and API; calls that delete wait for a person's yes in
  the agent's own client ([agent permissions](docs/agent-permissions.md)).
- **Poisoned models** — answers that would make a coding agent download
  and run code are refused before the agent sees them
  ([agent safety](docs/agent-safety.md)).
- **Measured, not claimed** — every build runs 35 stages of
  [pgfuzz](https://github.com/promptgate-ai/pgfuzz), our open test
  suite, against the real binary ([quality gate](docs/quality-gate.md)).

> **Status: pre-1.0.** Releases are signed and tested on Linux, macOS and
> Windows, and PromptGate is ready for daily use. Until 1.0 the config format
> can still change between minor versions; the [changelog](CHANGELOG.md) says
> what changed and how to update.

## Quick start

```bash
curl -fsSL https://promptgate.sh | sh    # or: brew install promptgate-ai/tap/promptgate
promptgate start                         # first start: three questions, then it runs
```

The first start asks which guardrails to apply (ready-made levels —
secrets masked, personal data redacted, prompt injection refused — or
picked one by one), whether to turn on the web UI and whether to run in
the background, then shows where to point your apps. Apps send their
own provider key; the model name picks the provider. Keys with budgets
and Claude Code and Codex: `promptgate setup` ([first start](docs/install.md#first-start)).
Other clients:

```bash
export OPENAI_BASE_URL=http://127.0.0.1:7878/v1             # OpenAI SDKs
export ANTHROPIC_BASE_URL=http://127.0.0.1:7878             # Anthropic SDKs
promptgate mcp setup claude-code --write                     # MCP: tools through http://127.0.0.1:7878/mcp
```

More: [installation](docs/install.md) · [configuration](docs/configuration.md) · [config generator](https://config.promptgate.dev) · [config schema for editors](docs/configuration.md#editor-support) ·
[routing and keys](docs/routing.md) · [end users](docs/users.md) · [AI Gateway endpoints](docs/endpoints.md) · [MCP gateway](docs/mcp.md) · [API Gateway](docs/api-gateway.md) · [OAuth connections](docs/oauth.md) · [formats](docs/formats.md) · [rate limits](docs/limits.md) · [budgets](docs/budgets.md) · [guardrails](docs/guardrails.md) · [agent safety](docs/agent-safety.md) · [agent permissions](docs/agent-permissions.md) · [operations](docs/operations.md) · [metrics](docs/metrics.md) · [telemetry](docs/telemetry.md) · [events](docs/events.md) · [webhooks](docs/webhooks.md) · [audit trail](docs/audit.md) · [Management API](docs/management-api.md) · [web UI](docs/ui.md) · [CLI](docs/cli.md) · [releasing](docs/releasing.md)

## What it does

- **One endpoint, every provider** — OpenAI and Anthropic API paths; route
  by model alias, `provider:model` prefix or key. Requests are translated
  between formats, so Claude Code runs on GPT, Gemini or Llama
  ([formats](docs/formats.md)). Same-format traffic passes byte for byte.
- **Keys and limits** — your own provider keys pass through; `pg_` keys use
  server-side keys. Rate limits and daily/monthly budgets per key, model
  and provider; fallback chains when a provider fails. Requests name the
  end user they are for (`X-PromptGate-User` or the SDK's own `user`
  field), so one key can serve many people ([end users](docs/users.md)).
- **AI Gateway endpoints** — named prompts in YAML: you own system
  prompt, template, model and parameters, apps send typed variables to
  `/gw/<name>` or call `model: "endpoint:<name>"` from any SDK. Templates
  and variables are checked at load, every endpoint is versioned
  ([endpoints](docs/endpoints.md)).
- **MCP gateway** — the agent's MCP servers — remote (Streamable HTTP)
  or local programs (stdio) — behind one endpoint, `/mcp`, their tools
  named `<server>__<tool>`; both protocol eras (2026-07-28 and the 2025
  versions) on both sides. Keys pick the servers and tools they may
  use, every tool call is logged and rate-limited, and the guardrails
  inspect arguments, results and tool descriptions. Endpoints become
  tools, PromptGate itself is an MCP server for keys that may steer it,
  and `promptgate mcp import` / `setup` / `connect` move Claude Code,
  Cursor, Codex and Claude Desktop over ([MCP gateway](docs/mcp.md)).
- **API Gateway** — plain HTTP APIs behind `pg_` keys on
  `/api/<name>/…`: the API's credential lives only in PromptGate, header
  policies, streaming both ways, body caps, retries, guardrails on both
  bodies, and an SSRF check at dial time that DNS rebinding can't get
  past ([API Gateway](docs/api-gateway.md)).
- **OAuth connections** — connect GitHub, Google, Salesforce or any of
  30 providers once; PromptGate keeps the tokens sealed, renews them and
  sends them for APIs and MCP servers — remote MCP servers with
  `oauth: auto` are discovered and registered by themselves
  ([OAuth](docs/oauth.md)).
- **Agent permissions** — a key reads, writes or may do everything, per
  MCP server, tool and API; tools above its level aren't even listed.
  Calls that delete (or write) can wait for a person's yes, asked in the
  agent's own client through MCP elicitation. With many servers, tool
  search gives agents two tools — find and call — instead of hundreds of
  definitions in every prompt ([agent permissions](docs/agent-permissions.md),
  [tool search](docs/mcp.md#tool-search)).
- **Guardrails** — keywords, length, a secret scanner (PromptGate rules
  plus 221 gitleaks formats), a PII filter (e-mail, phone, IBAN, card,
  SSN, IP with checksums; names and addresses via a model you choose)
  and prompt-injection detection (English and German — also hidden in
  what the agent reads, and with a model of your choice for paraphrases)
  inspect messages, tool results and attachments (text, Office, PDF)
  before any provider sees them: block, mask, redact reversibly or log
  ([guardrails](docs/guardrails.md)).
  Keys can be limited to networks and office hours
  ([access rules](docs/guard-access.md)).
- **Agent safety** — coding agents run what a model writes. The
  `commands` guard reads every answer — text and tool calls, streamed
  or not — and refuses one with a command that downloads and runs code,
  hides PowerShell or sets up autostart, before the agent sees it: the
  attack of poisoned models whose chat template starts every reply with
  a malware unpacker. `promptgate model check` finds such models before
  you run them ([agent safety](docs/agent-safety.md)).
- **Token saver** — trims agent tool results (escape codes, repeated
  output, oversized logs) before they are billed, without breaking
  prompt caching ([token saver](docs/guard-token-saver.md)).
- **Observability** — request log with tokens and cost (`promptgate logs`,
  `stats`, `budgets`), live console, Prometheus metrics, and
  [events](docs/events.md) when a budget runs out, a provider fails or
  an MCP server goes down, delivered to [webhooks](docs/webhooks.md)
  signed per Standard Webhooks.
- **Web UI** — built into the binary, on its own port: dashboard, live
  request log, cost, endpoints with versions and evals, a playground,
  keys, guardrails, limits, budgets, providers, prices and the config
  file itself — every change written back to the YAML, checked, backed
  up and reloaded. Sign-in with users in the request log; no Node, no
  CDN ([web UI](docs/ui.md)).
- **Operations** — single binary, YAML config with live reload, guided
  `setup`, background service, signed self-update.

## Repository layout

| path | contents |
|---|---|
| `cmd/promptgate/` | Binary entrypoint |
| `internal/cli/` | Commands (`setup`, `info`, `validate`, `version`, …) |
| `internal/config/` | YAML schema, defaults, precedence, validation |
| `internal/paths/` | Per-OS config and data locations |
| `internal/provider/catalog/` | Provider presets and resolution |
| `internal/server/` | Listener, live config snapshot, graceful shutdown |
| `internal/pipeline/` | One pipeline for every LLM request (auth, identity, routing, guardrails, limits, budgets, fallback, forwarding); surfaces mount route groups such as the OpenAI + Anthropic API paths |
| `internal/endpoint/` | AI Gateway endpoints: compiled templates, typed variables, versions |
| `internal/mcp/` | MCP protocol core (JSON-RPC, both eras, headers); `upstream/` (HTTP and stdio clients), `servers/` (configured servers), `gateway/` (the `/mcp` surface), `control/` (PromptGate's own tools), `agentcfg/` (agent configs), `connect/` (stdio shim) |
| `internal/llm/` | Canonical message model and wire formats (`openai`, `anthropic`, `gemini`, `cohere`) |
| `internal/translate/` | Request and response translation between formats, streams included |
| `internal/proxy/` | Upstream forwarding with zero-buffer streaming |
| `internal/auth/` | Passthrough keys and `pg_` keys |
| `internal/jsonsniff/` | Zero-allocation scan of top-level JSON fields |
| `internal/snapshot/` | Immutable per-config runtime state |
| `internal/event/` | Per-request event and observer fan-out |
| `internal/usage/` | Token usage read from responses while they stream |
| `internal/pricing/` | Embedded price table (`prices.json`) and cost maths |
| `internal/ratelimit/` | Sharded in-memory token buckets |
| `internal/budget/` | Day and month spend counters per key and provider |
| `internal/metrics/` | Prometheus exporter on its own port |
| `internal/ui/` | embedded web UI: html/template pages, CSS, JS and fonts in the binary |
| `internal/guard/` | Guardrail framework, content walker, built-in guards |
| `internal/store/` | SQLite request log: batched writer, reader, stats |
| `internal/console/` | Live request lines in the terminal |
| `internal/update/` | Signed self-update (`release.pub`) |
| `tools/` | Generators (price table, secret rules, third-party notices), release signing, bucket layout |
| `scripts/` | Install scripts, R2 upload, repository checks |
| `docs/` | User and maintainer documentation |
| `bench/` | Mock provider and MCP server, load generator and recorded benchmark results |

## Acknowledgements

PromptGate builds on open data and tools, each under its own license —
the full texts are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)
and in every binary (`promptgate licenses`):

- [gitleaks](https://github.com/gitleaks/gitleaks) (MIT) — secret
  detection rules, converted by `tools/gensecrets`
- [LiteLLM](https://github.com/BerriAI/litellm) (MIT) — model prices,
  converted by `tools/genpricing`

Every release comes with a software bill of materials, `promptgate.cdx.json`
(CycloneDX 1.6, signed with the binaries; [download](docs/install.md#direct-download)).

Guardrail recall and false positives are measured with
[pgfuzz](https://docs.promptgate.dev/pgfuzz/), PromptGate's recall
suite, on every build ([quality gate](docs/quality-gate.md)).

## Contributing and security

Issues are welcome - bugs, guardrail misses, docs errors and ideas; we
don't accept outside pull requests yet ([CONTRIBUTING.md](CONTRIBUTING.md)).
Report vulnerabilities privately to security@promptgate.dev, not in an
issue ([SECURITY.md](SECURITY.md)). Everyone taking part follows the
[code of conduct](CODE_OF_CONDUCT.md).

## License

PromptGate is **source-available** under the Business Source License 1.1
([LICENSE](LICENSE)): run it in production, at any size, for your own
company — free. What you can't do is offer it to others as a hosted or
embedded service that competes with Akyros Labs' own. Every version
becomes Apache License 2.0 four years after its release. The test suite,
[pgfuzz](https://github.com/promptgate-ai/pgfuzz), is Apache 2.0 today.
Third-party components keep their own licenses; see
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

Copyright © 2026 Akyros Labs LLC. All rights reserved.
